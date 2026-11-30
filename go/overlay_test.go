package aim

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// overlayVectorFile is spec/fixtures/overlay-vectors.json.
type overlayVectorFile struct {
	Catalog string          `json:"catalog"`
	Cases   []overlayVector `json:"cases"`
}

type overlayVector struct {
	Description string          `json:"description"`
	Overlay     json.RawMessage `json:"overlay"`
	Expected    struct {
		Valid         bool                         `json:"valid"`
		Providers     []string                     `json:"providers"`
		Models        []string                     `json:"models"`
		OverlayModels []string                     `json:"overlay_models"`
		ProviderField map[string]map[string]string `json:"provider_fields"`
		ModelFields   map[string]map[string]any    `json:"model_fields"`
		Local         map[string]bool              `json:"local"`
	} `json:"expected"`
}

func loadOverlayVectors(t *testing.T) (map[string]*Provider, []overlayVector) {
	t.Helper()
	var vf overlayVectorFile
	loadJSON(t, "../spec/fixtures/overlay-vectors.json", &vf)
	require.NotEmpty(t, vf.Cases)
	var catalog map[string]*Provider
	loadJSON(t, "../spec/fixtures/"+vf.Catalog, &catalog)
	backfillProviders(catalog)
	return catalog, vf.Cases
}

func modelKeys(providers map[string]*Provider) []string {
	var out []string
	for pid, p := range providers {
		for mid := range p.Models {
			out = append(out, pid+"/"+mid)
		}
	}
	return out
}

func providerKeys(providers map[string]*Provider) []string {
	var out []string
	for pid := range providers {
		out = append(out, pid)
	}
	return out
}

func TestOverlay_Vectors(t *testing.T) {
	catalog, cases := loadOverlayVectors(t)
	for _, v := range cases {
		t.Run(v.Description, func(t *testing.T) {
			overlay, err := ParseOverlay(v.Overlay)
			if !v.Expected.Valid {
				require.Error(t, err)
				assert.ErrorIs(t, err, ErrOverlayInvalid)
				return
			}
			require.NoError(t, err)

			merged, res := MergeOverlay(catalog, overlay)
			assert.ElementsMatch(t, v.Expected.Providers, providerKeys(merged), "providers")
			assert.ElementsMatch(t, v.Expected.Models, modelKeys(merged), "models")
			assert.ElementsMatch(t, v.Expected.OverlayModels, res.Models, "overlay models")

			for pid, want := range v.Expected.ProviderField {
				p := merged[pid]
				require.NotNil(t, p, pid)
				assert.Equal(t, pid, p.ID)
				if n, ok := want["name"]; ok {
					assert.Equal(t, n, p.Name, pid+" name")
				}
				if a, ok := want["api"]; ok {
					assert.Equal(t, a, p.API, pid+" api")
				}
			}
			for key, want := range v.Expected.ModelFields {
				pid, mid := splitKey(t, key)
				m := merged[pid].Models[mid]
				require.NotNil(t, m, key)
				assert.Equal(t, pid, m.Provider, key+" provider backfill")
				assert.Equal(t, mid, m.ID, key+" id")
				for f, w := range want {
					switch f {
					case "name":
						assert.Equal(t, w, m.Name, key+" name")
					case "family":
						assert.Equal(t, w, m.Family, key+" family")
					case "tool_call":
						assert.Equal(t, w, m.ToolCall, key+" tool_call")
					case "limit_context":
						assert.EqualValues(t, w, m.Limit.Context, key+" limit.context")
					default:
						t.Fatalf("unknown model field %q in vector", f)
					}
				}
			}
			for pid, want := range v.Expected.Local {
				assert.Equal(t, want, merged[pid].IsLocal(), pid+" IsLocal")
			}
		})
	}
}

func splitKey(t *testing.T, key string) (string, string) {
	t.Helper()
	for i := 0; i < len(key); i++ {
		if key[i] == '/' {
			return key[:i], key[i+1:]
		}
	}
	t.Fatalf("bad key %q", key)
	return "", ""
}

// TestMergeOverlay_DoesNotMutateCatalog: the catalog map (also the cache's
// decoded payload) must survive a merge untouched.
func TestMergeOverlay_DoesNotMutateCatalog(t *testing.T) {
	catalog, _ := loadOverlayVectors(t)
	before := modelKeys(catalog)
	overlay, err := ParseOverlay([]byte(`{"ollama":{"models":{"new":{}}},"fresh":{"models":{"a":{}}}}`))
	require.NoError(t, err)
	merged, _ := MergeOverlay(catalog, overlay)
	assert.Contains(t, modelKeys(merged), "ollama/new")
	assert.ElementsMatch(t, before, modelKeys(catalog))
	assert.NotContains(t, catalog, "fresh")
}

func TestParseOverlay_WrongFieldTypeIsInvalid(t *testing.T) {
	_, err := ParseOverlay([]byte(`{"p":{"models":{"a":{"tool_call":"yes"}}}}`))
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrOverlayInvalid)
}

