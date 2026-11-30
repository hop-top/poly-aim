package aim

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultCacheTTL is the default in-memory TTL for the registry's provider map.
	DefaultCacheTTL = 24 * time.Hour
)

// Registry is an AI model registry backed by one or more [Source] implementations.
// It provides lazy-loaded, concurrency-safe access to providers and models.
//
// By default it uses [ModelsDevSource] with a 24 h in-memory TTL. Supply
// [WithSource] to change the data source or [WithCacheOpts] to tune caching.
type Registry struct {
	source Source
	cache  *Cache // nil until buildCache is called

	// cacheOpts are applied to the Cache when it is built lazily.
	cacheOpts []CacheOption

	// overlay is where the local overlay is read from; the zero value
	// (Disabled) leaves the registry a pure catalog.
	overlay       OverlaySpec
	overlayClient *http.Client
	overlayStatus OverlayStatus
	overlayKeys   map[string]struct{} // "provider/model" entries from the overlay

	mu        sync.RWMutex
	providers map[string]*Provider // nil until first fetch
	fetchedAt time.Time
	ttl       time.Duration
}

// Option configures a [Registry].
type Option func(*Registry)

// WithSource overrides the data source used by the registry.
func WithSource(s Source) Option {
	return func(r *Registry) { r.source = s }
}

// WithCacheOpts passes [CacheOption] values to the underlying [Cache].
// Use [WithCacheDir] and [WithTTL] (defined in cache.go) as inputs.
//
//	reg := aim.NewRegistry(aim.WithCacheOpts(aim.WithCacheDir("/tmp/aim"), aim.WithTTL(time.Hour)))
func WithCacheOpts(opts ...CacheOption) Option {
	return func(r *Registry) { r.cacheOpts = append(r.cacheOpts, opts...) }
}

// WithOverlay merges the local overlay described by spec over the catalog
// on every load. See [OverlaySpec] and [ResolveOverlay].
func WithOverlay(spec OverlaySpec) Option {
	return func(r *Registry) { r.overlay = spec }
}

// WithOverlayFile merges the overlay at location (a file path or an
// http(s) URL) over the catalog. The location is explicit: a missing file
// makes loads fail with [ErrOverlayNotFound]. A present but invalid
// overlay never fails a load; see [Registry.Overlay].
func WithOverlayFile(location string) Option {
	return WithOverlay(OverlaySpec{Location: location, Origin: OverlayOriginFlag, Explicit: true})
}

// WithDefaultOverlay merges the default overlay file
// ([DefaultOverlayPath]) when it exists. It honours $AIM_OVERLAY like the
// CLI: a set value names an explicit overlay, "off" disables it.
func WithDefaultOverlay() Option {
	return func(r *Registry) {
		spec, err := ResolveOverlay("")
		if err != nil {
			return
		}
		r.overlay = spec
	}
}

// WithOverlayClient sets the HTTP client used to fetch a URL overlay.
func WithOverlayClient(c *http.Client) Option {
	return func(r *Registry) { r.overlayClient = c }
}

// NewRegistry creates a Registry with sensible defaults.
// Default source: [ModelsDevSource].
// Default cache: XDG cache at {xdg.CacheDir("hop")}/aim/ with 24 h TTL.
func NewRegistry(opts ...Option) *Registry {
	r := &Registry{
		source: &ModelsDevSource{},
		ttl:    DefaultCacheTTL,
	}
	for _, o := range opts {
		o(r)
	}
	return r
}

// Refresh forces a full cache refresh from the source.
func (r *Registry) Refresh(ctx context.Context) error {
	c := r.getCache()
	providers, err := c.Refresh(ctx, true)
	if err != nil {
		return fmt.Errorf("aim: refresh: %w", err)
	}
	providers, err = r.applyOverlay(ctx, providers)
	if err != nil {
		return fmt.Errorf("aim: refresh: %w", err)
	}
	r.mu.Lock()
	r.providers = providers
	r.fetchedAt = time.Now()
	r.mu.Unlock()
	return nil
}

