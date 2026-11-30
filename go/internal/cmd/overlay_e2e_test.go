package cmd_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hop.top/aim"
	"hop.top/aim/internal/cmd"
	"hop.top/aim/internal/errs"
	"hop.top/kit/go/console/cli"
)

const overlayBody = `{
  "m3": {
    "id": "m3",
    "name": "m3 local",
    "api": "http://127.0.0.1:11435/v1",
    "npm": "@ai-sdk/openai-compatible",
    "models": {
      "qwen3:8b": {
        "id": "qwen3:8b", "name": "Qwen3 8B", "tool_call": true, "open_weights": true,
        "status": "up", "quantization": "q4_K_M",
        "modalities": {"input": ["text"], "output": ["text"]},
        "limit": {"context": 32768}
      }
    }
  }
}`

// overlayRoot is buildRoot plus the --overlay global and the overlay
// group, wired like cmd/aim/main.go.
func overlayRoot(t *testing.T) *cli.Root {
	t.Helper()
	root := cli.New(cli.Config{
		Name:            "aim",
		Version:         "0.0.0-test",
		Short:           "aim test",
		DisableValidate: true,
		Globals:         []cli.Flag{cmd.OverlayGlobal()},
	})
	root.Cmd.AddCommand(
		cmd.ListCmd(root),
		cmd.ShowCmd(root),
		cmd.ProvidersCmd(root),
		cmd.QueryCmd(root),
		cmd.OverlayCmd(root),
	)
	root.WrapRunE()
	return root
}

// isolate points XDG_CONFIG_HOME at an empty temp dir and clears
// AIM_OVERLAY so no host overlay leaks into a test.
func isolate(t *testing.T) string {
	t.Helper()
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("AIM_OVERLAY", "")
	return cfg
}

func writeOverlayFile(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "overlay.json")
	require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
	return p
}

// run executes argv and returns stdout, stderr and the RunE error.
func run(t *testing.T, root *cli.Root, argv ...string) (string, string, error) {
	t.Helper()
	var so, se bytes.Buffer
	root.Cmd.SetOut(&so)
	root.Cmd.SetErr(&se)
	root.Cmd.SetArgs(argv)
	err := root.Cmd.ExecuteContext(context.Background())
	return so.String(), se.String(), err
}

type listEnvelope struct {
	Data []struct {
		Provider string `json:"provider"`
		ID       string `json:"id"`
	} `json:"data"`
	Meta     map[string]any `json:"_meta"`
	Warnings []string       `json:"warnings"`
}

func decodeList(t *testing.T, stdout string) listEnvelope {
	t.Helper()
	var env listEnvelope
	require.NoError(t, json.Unmarshal([]byte(stdout), &env), stdout)
	return env
}

func overlayMetaOf(t *testing.T, env listEnvelope) map[string]any {
	t.Helper()
	ov, ok := env.Meta["overlay"].(map[string]any)
	require.True(t, ok, "_meta.overlay missing: %#v", env.Meta)
	return ov
}

func TestOverlay_ListSeesOverlayModels(t *testing.T) {
	primeCache(t)
	isolate(t)
	path := writeOverlayFile(t, overlayBody)
	root := overlayRoot(t)

	stdout, _, err := run(t, root, "list", "--provider", "m3", "--overlay", path, "--format", "json")
	require.NoError(t, err)
	env := decodeList(t, stdout)
	require.Len(t, env.Data, 1)
	assert.Equal(t, "qwen3:8b", env.Data[0].ID)

	ov := overlayMetaOf(t, env)
	assert.Equal(t, path, ov["path"])
	assert.Equal(t, "flag", ov["origin"])
	assert.Equal(t, true, ov["loaded"])
	assert.Equal(t, []any{"m3/qwen3:8b"}, ov["models"])
	assert.Empty(t, env.Warnings)
}

func TestOverlay_ListMetaOnlyNamesOverlayEntriesInResponse(t *testing.T) {
	primeCache(t)
	isolate(t)
	path := writeOverlayFile(t, overlayBody)
	root := overlayRoot(t)

	stdout, _, err := run(t, root, "list", "--provider", "openai", "--overlay", path, "--format", "json")
	require.NoError(t, err)
	env := decodeList(t, stdout)
	require.NotEmpty(t, env.Data)
	ov := overlayMetaOf(t, env)
	assert.Equal(t, true, ov["loaded"])
	assert.Nil(t, ov["models"], "no overlay entry in this response")
}

