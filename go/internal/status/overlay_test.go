package status

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hop.top/kit/go/console/cli"
)

func overlaySection(t *testing.T, flag string) cli.StatusSection {
	t.Helper()
	sec, err := Overlay(func() string { return flag })(context.Background())
	require.NoError(t, err)
	assert.Equal(t, titleOverlay, sec.Title)
	return sec
}

func writeFile(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "overlay.json")
	require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
	return p
}

func TestOverlay_Loaded(t *testing.T) {
	t.Setenv("AIM_OVERLAY", "")
	p := writeFile(t, `{"m3":{"api":"http://127.0.0.1:1/v1","models":{"a":{},"b":{}}}}`)
	sec := overlaySection(t, p)
	assert.Equal(t, cli.StatusOK, sec.Status)
	d := sec.Data.(OverlayData)
	assert.Equal(t, p, d.Path)
	assert.Equal(t, "flag", d.Origin)
	assert.Equal(t, "loaded", d.State)
	assert.Equal(t, 1, d.Providers)
	assert.Equal(t, 2, d.Models)
}

func TestOverlay_Invalid(t *testing.T) {
	t.Setenv("AIM_OVERLAY", "")
	p := writeFile(t, `[]`)
	sec := overlaySection(t, p)
	assert.Equal(t, cli.StatusError, sec.Status)
	d := sec.Data.(OverlayData)
	assert.Equal(t, "invalid", d.State)
	assert.Equal(t, "AIM_OVERLAY_INVALID", d.ErrorCode)
	assert.Equal(t, "aim overlay show --overlay "+p, d.Fix)
}

func TestOverlay_AbsentDefault(t *testing.T) {
	t.Setenv("AIM_OVERLAY", "")
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	sec := overlaySection(t, "")
	d := sec.Data.(OverlayData)
	assert.Equal(t, "absent", d.State)
	assert.Equal(t, "default", d.Origin)
	assert.Equal(t, filepath.Join(cfg, "hop", "aim", "overlay.json"), d.Path)
}

func TestOverlay_OffAndRemote(t *testing.T) {
	t.Setenv("AIM_OVERLAY", "")
	assert.Equal(t, "off", overlaySection(t, "off").Data.(OverlayData).State)
	d := overlaySection(t, "https://example.invalid/o.json").Data.(OverlayData)
	assert.Equal(t, "remote", d.State, "status never fetches")
}

func TestOverlay_EnvVar(t *testing.T) {
	p := writeFile(t, `{}`)
	t.Setenv("AIM_OVERLAY", p)
	d := overlaySection(t, "").Data.(OverlayData)
	assert.Equal(t, "env", d.Origin)
	assert.Equal(t, "loaded", d.State)
}
