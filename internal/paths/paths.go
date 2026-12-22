// Package paths says where files live. Every function returns "" if the home
// folder is unknown.
package paths

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

// Config is the folder of rules.json and config.json.
func Config() string { return folder("XDG_CONFIG_HOME", ".config") }

// State is the folder of everything else, on macOS and Windows the same one.
func State() string { return folder("XDG_STATE_HOME", ".local/state") }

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

// WriteFile replaces a file of the user's own as a whole: a reader sees the
// old or the new content. The folder is created if needed.
func WriteFile(name string, data []byte) error {
	dir := filepath.Dir(name)
	if name == "" {
		return errNoHome
	}
	if err := MakePrivate(dir); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".tmp-*") // mode 0600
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
