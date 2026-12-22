package paths

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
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

func TestWriteThroughLinks(t *testing.T) {
	dir, elsewhere := t.TempDir(), t.TempDir()
	link, real := filepath.Join(dir, "rules.json"), filepath.Join(elsewhere, "mine.json")
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	for _, s := range []string{"one", "two"} { // at first the link leads to nothing
		if err := WriteFile(link, []byte(s)); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(real); string(b) != s {
			t.Errorf("%q", b)
		}
	}
	if to, err := os.Readlink(link); err != nil || to != real {
		t.Error("the link was replaced")
	}
}

func TestEnvironment(t *testing.T) {
	t.Setenv("AWS_SECRET_ACCESS_KEY", "x")
	t.Setenv("OP_CONNECT_TOKEN", "x")
	t.Setenv("LC_ALL", "C")
	got := strings.Join(Environment(), "\n")
	if strings.Contains(got, "AWS") || strings.Contains(got, "CONNECT") || !strings.Contains(got, "LC_ALL=C") || !strings.Contains(got, "PATH=") {
		t.Error(got)
	}
}
