//go:build unix

package run

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDescribe(t *testing.T) {
	bin, work := t.TempDir(), t.TempDir()
	for _, n := range []string{"sh", "bash", "python3.12", "node", "env", "gh", "xargs", "awk"} {
		os.WriteFile(filepath.Join(bin, n), []byte("#!/bin/true"), 0o700)
	}
	os.WriteFile(filepath.Join(work, "gh"), []byte("#!/bin/true"), 0o700)
	os.WriteFile(filepath.Join(work, "script"), nil, 0o600)
	os.Symlink(filepath.Join(bin, "sh"), filepath.Join(bin, "harmless"))
	t.Setenv("PATH", bin)
	for _, c := range []struct {
		argv string
		path string
		code bool
	}{
		{"gh repo list -c x", bin + "/gh", false},
		{"./gh repo list", work + "/gh", false}, // not the one in PATH, and it shows
		{"missing -c", "missing", false},
		{"sh -c X", bin + "/sh", true},
		{"bash -lc X", bin + "/bash", true},
		{"sh", bin + "/sh", true},
		{"sh script -c", bin + "/sh", false},
		{"python3.12 -c X", bin + "/python3.12", true},
		{"python3.12 -", bin + "/python3.12", true},
		{"python3.12 -m pytest -x", bin + "/python3.12", false},
		{"node --eval=X", bin + "/node", true},
		{"node --version", bin + "/node", false},
		{"awk {print}", bin + "/awk", true},
		{"env A=1 sh -c X", bin + "/env", true},
		{"xargs -n 1 bash -ec X", bin + "/xargs", true},
		{"env gh", bin + "/env", false},
		{"harmless -c X", bin + "/harmless", true},
	} {
		want := c.path
		if c.code {
			want += inline
		}
		if got := Describe(strings.Fields(c.argv), work); got != want {
			t.Errorf("%s:\ngot  %s\nwant %s", c.argv, got, want)
		}
	}
	got := Describe([]string{"/start/" + strings.Repeat("é", 400) + "/end/sh", "-c", "X"}, "")
	if utf8.RuneCountInString(got) > 256 || !strings.HasPrefix(got, "/start/") || !strings.HasSuffix(got, "/end/sh"+inline) || !strings.Contains(got, "...") {
		t.Error(got)
	}
}
