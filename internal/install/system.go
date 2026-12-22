// Package install connects ygg with the browsers and agents of one user, and
// takes exactly that away again: docs/ARCHITECTURE.md section 8.
//
// Everything outside the process is reached through System, so the tests can
// run the steps of all three systems in a throwaway folder.
package install

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/mh-anwar/yggdrasil/internal/paths"
)

// System is the computer as install sees it.
type System struct {
	OS       string // linux, darwin or windows
	Home     string
	Config   string // folder of rules.json
	State    string // folder of install.json
	Program  string // absolute path of ygg, as it was called
	Temp     []string
	Getenv   func(string) string
	LookPath func(string) (string, error)
	// Command runs a program and returns its standard output. The error
	// carries what the program said. env changes variables; one that ends in =
	// is taken away.
	Command  func(ctx context.Context, env []string, name string, args ...string) ([]byte, error)
	Registry Registry // windows only
	// Stop ends the daemon and returns once it is gone. Uninstall calls it
	// when nothing can start another one.
	Stop func(context.Context) error
	Say  func(string)
}

// Registry is the part of HKEY_CURRENT_USER that install needs. Keys are
// written with backslashes.
type Registry interface {
	Exists(key string) (bool, error)
	Create(key string) error // the parent exists
	Get(key string) (value string, ok bool, err error)
	Set(key, value string) error // the default value of an existing key
	Delete(key string) error     // only a key without subkeys
	Empty(key string) (bool, error)
}

// Current describes this computer.
func Current(say func(string)) (*System, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, errors.New("your home folder is unknown: the HOME variable is not set")
	}
	program, err := os.Executable()
	if err != nil {
		return nil, err
	}
	program = asCalled(program, os.Args[0])
	s := &System{
		OS: runtime.GOOS, Home: home, Config: paths.Config(), State: paths.State(), Program: program,
		Temp: []string{os.TempDir()}, Getenv: os.Getenv, LookPath: exec.LookPath, Command: command,
		Registry: hkcu(), Say: say,
	}
	if s.OS != "windows" {
		s.Temp = append(s.Temp, "/tmp", "/var/tmp", "/private/tmp", "/private/var/folders", "/dev/shm")
	}
	return s, nil
}

// asCalled returns the path the user typed or has in PATH, if that leads to
// this program. Linux itself only tells where links end, and a link such as
// ~/bin/ygg outlives an update of what it points to.
func asCalled(program, arg string) string {
	found, err := exec.LookPath(arg)
	if err != nil {
		return program
	}
	if found, err = filepath.Abs(found); err != nil {
		return program
	}
	a, err := os.Stat(found)
	if err != nil {
		return program
	}
	if b, err := os.Stat(program); err != nil || !os.SameFile(a, b) {
		return program
	}
	return found
}

func command(ctx context.Context, env []string, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.ContainsFunc(env, func(e string) bool { return strings.HasPrefix(e, name+"=") })
	})
	for _, e := range env {
		if !strings.HasSuffix(e, "=") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	out, err := cmd.Output()
	var e *exec.ExitError
	if errors.As(err, &e) {
		if text := strings.TrimSpace(string(e.Stderr)); text != "" {
			return out, errors.New(text)
		}
	}
	return out, err
}

// inTemp reports whether the program lies in a folder that gets emptied.
func (s *System) inTemp() bool {
	for _, t := range s.Temp {
		// Neither the program nor a link to it may lie there.
		if t != "" && (within(t, s.Program) || within(real(t), real(s.Program))) {
			return true
		}
	}
	return false
}

func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func real(path string) string {
	if r, err := filepath.EvalSymlinks(path); err == nil {
		return r
	}
	return path
}
