package install

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// record is install.json: everything install created. Each thing is written
// here before it is made, so that a broken install can still be removed.
type record struct {
	Version  int             `json:"version"`
	Browsers []string        `json:"browsers,omitempty"`
	Folders  []string        `json:"folders,omitempty"` // parents first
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
	// Config is the agent's settings file, if it did not exist before.
	Config string `json:"new_config,omitempty"`
}

func (r *record) empty() bool {
	return len(r.Folders)+len(r.Files)+len(r.Keys)+len(r.Values)+len(r.Agents) == 0
}

func (r *record) agent(name string) *recordedAgent {
	for i := range r.Agents {
		if r.Agents[i].Name == name {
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
	b, err := os.ReadFile(filepath.Join(s.State, recordFile))
	if errors.Is(err, fs.ErrNotExist) {
		return &record{Version: 1}, nil
	}
	if err != nil {
		return nil, err
	}
	var r record
	if json.Unmarshal(b, &r) != nil || r.Version != 1 {
		return nil, errors.New("the list of installed files is damaged: " + filepath.Join(s.State, recordFile))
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
		_, err := os.Stat(d)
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
	slices.Reverse(missing)
	if len(missing) == 0 {
		return nil
	}
	for _, d := range missing {
		if !slices.Contains(r.Folders, d) {
			r.Folders = append(r.Folders, d)
		}
	}
	if dir != s.State {
		if err := s.save(r); err != nil {
			return err
		}
	}
	return os.MkdirAll(dir, 0o700)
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

func isDir(path string) bool {
	i, err := os.Stat(path)
	return err == nil && i.IsDir()
}