func TestOverlay_EnvVarAndDefaultFile(t *testing.T) {
	primeCache(t)
	cfg := isolate(t)
	path := writeOverlayFile(t, overlayBody)

	t.Setenv("AIM_OVERLAY", path)
	stdout, _, err := run(t, overlayRoot(t), "list", "--provider", "m3", "--format", "json")
	require.NoError(t, err)
	env := decodeList(t, stdout)
	require.Len(t, env.Data, 1)
	assert.Equal(t, "env", overlayMetaOf(t, env)["origin"])

	t.Setenv("AIM_OVERLAY", "")
	dir := filepath.Join(cfg, "hop", "aim")
	require.NoError(t, os.MkdirAll(dir, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "overlay.json"), []byte(overlayBody), 0o600))
	stdout, _, err = run(t, overlayRoot(t), "list", "--provider", "m3", "--format", "json")
	require.NoError(t, err)
	env = decodeList(t, stdout)
	require.Len(t, env.Data, 1)
	assert.Equal(t, "default", overlayMetaOf(t, env)["origin"])
}

func TestOverlay_FlagBeatsEnv(t *testing.T) {
	primeCache(t)
	isolate(t)
	t.Setenv("AIM_OVERLAY", filepath.Join(t.TempDir(), "missing.json"))
	path := writeOverlayFile(t, overlayBody)
	stdout, _, err := run(t, overlayRoot(t), "list", "--provider", "m3", "--overlay", path, "--format", "json")
	require.NoError(t, err)
	require.Len(t, decodeList(t, stdout).Data, 1)
}

func TestOverlay_NoOverlayLeavesEnvelopeUnchanged(t *testing.T) {
	primeCache(t)
	isolate(t)
	stdout, _, err := run(t, overlayRoot(t), "list", "--format", "json")
	require.NoError(t, err)
	env := decodeList(t, stdout)
	assert.NotContains(t, env.Meta, "overlay")
	assert.Empty(t, env.Warnings)
}

func TestOverlay_OffSkipsOverlay(t *testing.T) {
	primeCache(t)
	isolate(t)
	t.Setenv("AIM_OVERLAY", writeOverlayFile(t, overlayBody))
	stdout, _, err := run(t, overlayRoot(t), "list", "--provider", "m3", "--overlay", "off", "--format", "json")
	require.NoError(t, err)
	env := decodeList(t, stdout)
	assert.Empty(t, env.Data)
	assert.NotContains(t, env.Meta, "overlay")
}

func TestOverlay_InvalidWarnsAndCatalogStillWorks(t *testing.T) {
	primeCache(t)
	isolate(t)
	path := writeOverlayFile(t, `{"p":{"id":"other"}}`)
	stdout, _, err := run(t, overlayRoot(t), "list", "--overlay", path, "--format", "json")
	require.NoError(t, err, "an invalid overlay must not fail a read")
	env := decodeList(t, stdout)
	assert.NotEmpty(t, env.Data, "catalog still listed")

	ov := overlayMetaOf(t, env)
	assert.Equal(t, false, ov["loaded"])
	assert.Equal(t, errs.CodeOverlayInvalid, ov["error_code"])
	require.Len(t, env.Warnings, 1)
	assert.Contains(t, env.Warnings[0], errs.CodeOverlayInvalid)
	assert.Contains(t, env.Warnings[0], "aim overlay show --overlay "+path)
}

func TestOverlay_ExplicitMissingFailsNotFound(t *testing.T) {
	primeCache(t)
	isolate(t)
	missing := filepath.Join(t.TempDir(), "nope.json")
	for _, argv := range [][]string{
		{"list", "--overlay", missing, "--format", "json"},
		{"providers", "--overlay", missing, "--format", "json"},
		{"query", "tool_call:true", "--overlay", missing, "--format", "json"},
		{"show", "openai", "gpt-4o", "--overlay", missing, "--format", "json"},
	} {
		_, se, err := run(t, overlayRoot(t), argv...)
		require.Error(t, err, argv)
		env := extractEnvelope(t, se)
		assert.Equal(t, errs.CodeOverlayNotFound, env["code"], argv)
		assert.Equal(t, float64(3), env["exit_code"], argv)
		assert.NotEmpty(t, env["suggested_fix"], argv)
	}
}

