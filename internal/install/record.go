package install

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// record is install.json: everything install created. Files and settings are
// written here before they are made, so that a broken install can be removed;
// folders after, so that only our own are listed.
type record struct {
	Version  int             `json:"version"`
	Program  string          `json:"program,omitempty"` // the path of ygg at the last install
	Browsers []string        `json:"browsers,omitempty"`
	Folders  []string        `json:"folders,omitempty"` // that were not there before, parents first
	Files    []recordedFile  `json:"files,omitempty"`
	Keys     []string        `json:"registry_keys,omitempty"` // parents first
	Values   []recordedValue `json:"registry_values,omitempty"`
	Agents   []recordedAgent `json:"agents,omitempty"`
}

type recordedFile struct {
	Path string `json:"path"`
	// SHA256 of what we wrote, and before an update also of what it replaces.
	SHA256 []string `json:"sha256"`
}

type recordedValue struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type recordedAgent struct {
	Name    string `json:"name"`
	Program string `json:"program"` // the path of ygg it was registered with
	// Home is the folder of its settings, if CLAUDE_CONFIG_DIR or CODEX_HOME
	// named one.
	Home string `json:"home,omitempty"`
	// Config is the agent's settings file, if it did not exist before.
	Config string `json:"new_config,omitempty"`
}

func (r *record) empty() bool {
	return len(r.Folders)+len(r.Files)+len(r.Keys)+len(r.Values)+len(r.Agents) == 0
}

func (r *record) agent(name, home string) *recordedAgent {
	for i := range r.Agents {
		if r.Agents[i].Name == name && r.Agents[i].Home == home {
			return &r.Agents[i]
		}
	}
	return nil
}

func (r *record) file(path string) *recordedFile {
	for i := range r.Files {
		if r.Files[i].Path == path {
			return &r.Files[i]
		}
	}
	return nil
}

const recordFile = "install.json"

func (s *System) load() (*record, error) {
	path := filepath.Join(s.State, recordFile)
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return &record{Version: 1}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read the installation record. Check its permissions and try again: %w", err)
	}
	var r record
	if json.Unmarshal(b, &r) != nil || r.Version < 1 {
		return nil, fmt.Errorf("the installation record is damaged: %s. Restore a backup or rename the damaged file, then run ygg install --dry-run to preview setup and ygg install to rebuild the record", path)
	}
	if r.Version != 1 {
		return nil, fmt.Errorf("this version of ygg cannot read installation record version %d at %s. Use the version of ygg that installed it", r.Version, path)
	}
	return &r, nil
}

// save creates the state folder if needed, which then is in the record too.
func (s *System) save(r *record) error {
	if err := s.mkdir(r, s.State); err != nil {
		return err
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	path := filepath.Join(s.State, recordFile)
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, b) {
		return nil
	}
	return replace(path, b, 0o600)
}

// mkdir creates a folder and notes each one it had to create.
func (s *System) mkdir(r *record, dir string) error {
	var missing []string
	for d := dir; ; d = filepath.Dir(d) {
		i, err := os.Stat(d)
		if err == nil && !i.IsDir() {
			return errors.New(d + " is not a folder")
		}
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		missing = append(missing, d)
		if d == filepath.Dir(d) {
			break
		}
	}
	for _, d := range slices.Backward(missing) {
		if err := os.Mkdir(d, 0o700); errors.Is(err, fs.ErrExist) && isDir(d) {
			continue // someone else was quicker, so it is not ours
		} else if err != nil {
			return err
		}
		if !slices.Contains(r.Folders, d) {
			r.Folders = append(r.Folders, d)
		}
	}
	if len(missing) == 0 || dir == s.State {
		return nil
	}
	return s.save(r)
}

// replace writes a file in one step.
func replace(path string, b []byte, mode fs.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".ygg-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // gone after the rename
	_, err = f.Write(b)
	if e := f.Chmod(mode); err == nil && e != nil && !errors.Is(e, errors.ErrUnsupported) {
		err = e
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func hash(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// removeFolder removes an empty folder. A link to one is not ours: Remove
// would delete it whatever is behind it.
func removeFolder(path string) {
	if i, err := os.Lstat(path); err == nil && i.IsDir() {
		os.Remove(path)
	}
}

func isDir(path string) bool {
	i, err := os.Stat(path)
	return err == nil && i.IsDir()
}
