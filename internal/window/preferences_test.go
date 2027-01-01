package window

import (
	"github.com/mh-anwar/yggdrasil/internal/vault/kdbx"
	"path/filepath"
	"testing"
)

func TestRestartOnlyRemembersChoice(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("YGG_HOME", dir)
	if !remembered().welcome("") {
		t.Fatal("missing first-run welcome")
	}
	pref := preference{filepath.Join(dir, "test.kdbx"), kdbx.UntilLock}
	var first, second Window
	if err := first.File.Open(pref.Path, "sample", true, pref.Mode); err != nil {
		t.Fatal(err)
	}
	if !pref.save() {
		t.Fatal("save preference")
	}
	first.File.Lock()
	p := remembered()
	if p.welcome("") || p != pref || second.File.Agents() != nil || second.File.Open(p.Path, "wrong", false, p.Mode) == nil || second.File.WindowOpen() {
		t.Fatal("restart must require authentication")
	}
}
