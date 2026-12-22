package paths

import (
	"os"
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

func TestWriteFile(t *testing.T) {
	name := filepath.Join(t.TempDir(), "a", "b.json")
	for _, s := range []string{"one", "two"} {
		if err := WriteFile(name, []byte(s)); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(name); string(b) != s {
			t.Errorf("%q", b)
		}
	}
	if es, _ := os.ReadDir(filepath.Dir(name)); len(es) != 1 {
		t.Error("temporary files left")
	}
	if runtime.GOOS == "windows" {
		return
	}
	f, _ := os.Stat(name)
	d, _ := os.Stat(filepath.Dir(name))
	if f.Mode().Perm() != 0o600 || d.Mode().Perm() != 0o700 {
		t.Error(f.Mode(), d.Mode())
	}
}
