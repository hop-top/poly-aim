package aim

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"hop.top/kit/go/core/xdg"
)

// The local overlay is a user-owned file in the models.dev api.json shape
// that lists providers and models the catalog does not know: Ollama,
// llama.cpp, mlx and other local servers. It is merged over the catalog at
// load time; the on-disk catalog cache stays a pure copy of the upstream.
//
// Merge rules, pinned by spec/fixtures/overlay-vectors.json (every SDK
// runs them):
//
//   - an overlay provider id the catalog lacks is added whole;
//   - an overlay provider id the catalog has contributes its models only,
//     and an overlay model replaces the catalog model of the same id
//     wholesale (no field-level merge); provider-level fields (name, api,
//     npm, doc, env) stay the catalog's;
//   - ids default to their map keys, names default to ids, unknown fields
//     are ignored;
//   - a structurally invalid overlay is rejected whole, never half-applied.

const (
	// OverlayFileName is the default overlay file inside the config dir.
	OverlayFileName = "overlay.json"
	// OverlayEnv names the env var that points aim at another overlay.
	OverlayEnv = "AIM_OVERLAY"
	// OverlayOff, as flag or env value, disables the overlay entirely.
	OverlayOff = "off"
	// MaxOverlaySize caps an overlay body, file or URL (8 MiB).
	MaxOverlaySize = 8 << 20

	// OverlayCodeInvalid is the stable code for an overlay that could not
	// be read, fetched or validated.
	OverlayCodeInvalid = "AIM_OVERLAY_INVALID"
	// OverlayCodeNotFound is the stable code for an explicitly named
	// overlay file that does not exist.
	OverlayCodeNotFound = "AIM_OVERLAY_NOT_FOUND"

	// Where an [OverlaySpec] location came from, highest precedence first.
	OverlayOriginFlag    = "flag"
	OverlayOriginEnv     = "env"
	OverlayOriginDefault = "default"
	OverlayOriginOff     = "off"
)

var (
	// ErrOverlayInvalid is wrapped by every overlay read, fetch and
	// validation failure.
	ErrOverlayInvalid = errors.New("aim: invalid overlay")
	// ErrOverlayNotFound is returned when an explicitly named overlay file
	// does not exist. The implicit default file being absent is not an
	// error.
	ErrOverlayNotFound = errors.New("aim: overlay not found")
)

// OverlayNotFoundError carries the missing explicit overlay location. It
// unwraps to [ErrOverlayNotFound].
type OverlayNotFoundError struct{ Location string }

func (e *OverlayNotFoundError) Error() string {
	return fmt.Sprintf("%s: %s", ErrOverlayNotFound, e.Location)
}

func (e *OverlayNotFoundError) Unwrap() error { return ErrOverlayNotFound }

// OverlaySpec says where to read an overlay from.
type OverlaySpec struct {
	// Location is a file path or an http(s) URL. Empty disables the overlay.
	Location string
	// Origin is one of the OverlayOrigin* constants.
	Origin string
	// Explicit marks a location the caller named (flag or env). A missing
	// explicit file is an error; a missing default file is not.
	Explicit bool
}

// Disabled reports whether the spec turns the overlay off.
func (s OverlaySpec) Disabled() bool { return s.Location == "" }

// Remote reports whether the location is an http(s) URL.
func (s OverlaySpec) Remote() bool {
	return strings.HasPrefix(s.Location, "http://") || strings.HasPrefix(s.Location, "https://")
}

// DefaultOverlayPath returns the default overlay file:
// <config-home>/hop/aim/overlay.json, where config-home is
// $XDG_CONFIG_HOME or the platform default (spec/xdg.md). It reads no disk.
func DefaultOverlayPath() (string, error) {
	base, err := xdg.RawConfigDir("hop")
	if err != nil {
		return "", fmt.Errorf("aim: overlay path: %w", err)
	}
	return filepath.Join(base, "aim", OverlayFileName), nil
}

