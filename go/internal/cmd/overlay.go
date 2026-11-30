package cmd

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"hop.top/aim"
	"hop.top/aim/internal/errs"
	"hop.top/kit/go/console/cli"
	"hop.top/kit/go/console/output"
)

// OverlayFlag is the name of the global flag that points aim at another
// overlay file or URL ("off" disables it). $AIM_OVERLAY is its env twin.
const OverlayFlag = "overlay"

// OverlayGlobal returns the cli.Flag to register on the root through
// cli.Config.Globals so every leaf, `aim status` included, honours
// --overlay.
func OverlayGlobal() cli.Flag {
	return cli.Flag{
		Name: OverlayFlag,
		Usage: "Local model overlay: file path or http(s) URL in the models.dev api.json shape, " +
			"or \"off\" (env: " + aim.OverlayEnv + ")",
	}
}

// overlaySpec resolves the overlay location for this invocation: --overlay,
// then $AIM_OVERLAY, then the default file in the XDG config dir.
func overlaySpec(root *cli.Root) aim.OverlaySpec {
	flag := ""
	if root != nil && root.Viper != nil {
		flag = root.Viper.GetString(OverlayFlag)
	}
	spec, err := aim.ResolveOverlay(flag)
	if err != nil {
		// No resolvable default location: run as a pure catalog.
		return aim.OverlaySpec{Origin: aim.OverlayOriginOff}
	}
	return spec
}

// newRegistry builds the registry every read leaf uses: the catalog with
// the resolved local overlay merged over it.
func newRegistry(root *cli.Root, opts ...aim.Option) *aim.Registry {
	opts = append(opts, aim.WithOverlay(overlaySpec(root)))
	return aim.NewRegistry(opts...)
}

// overlayMeta is the `_meta.overlay` block: where the overlay came from,
// whether it loaded, and which of the entries in this response it supplied.
type overlayMeta struct {
	Path      string   `json:"path"                 yaml:"path"`
	Origin    string   `json:"origin"               yaml:"origin"`
	Loaded    bool     `json:"loaded"               yaml:"loaded"`
	ErrorCode string   `json:"error_code,omitempty" yaml:"error_code,omitempty"`
	Error     string   `json:"error,omitempty"      yaml:"error,omitempty"`
	Providers []string `json:"providers,omitempty"  yaml:"providers,omitempty"`
	Models    []string `json:"models,omitempty"     yaml:"models,omitempty"`
}

// metaWithOverlay is the provenance envelope plus the overlay block.
type metaWithOverlay struct {
	output.Metadata `yaml:",inline"`
	Overlay         *overlayMeta `json:"overlay,omitempty" yaml:"overlay,omitempty"`
}

// overlayEnvelope is the {data, _meta, warnings} shape used when the
// overlay is in play.
type overlayEnvelope struct {
	Data     any             `json:"data"               yaml:"data"`
	Meta     metaWithOverlay `json:"_meta"              yaml:"_meta"`
	Warnings []string        `json:"warnings,omitempty" yaml:"warnings,omitempty"`
}

// overlayView builds the `_meta.overlay` block for a response, limited to
// the overlay entries that response contains. models are "provider/model"
// keys and providers are provider ids present in the response. It returns
// nil when no overlay file or URL took part (disabled, or the default
// file absent), which keeps the pre-overlay envelope byte-for-byte.
func overlayView(reg *aim.Registry, providers, models []string) *overlayMeta {
	st := reg.Overlay()
	if st.Disabled || (!st.Present && !st.Loaded) {
		return nil
	}
	ov := &overlayMeta{
		Path:      st.Location,
		Origin:    st.Origin,
		Loaded:    st.Loaded,
		ErrorCode: st.ErrorCode,
		Error:     st.Error,
	}
	if st.Loaded {
		ov.Providers = intersect(providers, st.Providers)
		ov.Models = intersect(models, st.Models)
	}
	return ov
}

// intersect returns the sorted elements of have that are also in
// available. Nil when empty.
func intersect(have, available []string) []string {
	set := make(map[string]struct{}, len(available))
	for _, a := range available {
		set[a] = struct{}{}
	}
	seen := map[string]struct{}{}
	var out []string
	for _, h := range have {
		if _, ok := set[h]; !ok {
			continue
		}
		if _, dup := seen[h]; dup {
			continue
		}
		seen[h] = struct{}{}
		out = append(out, h)
	}
	sort.Strings(out)
	return out
}

