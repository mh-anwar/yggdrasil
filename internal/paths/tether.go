package paths

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

func TetherSupported() bool {
	return runtime.GOOS == "linux" && filepath.IsAbs(os.Getenv("XDG_RUNTIME_DIR"))
}
func tetherPath() string { return filepath.Join(State(), "tether-enabled") }
func TetherEnabled() bool {
	if !TetherSupported() || State() == "" {
		return false
	}
	b, err := os.ReadFile(tetherPath())
	return err == nil && string(b) == "yes"
}
func SetTether(on bool) error {
	if State() == "" || !TetherSupported() {
		return errors.New("Tether needs a Linux desktop session.")
	}
	if on {
		return WriteFile(tetherPath(), []byte("yes"))
	}
	if err := os.Remove(tetherPath()); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
func TetherSocket() string {
	return filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "tether", "yggdrasil.sock")
}
func TetherStatus() string {
	if !TetherEnabled() {
		return "Phone codes are off"
	}
	if _, err := os.Stat(TetherSocket()); err == nil {
		return "Tether is connected"
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(TetherSocket()), "tether.sock")); err == nil {
		return "Update Tether for phone codes."
	}
	return "Start Tether to use phone codes."
}