// ResolveOverlay picks the overlay location. Precedence, highest first:
// flag value, $AIM_OVERLAY, the default file. The value "off" (flag or
// env) disables the overlay. flag is the raw --overlay value ("" when
// unset).
func ResolveOverlay(flag string) (OverlaySpec, error) {
	pick := func(v, origin string) (OverlaySpec, bool) {
		if v == "" {
			return OverlaySpec{}, false
		}
		if strings.EqualFold(v, OverlayOff) {
			return OverlaySpec{Origin: OverlayOriginOff}, true
		}
		return OverlaySpec{Location: v, Origin: origin, Explicit: true}, true
	}
	if s, ok := pick(flag, OverlayOriginFlag); ok {
		return s, nil
	}
	if s, ok := pick(os.Getenv(OverlayEnv), OverlayOriginEnv); ok {
		return s, nil
	}
	p, err := DefaultOverlayPath()
	if err != nil {
		return OverlaySpec{Origin: OverlayOriginDefault}, err
	}
	return OverlaySpec{Location: p, Origin: OverlayOriginDefault}, nil
}

// OverlayStatus describes one overlay load. The zero value means no
// overlay was configured.
type OverlayStatus struct {
	Location string
	Origin   string
	Remote   bool
	// Disabled: the overlay is switched off (or never configured).
	Disabled bool
	// Present: the file exists / the URL answered.
	Present bool
	// Loaded: the overlay parsed and was merged.
	Loaded bool
	// Error and ErrorCode describe why a present overlay did not load.
	Error     string
	ErrorCode string
	// Providers and Models list what the overlay contributed, sorted;
	// models are "provider/model".
	Providers []string
	Models    []string
	Warnings  []string
}

// ParseOverlay decodes and validates an overlay body. Every failure wraps
// [ErrOverlayInvalid]. The result is keyed by provider id with ids and
// names backfilled and Model.Provider set.
func ParseOverlay(data []byte) (map[string]*Provider, error) {
	var top any
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, fmt.Errorf("%w: not valid JSON: %v", ErrOverlayInvalid, err)
	}
	obj, ok := top.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: top level must be an object keyed by provider id", ErrOverlayInvalid)
	}
	if err := validateOverlayShape(obj); err != nil {
		return nil, err
	}
	var providers map[string]*Provider
	if err := json.Unmarshal(data, &providers); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrOverlayInvalid, err)
	}
	for key, p := range providers {
		if p == nil {
			delete(providers, key)
			continue
		}
		if p.ID == "" {
			p.ID = key
		}
		if p.Name == "" {
			p.Name = p.ID
		}
		if p.Models == nil {
			p.Models = map[string]*Model{}
		}
		for mkey, m := range p.Models {
			if m == nil {
				delete(p.Models, mkey)
				continue
			}
			if m.ID == "" {
				m.ID = mkey
			}
			if m.Name == "" {
				m.Name = m.ID
			}
			m.Provider = p.ID
		}
	}
	return providers, nil
}

// validateOverlayShape checks the structure json.Unmarshal into typed
// structs would either accept silently (null, id mismatch) or report
// poorly.
func validateOverlayShape(obj map[string]any) error {
	for key, pv := range obj {
		if pv == nil {
			continue
		}
		p, ok := pv.(map[string]any)
		if !ok {
			return fmt.Errorf("%w: provider %q must be an object", ErrOverlayInvalid, key)
		}
		if id, ok := p["id"].(string); ok && id != "" && id != key {
			return fmt.Errorf("%w: provider map key %q != provider id %q", ErrOverlayInvalid, key, id)
		}
		mv, has := p["models"]
		if !has || mv == nil {
			continue
		}
		models, ok := mv.(map[string]any)
		if !ok {
			return fmt.Errorf("%w: provider %q: models must be an object keyed by model id", ErrOverlayInvalid, key)
		}
		for mkey, m := range models {
			if m == nil {
				continue
			}
			mo, ok := m.(map[string]any)
			if !ok {
				return fmt.Errorf("%w: model %q/%q must be an object", ErrOverlayInvalid, key, mkey)
			}
			if id, ok := mo["id"].(string); ok && id != "" && id != mkey {
				return fmt.Errorf("%w: model map key %q/%q != model id %q", ErrOverlayInvalid, key, mkey, id)
			}
		}
	}
	return nil
}