// Providers returns all known providers sorted alphabetically by Provider.ID.
func (r *Registry) Providers(ctx context.Context) ([]Provider, error) {
	if err := r.ensureLoaded(ctx); err != nil {
		return nil, err
	}
	r.mu.RLock()
	out := make([]Provider, 0, len(r.providers))
	for _, p := range r.providers {
		out = append(out, *p)
	}
	r.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// Models returns models matching all non-zero Filter fields (AND logic).
// Auto-fetches from the source on first call if the cache is empty.
//
// Modality filter uses subset containment:
// Filter.Input ⊆ Model.Modalities.Input (and same for Output).
func (r *Registry) Models(ctx context.Context, f Filter) ([]Model, error) {
	if err := r.ensureLoaded(ctx); err != nil {
		return nil, err
	}

	r.mu.RLock()
	defer r.mu.RUnlock()

	var results []Model
	for _, p := range r.providers {
		for _, m := range p.Models {
			if m == nil {
				continue
			}
			if matchesFilter(*m, f) {
				results = append(results, *m)
			}
		}
	}
	// stable order: provider then model ID
	sort.Slice(results, func(i, j int) bool {
		if results[i].Provider != results[j].Provider {
			return results[i].Provider < results[j].Provider
		}
		return results[i].ID < results[j].ID
	})
	return results, nil
}

// Get returns a model by provider ID and model ID (wire IDs, not display names).
// Returns (model, true, nil) when found; (zero, false, nil) when not found.
func (r *Registry) Get(ctx context.Context, providerID, modelID string) (Model, bool, error) {
	if err := r.ensureLoaded(ctx); err != nil {
		return Model{}, false, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.providers[providerID]
	if !ok {
		return Model{}, false, nil
	}
	m, ok := p.Models[modelID]
	if !ok || m == nil {
		return Model{}, false, nil
	}
	return *m, true, nil
}

// Query parses q with [ParseQuery] then calls [Registry.Models].
func (r *Registry) Query(ctx context.Context, q string) ([]Model, error) {
	f, err := ParseQuery(q)
	if err != nil {
		return nil, err
	}
	return r.Models(ctx, f)
}

// ensureLoaded fetches from the source if the cache is empty or TTL expired.
func (r *Registry) ensureLoaded(ctx context.Context) error {
	r.mu.RLock()
	loaded := r.providers != nil && (r.ttl <= 0 || time.Since(r.fetchedAt) < r.ttl)
	r.mu.RUnlock()
	if loaded {
		return nil
	}

	c := r.getCache()
	providers, err := c.Refresh(ctx, false)
	if err != nil {
		return fmt.Errorf("aim: load: %w", err)
	}
	providers, err = r.applyOverlay(ctx, providers)
	if err != nil {
		return fmt.Errorf("aim: load: %w", err)
	}
	r.mu.Lock()
	r.providers = providers
	r.fetchedAt = time.Now()
	r.mu.Unlock()
	return nil
}

// applyOverlay merges the configured overlay into catalog and records the
// outcome for [Registry.Overlay]. An invalid overlay leaves the catalog as
// is; only an explicit, missing overlay file is an error.
func (r *Registry) applyOverlay(ctx context.Context, catalog map[string]*Provider) (map[string]*Provider, error) {
	r.mu.RLock()
	spec, client := r.overlay, r.overlayClient
	r.mu.RUnlock()

	overlay, st, err := LoadOverlay(ctx, spec, client)
	if err != nil {
		r.mu.Lock()
		r.overlayStatus = st
		r.mu.Unlock()
		return nil, err
	}
	merged := catalog
	keys := map[string]struct{}{}
	if st.Loaded {
		var res OverlayStatus
		merged, res = MergeOverlay(catalog, overlay)
		st.Warnings = res.Warnings
		for _, k := range res.Models {
			keys[k] = struct{}{}
		}
	}
	r.mu.Lock()
	r.overlayStatus = st
	r.overlayKeys = keys
	r.mu.Unlock()
	return merged, nil
}

// Overlay returns the outcome of the last overlay load: where it was read
// from, whether it loaded, why not, and what it contributed. Before the
// first load it reports only the configured location.
func (r *Registry) Overlay() OverlayStatus {
	r.mu.RLock()
	defer r.mu.RUnlock()
	st := r.overlayStatus
	if st.Location == "" && st.Origin == "" {
		st = newOverlayStatus(r.overlay)
	}
	return st
}

// FromOverlay reports whether the model providerID/modelID comes from the
// overlay (added by it, or replaced by it).
func (r *Registry) FromOverlay(providerID, modelID string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.overlayKeys[providerID+"/"+modelID]
	return ok
}

// getCache returns the Registry's Cache, building it lazily on first use.
func (r *Registry) getCache() *Cache {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cache == nil {
		r.cache = NewCache(r.source, r.cacheOpts...)
	}
	return r.cache
}

// Cache returns the Registry's underlying [Cache], building it lazily
// on first access. Callers use it to read provenance ([Cache.Meta]) for
// envelope output without forcing a refresh.
func (r *Registry) Cache() *Cache {
	return r.getCache()
}

// SourceURL returns the upstream source URL the registry's [Source] will
// fetch from. Returns [DefaultSourceURL] when the active source is the
// default [ModelsDevSource] with no URL override, or the empty string
// when the source is a custom implementation that doesn't expose a URL.
func (r *Registry) SourceURL() string {
	r.mu.RLock()
	src := r.source
	r.mu.RUnlock()
	if mds, ok := src.(*ModelsDevSource); ok {
		if mds.URL != "" {
			return mds.URL
		}
		return DefaultSourceURL
	}
	return ""
}

// matchesFilter reports whether m satisfies every non-zero field in f.
func matchesFilter(m Model, f Filter) bool {
	if f.Provider != "" && m.Provider != f.Provider {
		return false
	}
	if f.Family != "" && m.Family != f.Family {
		return false
	}
	if !subsetOf(f.Input, m.Modalities.Input) {
		return false
	}
	if !subsetOf(f.Output, m.Modalities.Output) {
		return false
	}
	if f.ToolCall != nil && m.ToolCall != *f.ToolCall {
		return false
	}
	if f.Reasoning != nil && m.Reasoning != *f.Reasoning {
		return false
	}
	if f.OpenWeights != nil && m.OpenWeights != *f.OpenWeights {
		return false
	}
	if f.StructuredOutput != nil && m.StructuredOutput != *f.StructuredOutput {
		return false
	}
	if f.Temperature != nil && m.Temperature != *f.Temperature {
		return false
	}
	if f.Query != "" && !matchesQuery(m, f.Query) {
		return false
	}
	return true
}

// subsetOf reports whether every element of need is present in have.
func subsetOf(need, have []string) bool {
	if len(need) == 0 {
		return true
	}
	set := make(map[string]struct{}, len(have))
	for _, v := range have {
		set[v] = struct{}{}
	}
	for _, v := range need {
		if _, ok := set[v]; !ok {
			return false
		}
	}
	return true
}

// matchesQuery performs a case-insensitive substring match against Model.ID
// and Model.Name.
func matchesQuery(m Model, q string) bool {
	lower := strings.ToLower(q)
	return strings.Contains(strings.ToLower(m.ID), lower) ||
		strings.Contains(strings.ToLower(m.Name), lower)
}
