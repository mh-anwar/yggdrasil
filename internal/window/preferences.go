package window

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/mh-anwar/yggdrasil/internal/paths"
	"github.com/mh-anwar/yggdrasil/internal/vault/kdbx"
)

// A preference can preselect a choice, never authorize an unlock.
type preference struct {
	Path string      `json:"path"`
	Mode kdbx.Access `json:"access"`
}

func remembered() preference {
	var p preference
	if dir := paths.State(); dir != "" {
		b, err := os.ReadFile(filepath.Join(dir, "window.json"))
		if err == nil && json.Unmarshal(b, &p) == nil && filepath.IsAbs(p.Path) {
			return p
		}
	}
	return preference{Mode: kdbx.Off}
}
func (p preference) save() bool {
	dir := paths.State()
	b, err := json.Marshal(p)
	return dir != "" && err == nil && paths.WriteFile(filepath.Join(dir, "window.json"), b) == nil
}

// A file already chosen in this window takes precedence over the saved path.
func (p preference) welcome(path string) bool { return path == "" && p.Path == "" }