func TestParseOverlay_NotJSONIsInvalid(t *testing.T) {
	_, err := ParseOverlay([]byte(`{nope`))
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrOverlayInvalid)
}

func TestMergeOverlay_Warnings(t *testing.T) {
	catalog, _ := loadOverlayVectors(t)
	overlay, err := ParseOverlay([]byte(`{
	  "loc":{"api":"http://127.0.0.1:11434/v1","models":{"gpt-oss:120b-cloud":{},"llama3:latest":{}}},
	  "ollama":{"name":"Other","api":"https://x.example/v1","models":{"a":{}}}
	}`))
	require.NoError(t, err)
	_, res := MergeOverlay(catalog, overlay)
	joined := ""
	for _, w := range res.Warnings {
		joined += w + "\n"
	}
	assert.Contains(t, joined, "loc/gpt-oss:120b-cloud", "cloud-tagged model on loopback provider")
	assert.NotContains(t, joined, "llama3:latest")
	assert.Contains(t, joined, "ollama", "shadowed provider-level fields")
}

func TestResolveOverlay_Precedence(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("AIM_OVERLAY", "")

	s, err := ResolveOverlay("")
	require.NoError(t, err)
	assert.Equal(t, OverlayOriginDefault, s.Origin)
	assert.False(t, s.Explicit)
	assert.Equal(t, filepath.Join(cfg, "hop", "aim", "overlay.json"), s.Location)

	t.Setenv("AIM_OVERLAY", "/env/overlay.json")
	s, err = ResolveOverlay("")
	require.NoError(t, err)
	assert.Equal(t, OverlayOriginEnv, s.Origin)
	assert.True(t, s.Explicit)
	assert.Equal(t, "/env/overlay.json", s.Location)

	s, err = ResolveOverlay("/flag/overlay.json")
	require.NoError(t, err)
	assert.Equal(t, OverlayOriginFlag, s.Origin)
	assert.Equal(t, "/flag/overlay.json", s.Location)

	s, err = ResolveOverlay("off")
	require.NoError(t, err)
	assert.True(t, s.Disabled())

	t.Setenv("AIM_OVERLAY", "off")
	s, err = ResolveOverlay("")
	require.NoError(t, err)
	assert.True(t, s.Disabled())
}

func TestOverlaySpec_Remote(t *testing.T) {
	assert.True(t, OverlaySpec{Location: "https://example.com/o.json"}.Remote())
	assert.True(t, OverlaySpec{Location: "http://127.0.0.1:9/o.json"}.Remote())
	assert.False(t, OverlaySpec{Location: "/etc/o.json"}.Remote())
	assert.False(t, OverlaySpec{Location: "rel/o.json"}.Remote())
}

func writeOverlay(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "overlay.json")
	require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
	return p
}

func overlayRegistry(t *testing.T, opts ...Option) *Registry {
	t.Helper()
	catalog, _ := loadOverlayVectors(t)
	base := []Option{
		WithSource(newStaticSource(catalog)),
		WithCacheOpts(WithCacheDir(t.TempDir())),
	}
	return NewRegistry(append(base, opts...)...)
}

const m3Overlay = `{"m3":{"id":"m3","name":"m3","api":"http://127.0.0.1:11435/v1",
 "npm":"@ai-sdk/openai-compatible","models":{"qwen3:8b":{"id":"qwen3:8b","name":"Qwen3 8B","tool_call":true,
 "modalities":{"input":["text"],"output":["text"]},"limit":{"context":32768}}}}}`

func TestRegistry_OverlayMergedIntoModels(t *testing.T) {
	path := writeOverlay(t, m3Overlay)
	reg := overlayRegistry(t, WithOverlayFile(path))
	ctx := context.Background()

	got, err := reg.Models(ctx, Filter{Provider: "m3"})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "qwen3:8b", got[0].ID)
	assert.Equal(t, "m3", got[0].Provider)

	m, ok, err := reg.Get(ctx, "m3", "qwen3:8b")
	require.NoError(t, err)
	require.True(t, ok)
	assert.True(t, m.ToolCall)

	p, ok, err := reg.Provider(ctx, "m3")
	require.NoError(t, err)
	require.True(t, ok)
	assert.True(t, p.IsLocal())

	provs, err := reg.Providers(ctx)
	require.NoError(t, err)
	ids := []string{}
	for _, p := range provs {
		ids = append(ids, p.ID)
	}
	assert.Contains(t, ids, "m3")

	q, err := reg.Query(ctx, "provider:m3 tool_call:true")
	require.NoError(t, err)
	assert.Len(t, q, 1)

	st := reg.Overlay()
	assert.True(t, st.Loaded)
	assert.Equal(t, path, st.Location)
	assert.Equal(t, []string{"m3"}, st.Providers)
	assert.Equal(t, []string{"m3/qwen3:8b"}, st.Models)
	assert.True(t, reg.FromOverlay("m3", "qwen3:8b"))
	assert.False(t, reg.FromOverlay("openai", "gpt-4o"))
}

