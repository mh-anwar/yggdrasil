//go:build unix

package program

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func file(t *testing.T, path string, mode fs.FileMode) string {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte("#!/bin/true\n"), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestResolve(t *testing.T) {
	bin, work := t.TempDir(), t.TempDir()
	gh, other := file(t, bin+"/gh", 0o755), file(t, work+"/gh", 0o755)
	file(t, work+"/data", 0o644)
	os.Symlink(gh, bin+"/link")
	t.Setenv("PATH", bin)
	for _, c := range []struct {
		name, dir, want string
		err             error
	}{
		{"gh", work, gh, nil}, // never the one in the folder
		{"./gh", work, other, nil},
		{"sub/../gh", work, other, nil},
		{other, "/", other, nil},
		{"link", work, bin + "/link", nil},
		{"missing", work, "", fs.ErrNotExist}, {"./missing", work, "", fs.ErrNotExist}, {"", work, "", fs.ErrNotExist},
		{"./data", work, "", ErrUnusable}, {".", work, "", fs.ErrNotExist}, {"..", work, "", fs.ErrNotExist}, {"./", work, "", ErrUnusable},
	} {
		got, err := Resolve(c.name, c.dir)
		if got != c.want || err != c.err {
			t.Errorf("%s in %s: %q %v", c.name, c.dir, got, err)
		}
	}
	// The simplest form, so that it can be compared with a rule.
	if got, _ := Resolve(bin+"//x/../gh", ""); got != gh {
		t.Error(got)
	}
	t.Setenv("PATH", ".:"+bin)
	t.Chdir(work)
	if got, err := Resolve("gh", ""); err == nil {
		t.Error("found through . in PATH:", got)
	}
	long := work
	for len(long) < 1100 {
		long += "/" + strings.Repeat("d", 200)
	}
	if got, err := Resolve(file(t, long+"/gh", 0o755), ""); err != ErrUnusable {
		t.Error(len(got), err)
	}
	if got, err := Resolve(file(t, work+"/\xff", 0o755), ""); err != ErrUnusable {
		t.Errorf("%q %v", got, err)
	}
}

func TestInline(t *testing.T) {
	dir := t.TempDir()
	for name, want := range map[string]bool{
		"sh": true, "bash": true, "python3": true, "python3.12": true, "python": true, "node": true, "perl5.38.2": true, "ruby3.2": true,
		"awk": true, "env": true, "xargs": true, "find": true, "make": true, "npm": true, "jq": true, "vim.basic": true, "ld-linux-x86-64.so.2": true,
		"cmd.exe": true, "PowerShell.EXE": true, "lua5.4": true, "sqlite3": true, "clang-15": false,
		"gh": false, "curl": false, "git": false, "terraform": false, "deploy.sh": false, "shellcheck": false, "bashful": false, "aws": false,
	} {
		if got := Inline(file(t, filepath.Join(dir, name), 0o755)); got != want {
			t.Errorf("%s: %v", name, got)
		}
	}
	os.Symlink(dir+"/bash", dir+"/harmless")
	os.Symlink(dir+"/harmless", dir+"/more-harmless")
	os.Symlink(dir+"/gh", dir+"/fine")
	if !Inline(dir+"/more-harmless") || Inline(dir+"/fine") {
		t.Error("links")
	}
}

func TestReplaceable(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can replace everything")
	}
	if !Replaceable(file(t, t.TempDir()+"/gh", 0o555)) {
		t.Error("our own file")
	}
	if Replaceable("/usr/bin/env") {
		t.Error("a program of the system")
	}
	link := t.TempDir() + "/env"
	os.Symlink("/usr/bin/env", link)
	if !Replaceable(link) {
		t.Error("our own link to one")
	}
}

func TestReadable(t *testing.T) {
	for path, want := range map[string]bool{
		"/usr/bin/gh": true, "/home/mo/My Tools/über-gh 2": true, "/opt/工具": true,
		"/a/b  c": false, "/a/\tb": false, "/a/b\nc": false, "/a/\u202egh": false, "/a/\u2066x": false, "/a/g\u200bh": false,
		"/a/g\u00a0h": false, "/a/\u3164": false, "/a/\u2800": false, "/a/\x1b[2J": false, "/a/\xff": false, "/a/\ufeffx": false,
	} {
		if Readable(path) != want {
			t.Errorf("%q", path)
		}
	}
	bad := file(t, t.TempDir()+"/g\u202eh", 0o755)
	if got, err := Resolve(bad, ""); err != ErrUnusable {
		t.Errorf("%q %v", got, err)
	}
}