// MergeOverlay returns catalog with overlay merged in (see the rules at
// the top of this file) and a summary of what the overlay contributed.
// Neither input is modified: providers the overlay touches are copied.
func MergeOverlay(catalog, overlay map[string]*Provider) (map[string]*Provider, OverlayStatus) {
	merged := make(map[string]*Provider, len(catalog)+len(overlay))
	for id, p := range catalog {
		merged[id] = p
	}
	var res OverlayStatus
	for id, op := range overlay {
		if op == nil {
			continue
		}
		res.Providers = append(res.Providers, id)
		cp, exists := catalog[id]
		if !exists || cp == nil {
			merged[id] = op
			for mid, m := range op.Models {
				if m != nil {
					res.Models = append(res.Models, id+"/"+mid)
				}
			}
			res.Warnings = append(res.Warnings, cloudOnLoopbackWarnings(op)...)
			continue
		}
		next := *cp
		next.Models = make(map[string]*Model, len(cp.Models)+len(op.Models))
		for mid, m := range cp.Models {
			next.Models[mid] = m
		}
		for mid, m := range op.Models {
			if m == nil {
				continue
			}
			next.Models[mid] = m
			res.Models = append(res.Models, id+"/"+mid)
		}
		merged[id] = &next
		res.Warnings = append(res.Warnings, shadowWarning(cp, op)...)
	}
	sort.Strings(res.Providers)
	sort.Strings(res.Models)
	sort.Strings(res.Warnings)
	return merged, res
}

// shadowWarning notes provider-level fields an overlay set on a catalog
// provider id; they are ignored, only the models merge.
func shadowWarning(catalog, overlay *Provider) []string {
	var ignored []string
	if overlay.Name != "" && overlay.Name != overlay.ID && overlay.Name != catalog.Name {
		ignored = append(ignored, "name")
	}
	if overlay.API != "" && overlay.API != catalog.API {
		ignored = append(ignored, "api")
	}
	if overlay.NPM != "" && overlay.NPM != catalog.NPM {
		ignored = append(ignored, "npm")
	}
	if overlay.Doc != "" && overlay.Doc != catalog.Doc {
		ignored = append(ignored, "doc")
	}
	if len(overlay.Env) > 0 && strings.Join(overlay.Env, ",") != strings.Join(catalog.Env, ",") {
		ignored = append(ignored, "env")
	}
	if len(ignored) == 0 {
		return nil
	}
	return []string{fmt.Sprintf(
		"overlay provider %q is also a catalog provider: only its models merge; ignored provider fields: %s "+
			"(use another provider id to change them)",
		overlay.ID, strings.Join(ignored, ", "))}
}

// cloudOnLoopbackWarnings flags Ollama cloud-tagged models listed under a
// loopback provider. Locality is a provider fact (the API host), so such a
// model would read as local while its inference runs remotely.
func cloudOnLoopbackWarnings(p *Provider) []string {
	if !p.IsLocal() {
		return nil
	}
	var out []string
	for mid, m := range p.Models {
		if m == nil {
			continue
		}
		if strings.HasSuffix(mid, ":cloud") || strings.HasSuffix(mid, "-cloud") {
			out = append(out, fmt.Sprintf(
				"overlay model %s/%s looks like an Ollama cloud model but its provider is on a loopback host, "+
					"so it reads as local; list it under a provider whose api is the remote endpoint",
				p.ID, mid))
		}
	}
	return out
}

