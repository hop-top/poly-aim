package conformance

import (
	"os"
	"testing"
)

// TestMain keeps every test off the host's overlay: an empty config home
// and no AIM_OVERLAY, so only overlays a test writes can load.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "aim-conf-test-")
	if err != nil {
		panic(err)
	}
	_ = os.Setenv("XDG_CONFIG_HOME", dir)
	_ = os.Unsetenv("AIM_OVERLAY")
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