func TestOverlay_ShowProvidersQuery(t *testing.T) {
	primeCache(t)
	isolate(t)
	path := writeOverlayFile(t, overlayBody)

	stdout, _, err := run(t, overlayRoot(t), "show", "m3", "qwen3:8b", "--overlay", path, "--format", "json")
	require.NoError(t, err)
	var sh struct {
		Data map[string]any `json:"data"`
		Meta map[string]any `json:"_meta"`
	}
	require.NoError(t, json.Unmarshal([]byte(stdout), &sh))
	assert.Equal(t, "Qwen3 8B", sh.Data["name"])
	assert.Equal(t, []any{"m3/qwen3:8b"}, sh.Meta["overlay"].(map[string]any)["models"])

	stdout, _, err = run(t, overlayRoot(t), "providers", "--overlay", path, "--format", "json")
	require.NoError(t, err)
	var pr struct {
		Data []struct {
			ID     string `json:"id"`
			Models int    `json:"models"`
		} `json:"data"`
		Meta map[string]any `json:"_meta"`
	}
	require.NoError(t, json.Unmarshal([]byte(stdout), &pr))
	found := false
	for _, p := range pr.Data {
		if p.ID == "m3" {
			found = true
			assert.Equal(t, 1, p.Models)
		}
	}
	assert.True(t, found, "m3 listed")
	assert.Equal(t, []any{"m3"}, pr.Meta["overlay"].(map[string]any)["providers"])

	stdout, _, err = run(t, overlayRoot(t), "query", "provider:m3 tool_call:true", "--overlay", path, "--format", "json")
	require.NoError(t, err)
	require.Len(t, decodeList(t, stdout).Data, 1)
}

func TestOverlay_TableFooterNamesOverlay(t *testing.T) {
	primeCache(t)
	isolate(t)
	path := writeOverlayFile(t, overlayBody)
	_, se, err := run(t, overlayRoot(t), "list", "--provider", "m3", "--overlay", path, "--format", "table")
	require.NoError(t, err)
	assert.Contains(t, se, "Overlay: "+path)
}

func TestOverlayShow_Valid(t *testing.T) {
	isolate(t)
	path := writeOverlayFile(t, overlayBody)
	stdout, _, err := run(t, overlayRoot(t), "overlay", "show", "--overlay", path, "--format", "json")
	require.NoError(t, err)
	var env struct {
		Data struct {
			Path      string   `json:"path"`
			Loaded    bool     `json:"loaded"`
			Providers []string `json:"providers"`
			Models    []string `json:"models"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal([]byte(stdout), &env))
	assert.True(t, env.Data.Loaded)
	assert.Equal(t, []string{"m3"}, env.Data.Providers)
	assert.Equal(t, []string{"m3/qwen3:8b"}, env.Data.Models)
}

func TestOverlayShow_InvalidFailsWithEnvelope(t *testing.T) {
	isolate(t)
	path := writeOverlayFile(t, `[]`)
	_, se, err := run(t, overlayRoot(t), "overlay", "show", "--overlay", path, "--format", "json")
	require.Error(t, err)
	env := extractEnvelope(t, se)
	assert.Equal(t, errs.CodeOverlayInvalid, env["code"])
	assert.Equal(t, float64(2), env["exit_code"])
	assert.Contains(t, env["suggested_fix"], "aim overlay show --overlay "+path)
}

func TestOverlayShow_AbsentDefaultIsNotAnError(t *testing.T) {
	isolate(t)
	stdout, _, err := run(t, overlayRoot(t), "overlay", "show", "--format", "json")
	require.NoError(t, err)
	assert.Contains(t, stdout, `"loaded": false`)
}

// TestOverlay_LibraryParity: the CLI sees what the library sees.
func TestOverlay_LibraryParity(t *testing.T) {
	primeCache(t)
	isolate(t)
	path := writeOverlayFile(t, overlayBody)
	reg := aim.NewRegistry(aim.WithOverlayFile(path))
	got, err := reg.Models(context.Background(), aim.Filter{Provider: "m3"})
	require.NoError(t, err)
	assert.Len(t, got, 1)
}