// overlayWarnings turns the overlay state into envelope warnings: a
// non-loading overlay (with its stable code and a runnable fix) and any
// merge advisories.
func overlayWarnings(reg *aim.Registry) []string {
	st := reg.Overlay()
	var out []string
	if st.ErrorCode != "" {
		out = append(out, fmt.Sprintf("overlay ignored (%s): %s; %s",
			st.ErrorCode, st.Error, errs.OverlayInvalidFix(st.Location)))
	}
	for _, w := range st.Warnings {
		out = append(out, "overlay: "+w)
	}
	return out
}

// modelKeys returns "provider/model" for each row.
func modelKeys(rows []modelRow) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Provider + "/" + r.ID
	}
	return out
}

// renderResult writes payload with provenance, the overlay block (when
// the overlay is in play) and warnings. Without an overlay block it is
// exactly [renderWithWarnings], so catalog-only output is unchanged.
func renderResult(
	stdout, stderr io.Writer,
	format output.Format,
	payload any,
	meta output.Metadata,
	ov *overlayMeta,
	warnings []string,
) error {
	if ov == nil {
		return renderWithWarnings(stdout, stderr, format, payload, meta, warnings)
	}
	switch format {
	case output.JSON, output.YAML:
		return output.Render(stdout, format, overlayEnvelope{
			Data:     payload,
			Meta:     metaWithOverlay{Metadata: meta, Overlay: ov},
			Warnings: warnings,
		})
	default:
		if err := renderEnvelope(stdout, stderr, format, payload, meta); err != nil {
			return err
		}
		writeOverlayFooter(stderr, ov)
		for _, w := range warnings {
			_, _ = fmt.Fprintf(stderr, "warning: %s\n", w)
		}
		return nil
	}
}

// writeOverlayFooter emits the one-line stderr overlay summary that
// accompanies the provenance footer for non-envelope formats.
func writeOverlayFooter(stderr io.Writer, ov *overlayMeta) {
	if stderr == nil || ov == nil {
		return
	}
	state := "loaded"
	if !ov.Loaded {
		state = "ignored"
	}
	_, _ = fmt.Fprintf(stderr, "Overlay: %s (%s, %d model(s) here)\n", ov.Path, state, len(ov.Models))
}

// overlayDetail is the payload of `aim overlay show`.
type overlayDetail struct {
	Path      string `table:"Path"      json:"path"                yaml:"path"`
	Origin    string `table:"Origin"    json:"origin"              yaml:"origin"`
	Remote    bool   `table:"Remote"    json:"remote"              yaml:"remote"`
	Loaded    bool   `table:"Loaded"    json:"loaded"              yaml:"loaded"`
	Providers string `table:"Providers" json:"providers,omitempty" yaml:"providers,omitempty"`
	Models    string `table:"Models"    json:"models,omitempty"    yaml:"models,omitempty"`
}

// overlayShowPayload is the structured form of overlayDetail, with real
// lists instead of table-friendly strings.
type overlayShowPayload struct {
	Path      string   `json:"path"                yaml:"path"`
	Origin    string   `json:"origin"              yaml:"origin"`
	Remote    bool     `json:"remote"              yaml:"remote"`
	Present   bool     `json:"present"             yaml:"present"`
	Loaded    bool     `json:"loaded"              yaml:"loaded"`
	Providers []string `json:"providers,omitempty" yaml:"providers,omitempty"`
	Models    []string `json:"models,omitempty"    yaml:"models,omitempty"`
	Warnings  []string `json:"warnings,omitempty"  yaml:"warnings,omitempty"`
}

// OverlayCmd returns the `overlay` group.
func OverlayCmd(root *cli.Root) *cobra.Command {
	group := &cobra.Command{
		Use:   "overlay",
		Short: "Inspect the local model overlay",
		Long: `The local model overlay is a user file in the models.dev api.json
shape that lists providers and models the catalog does not know (Ollama,
llama.cpp, mlx, ...). aim merges it over the catalog for list, show,
query, providers and status.`,
	}
	group.AddCommand(overlayShowCmd(root))
	// The bare group only prints help; hardenCommandGroups makes it
	// runnable, so it carries the same contract annotations as a leaf.
	cli.SetSideEffect(group, cli.SideEffectRead)
	cli.SetIdempotency(group, cli.IdempotencyYes)
	cli.SetTopLevelVerb(group)
	setExitCodes(group, exitCodesOverlay)
	return group
}

