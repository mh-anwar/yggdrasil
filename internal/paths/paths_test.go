package paths

import (
	"path/filepath"
	"runtime"
	"testing"
)

func TestPaths(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("YGG_HOME", dir)
	if Config() != dir || State() != dir || Rules() != filepath.Join(dir, "rules.json") {
		t.Error("YGG_HOME holds everything")
	}
	if runtime.GOOS != "linux" {
		return
	}
	t.Setenv("YGG_HOME", "")
	t.Setenv("HOME", "/h")
	t.Setenv("XDG_CONFIG_HOME", "/c")
	t.Setenv("XDG_STATE_HOME", "relative")
	if Config() != "/c/yggdrasil" || State() != "/h/.local/state/yggdrasil" {
		t.Error(Config(), State())
	}
	t.Setenv("HOME", "")
	if State() != "" {
		t.Error(State())
	}
}
