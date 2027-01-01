// Package paths says where files live. Every function returns "" if the home
// folder is unknown.
package paths

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// Config is the folder of rules.json and config.json.
func Config() string { return folder("XDG_CONFIG_HOME", ".config") }

// State is the folder of everything else, on macOS and Windows the same one.
func State() string { return folder("XDG_STATE_HOME", ".local/state") }

// AgentSurf is the digest of the one approved installation key.
func AgentSurf() string {
	if dir := State(); dir != "" {
		return filepath.Join(dir, "agentsurf.sha256")
	}
	return ""
}

// Rules is the rules file.
func Rules() string {
	dir := Config()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "rules.json")
}

func folder(xdg, fallback string) string {
	if dir := os.Getenv("YGG_HOME"); dir != "" {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return ""
		}
		return abs
	}
	switch runtime.GOOS {
	case "windows":
		if dir := os.Getenv("LOCALAPPDATA"); dir != "" {
			return filepath.Join(dir, "Yggdrasil")
		}
		return ""
	case "darwin":
		return home("Library/Application Support/Yggdrasil")
	}
	// The XDG specification says to ignore relative paths.
	if dir := os.Getenv(xdg); filepath.IsAbs(dir) {
		return filepath.Join(dir, "yggdrasil")
	}
	return home(fallback + "/yggdrasil")
}

func home(rel string) string {
	dir, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, filepath.FromSlash(rel))
}

var errNoHome = errors.New("paths: the home folder is unknown")

// MakePrivate creates dir with access for the user only, and takes other
// people's access away if it exists.
func MakePrivate(dir string) error {
	if dir == "" {
		return errNoHome
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	i, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if i.IsDir() && i.Mode().Perm() != 0o700 {
		return os.Chmod(dir, 0o700)
	}
	return nil
}

// target follows links by hand, since the last one may lead to nothing yet.
func target(name string) string {
	for range 10 {
		to, err := os.Readlink(name)
		if err != nil {
			return name
		}
		if !filepath.IsAbs(to) {
			to = filepath.Join(filepath.Dir(name), to)
		}
		name = to
	}
	return name
}

// WriteFile replaces a file of the user's own as a whole: a reader sees the
// old or the new content. The folder is created if needed. If name is a link, as
// people have who keep their settings elsewhere, its target is replaced.
func WriteFile(name string, data []byte) error {
	dir := filepath.Dir(name)
	if name == "" {
		return errNoHome
	}
	if err := MakePrivate(dir); err != nil {
		return err
	}
	name = target(name)
	f, err := os.CreateTemp(filepath.Dir(name), ".tmp-*") // mode 0600
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(f.Name(), name)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// environment is what our own background programs need. The caller may be an
// agent or a shell with secrets in its variables, which are none of their
// business.
var environment = []string{
	"HOME", "PATH", "USER", "LOGNAME", "LANG", "LANGUAGE", "TMPDIR", "TMP", "TEMP",
	"XDG_RUNTIME_DIR", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "YGG_HOME",
	"OP_CONFIG_DIR", "BITWARDENCLI_APPDATA_DIR",
	// Windows programs do not start without these.
	"SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT", "USERNAME", "USERPROFILE", "HOMEDRIVE", "HOMEPATH",
	"APPDATA", "LOCALAPPDATA", "PROGRAMDATA",
}

// desktop is what a program needs to show something on the user's screen.
var desktop = []string{"DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "DBUS_SESSION_BUS_ADDRESS"}

// Desktop returns those of them that are set. The daemon gets them to tell the
// user of a question; the programs of password managers do not.
func Desktop() []string {
	var env []string
	for _, name := range desktop {
		if v := os.Getenv(name); v != "" {
			env = append(env, name+"="+v)
		}
	}
	return env
}

// Environment returns the few variables that a background program gets.
func Environment() []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		name = strings.ToUpper(name)
		if slices.Contains(environment, name) || strings.HasPrefix(name, "LC_") {
			env = append(env, kv)
		}
	}
	return env
}