func overlayShowCmd(root *cli.Root) *cobra.Command {
	var formatFlag string

	cmd := &cobra.Command{
		Use:   "show",
		Short: "Validate the overlay and show what it contributes",
		Long: `Resolve the overlay location (--overlay, then $AIM_OVERLAY, then the
default file in the XDG config dir), read it, validate it and report the
providers and models it contributes. Unlike the read commands, which warn
and fall back to the catalog, this command fails on an invalid overlay:
it is the check to run after editing the file.

A URL overlay is fetched; a file overlay is only read. Nothing is
cached or written.

Examples:
  aim overlay show
  aim overlay show --overlay ./local-models.json --format json
`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			format := formatFlag
			if format == "" {
				format = root.Viper.GetString("format")
			}
			if format == "table" && !cmd.Flags().Changed("format") {
				format = defaultFormat()
			}

			spec := overlaySpec(root)
			overlay, st, err := aim.LoadOverlay(cmd.Context(), spec, nil)
			if err != nil {
				return errs.FromRefreshError(aim.DefaultSourceURL, err)
			}
			if st.ErrorCode != "" {
				return errs.OverlayInvalid(st.Location, fmt.Errorf("%s", st.Error))
			}
			if st.Loaded {
				_, merged := aim.MergeOverlay(nil, overlay)
				st.Warnings = merged.Warnings
			}

			payload := overlayShowPayload{
				Path:      st.Location,
				Origin:    st.Origin,
				Remote:    st.Remote,
				Present:   st.Present,
				Loaded:    st.Loaded,
				Providers: st.Providers,
				Models:    st.Models,
				Warnings:  st.Warnings,
			}
			meta := output.Metadata{Source: st.Location, Method: "file_read"}
			if st.Remote {
				meta.Method = "http_get"
			}
			meta.FetchedAt = time.Now().UTC()
			if format == output.Table {
				return renderOverlayDetail(cmd, st)
			}
			if flatFormats[format] {
				return renderEnvelope(cmd.OutOrStdout(), cmd.ErrOrStderr(), format, toOverlayDetail(st), meta)
			}
			return renderEnvelope(cmd.OutOrStdout(), cmd.ErrOrStderr(), format, payload, meta)
		},
	}

	cmd.Flags().StringVar(&formatFlag, "format", "", "Output format: table, json, yaml")

	cli.SetSideEffect(cmd, cli.SideEffectRead)
	cli.SetIdempotency(cmd, cli.IdempotencyYes)
	setExitCodes(cmd, exitCodesOverlay)
	_ = cli.SetOutputSchema(cmd, cli.OutputSchema{
		Type:    &overlayShowPayload{},
		Version: SchemaVersion,
	})
	_ = cli.SetExamples(cmd, []cli.Example{
		{Title: "Check the default overlay file", Command: "aim overlay show"},
		{Title: "Check another file", Command: "aim overlay show --overlay ./local-models.json --format json"},
	})
	_ = cli.SetNextSteps(cmd, []cli.NextStep{
		{
			When:    "overlay loads — see its models",
			Suggest: "aim list --provider <provider-id>",
			Reason:  "Overlay models list like any catalog model",
		},
		{
			When:    "overlay is invalid",
			Suggest: "aim overlay show --overlay <path>",
			Reason:  "Re-check the file after fixing it",
		},
		{
			When:    "inspect paths and state",
			Suggest: "aim status --format json",
			Reason:  "The overlay section shows the resolved path and load state",
		},
	})
	registerHints(root, "overlay show",
		output.Hint{Message: "List overlay models: `aim list --provider <provider-id>`."},
		output.Hint{Message: "Point at another file: `--overlay <path|url>` or `AIM_OVERLAY`."},
		output.Hint{Message: "Skip the overlay: `--overlay off`."},
	)
	installHintEmitter(root, cmd, "overlay show")
	return cmd
}

func toOverlayDetail(st aim.OverlayStatus) overlayDetail {
	return overlayDetail{
		Path:      st.Location,
		Origin:    st.Origin,
		Remote:    st.Remote,
		Loaded:    st.Loaded,
		Providers: strings.Join(st.Providers, ","),
		Models:    strings.Join(st.Models, ","),
	}
}

func renderOverlayDetail(cmd *cobra.Command, st aim.OverlayStatus) error {
	w := cmd.OutOrStdout()
	line := func(k, v string) { _, _ = fmt.Fprintf(w, "  %-10s %s\n", k+":", v) }
	state := "absent"
	switch {
	case st.Disabled:
		state = "off"
	case st.Loaded:
		state = "loaded"
	}
	_, _ = fmt.Fprintf(w, "overlay: %s\n", state)
	if st.Location != "" {
		line("Path", st.Location)
	}
	line("Origin", st.Origin)
	if st.Loaded {
		line("Providers", strings.Join(st.Providers, ", "))
		line("Models", fmt.Sprintf("%d", len(st.Models)))
		for _, m := range st.Models {
			_, _ = fmt.Fprintf(w, "    %s\n", m)
		}
	}
	for _, warn := range st.Warnings {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warning: %s\n", warn)
	}
	return nil
}
