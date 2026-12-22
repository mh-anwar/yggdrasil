// Package fakeprogram makes stand-ins for op and bw, for tests.
package fakeprogram

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Program is a shell script that records how it was called.
type Program struct {
	Path string
	dir  string
}

// Call is one call.
type Call struct {
	Args  string // joined by spaces
	Env   map[string]string
	Stdin string
}

// New writes the script. body answers; it sees the arguments as "$*".
func New(t testing.TB, name, body string) *Program {
	t.Helper()
	dir := t.TempDir()
	p := &Program{Path: filepath.Join(dir, name), dir: dir}
	script := `#!/bin/sh
d='` + dir + `'
n=$(($(cat "$d/count" 2>/dev/null || echo 0) + 1)); echo $n > "$d/count"
printf %s "$*" > "$d/$n.args"; env > "$d/$n.env"; cat > "$d/$n.stdin"
` + body
	if err := os.WriteFile(p.Path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

// Calls returns all calls so far.
func (p *Program) Calls() []Call {
	var out []Call
	files, _ := filepath.Glob(filepath.Join(p.dir, "*.args"))
	for i := range files {
		base := filepath.Join(p.dir, strconv.Itoa(i+1))
		read := func(ext string) string { b, _ := os.ReadFile(base + ext); return string(b) }
		c := Call{Args: read(".args"), Stdin: read(".stdin"), Env: map[string]string{}}
		for _, l := range strings.Split(read(".env"), "\n") {
			if k, v, ok := strings.Cut(l, "="); ok {
				c.Env[k] = v
			}
		}
		out = append(out, c)
	}
	return out
}