// InspectOverlay reports the state of spec without any network call: a
// remote overlay is reported as remote and not loaded. It backs `aim
// status`, which never touches the network.
func InspectOverlay(spec OverlaySpec) OverlayStatus {
	st := newOverlayStatus(spec)
	if st.Disabled || st.Remote {
		return st
	}
	data, status := readOverlayFile(spec.Location)
	finishOverlayStatus(&st, data, status)
	return st
}

// LoadOverlay reads spec (fetching it when remote) and parses it. The
// error is non-nil only for an explicit overlay file that does not exist
// ([ErrOverlayNotFound]); any other failure is reported in the returned
// status and leaves the overlay map nil, so callers keep a usable catalog.
func LoadOverlay(ctx context.Context, spec OverlaySpec, client *http.Client) (map[string]*Provider, OverlayStatus, error) {
	st := newOverlayStatus(spec)
	if st.Disabled {
		return nil, st, nil
	}
	var (
		data []byte
		rerr error
	)
	if st.Remote {
		data, rerr = fetchOverlay(ctx, spec.Location, client)
	} else {
		data, rerr = readOverlayFile(spec.Location)
	}
	if errors.Is(rerr, os.ErrNotExist) && spec.Explicit {
		st.ErrorCode = OverlayCodeNotFound
		st.Error = fmt.Sprintf("overlay file %s does not exist", spec.Location)
		return nil, st, &OverlayNotFoundError{Location: spec.Location}
	}
	finishOverlayStatus(&st, data, rerr)
	if !st.Loaded {
		return nil, st, nil
	}
	providers, _ := ParseOverlay(data) // validated in finishOverlayStatus
	return providers, st, nil
}

func newOverlayStatus(spec OverlaySpec) OverlayStatus {
	return OverlayStatus{
		Location: spec.Location,
		Origin:   spec.Origin,
		Remote:   spec.Remote(),
		Disabled: spec.Disabled(),
	}
}

// finishOverlayStatus folds a read result into st: absent file (quiet),
// read failure or invalid body (error + code), or success (loaded, with
// the provider/model lists a standalone parse yields).
func finishOverlayStatus(st *OverlayStatus, data []byte, rerr error) {
	if rerr != nil {
		if errors.Is(rerr, os.ErrNotExist) {
			return // not present: nothing to report
		}
		st.Present = true
		st.ErrorCode = OverlayCodeInvalid
		st.Error = rerr.Error()
		return
	}
	st.Present = true
	overlay, err := ParseOverlay(data)
	if err != nil {
		st.ErrorCode = OverlayCodeInvalid
		st.Error = err.Error()
		return
	}
	st.Loaded = true
	for id, p := range overlay {
		st.Providers = append(st.Providers, id)
		for mid := range p.Models {
			st.Models = append(st.Models, id+"/"+mid)
		}
	}
	sort.Strings(st.Providers)
	sort.Strings(st.Models)
}

func readOverlayFile(path string) ([]byte, error) {
	f, err := os.Open(path) // #nosec G304 -- user-chosen overlay path
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	body, err := io.ReadAll(io.LimitReader(f, MaxOverlaySize+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read %s: %v", ErrOverlayInvalid, path, err)
	}
	if len(body) > MaxOverlaySize {
		return nil, fmt.Errorf("%w: %s exceeds max size (%d bytes)", ErrOverlayInvalid, path, MaxOverlaySize)
	}
	return body, nil
}

func fetchOverlay(ctx context.Context, url string, client *http.Client) ([]byte, error) {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: create request: %v", ErrOverlayInvalid, err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: fetch %s: %v", ErrOverlayInvalid, url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: fetch %s: unexpected status %d", ErrOverlayInvalid, url, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxOverlaySize+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read %s: %v", ErrOverlayInvalid, url, err)
	}
	if len(body) > MaxOverlaySize {
		return nil, fmt.Errorf("%w: %s exceeds max size (%d bytes)", ErrOverlayInvalid, url, MaxOverlaySize)
	}
	return body, nil
}
