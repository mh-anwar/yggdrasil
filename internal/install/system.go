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
	"strings"

	"github.com/mh-anwar/yggdrasil/internal/paths"
)

// System is the computer as install sees it.
type System struct {
	OS       string // linux, darwin or windows
	Home     string
	Config   string // folder of rules.json
	State    string // folder of install.json
	Program  string // absolute path of ygg
	Temp     []string
	Getenv   func(string) string
	LookPath func(string) (string, error)
	// Command runs a program and returns its standard output. The error
	// carries what the program said.
	Command  func(ctx context.Context, name string, args ...string) ([]byte, error)
	Registry Registry // windows only
	Say      func(string)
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

func command(ctx context.Context, name string, args ...string) ([]byte, error) {
	out, err := exec.CommandContext(ctx, name, args...).Output()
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
	program := real(s.Program)
	for _, t := range s.Temp {
		rel, err := filepath.Rel(real(t), program)
		if t != "" && err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func real(path string) string {
	if r, err := filepath.EvalSymlinks(path); err == nil {
		return r
	}
	return path
}