func TestRegistry_NoOverlayOptionIsPureCatalog(t *testing.T) {
	reg := overlayRegistry(t)
	_, err := reg.Models(context.Background(), Filter{})
	require.NoError(t, err)
	st := reg.Overlay()
	assert.True(t, st.Disabled)
	assert.False(t, st.Loaded)
}

func TestRegistry_DefaultOverlayMissingIsQuiet(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	reg := overlayRegistry(t, WithDefaultOverlay())
	got, err := reg.Models(context.Background(), Filter{})
	require.NoError(t, err)
	assert.Len(t, got, 5)
	st := reg.Overlay()
	assert.False(t, st.Present)
	assert.False(t, st.Loaded)
	assert.Empty(t, st.Error)
}

func TestRegistry_DefaultOverlayPicksUpXDGFile(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	dir := filepath.Join(cfg, "hop", "aim")
	require.NoError(t, os.MkdirAll(dir, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "overlay.json"), []byte(m3Overlay), 0o600))

	reg := overlayRegistry(t, WithDefaultOverlay())
	got, err := reg.Models(context.Background(), Filter{Provider: "m3"})
	require.NoError(t, err)
	assert.Len(t, got, 1)
	assert.True(t, reg.Overlay().Loaded)
}

func TestRegistry_ExplicitOverlayMissingFails(t *testing.T) {
	reg := overlayRegistry(t, WithOverlayFile(filepath.Join(t.TempDir(), "nope.json")))
	_, err := reg.Models(context.Background(), Filter{})
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrOverlayNotFound)
}

func TestRegistry_InvalidOverlayWarnsAndKeepsCatalog(t *testing.T) {
	path := writeOverlay(t, `{"p":{"id":"other","models":{}}}`)
	reg := overlayRegistry(t, WithOverlayFile(path))
	got, err := reg.Models(context.Background(), Filter{})
	require.NoError(t, err, "invalid overlay must not fail the catalog")
	assert.Len(t, got, 5)
	st := reg.Overlay()
	assert.False(t, st.Loaded)
	assert.True(t, st.Present)
	assert.NotEmpty(t, st.Error)
	assert.Equal(t, OverlayCodeInvalid, st.ErrorCode)
}

func TestRegistry_OverlayURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(m3Overlay))
	}))
	defer srv.Close()
	reg := overlayRegistry(t, WithOverlayFile(srv.URL+"/overlay.json"))
	got, err := reg.Models(context.Background(), Filter{Provider: "m3"})
	require.NoError(t, err)
	assert.Len(t, got, 1)
	assert.True(t, reg.Overlay().Remote)
}

func TestRegistry_OverlayURLFailureWarns(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	reg := overlayRegistry(t, WithOverlayFile(srv.URL+"/overlay.json"))
	got, err := reg.Models(context.Background(), Filter{})
	require.NoError(t, err)
	assert.Len(t, got, 5)
	assert.NotEmpty(t, reg.Overlay().Error)
}

func TestRegistry_OverlayOffDisables(t *testing.T) {
	path := writeOverlay(t, m3Overlay)
	t.Setenv("AIM_OVERLAY", path)
	spec, err := ResolveOverlay("off")
	require.NoError(t, err)
	reg := overlayRegistry(t, WithOverlay(spec))
	got, err := reg.Models(context.Background(), Filter{Provider: "m3"})
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestRegistry_OverlayRefreshReReadsFile(t *testing.T) {
	path := writeOverlay(t, `{}`)
	reg := overlayRegistry(t, WithOverlayFile(path))
	ctx := context.Background()
	got, err := reg.Models(ctx, Filter{Provider: "m3"})
	require.NoError(t, err)
	assert.Empty(t, got)

	require.NoError(t, os.WriteFile(path, []byte(m3Overlay), 0o600))
	require.NoError(t, reg.Refresh(ctx))
	got, err = reg.Models(ctx, Filter{Provider: "m3"})
	require.NoError(t, err)
	assert.Len(t, got, 1)
}

func TestInspectOverlay_NoNetwork(t *testing.T) {
	st := InspectOverlay(OverlaySpec{Location: "https://example.invalid/o.json", Origin: OverlayOriginFlag, Explicit: true})
	assert.True(t, st.Remote)
	assert.False(t, st.Loaded)
	assert.Empty(t, st.Error)
}

func TestInspectOverlay_File(t *testing.T) {
	path := writeOverlay(t, m3Overlay)
	st := InspectOverlay(OverlaySpec{Location: path, Origin: OverlayOriginFlag, Explicit: true})
	assert.True(t, st.Present)
	assert.True(t, st.Loaded)
	assert.Equal(t, []string{"m3/qwen3:8b"}, st.Models)

	st = InspectOverlay(OverlaySpec{Location: writeOverlay(t, `[]`), Origin: OverlayOriginFlag, Explicit: true})
	assert.True(t, st.Present)
	assert.False(t, st.Loaded)
	assert.Equal(t, OverlayCodeInvalid, st.ErrorCode)

	st = InspectOverlay(OverlaySpec{Location: filepath.Join(t.TempDir(), "x.json"), Origin: OverlayOriginDefault})
	assert.False(t, st.Present)
	assert.Empty(t, st.Error)
}
