// Package history keeps one line for each use, on this computer only and
// without secrets. Only the daemon writes it.
package history

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/paths"
	"github.com/mh-anwar/yggdrasil/internal/proto"
)

// MaxBytes is when a new file is begun. The one before is kept.
const MaxBytes = 5_000_000

// Entry is one line. Append sets V and Time.
type Entry struct {
	V       int    `json:"v"`
	Time    string `json:"time"`
	Agent   string `json:"agent,omitempty"`
	Use     string `json:"use"`
	Site    string `json:"site,omitempty"`
	Browser string `json:"browser,omitempty"`
	// Controlled: a browser under remote control. A yes there is not one for the
	// user's own browser, nor the other way round.
	Controlled bool        `json:"controlled,omitempty"`
	Vault      string      `json:"vault,omitempty"`
	Entry      string      `json:"entry,omitempty"`
	Account    string      `json:"account,omitempty"`
	Decision   string      `json:"decision,omitempty"` // rule, asked, or model: the automatic check said yes
	Answer     string      `json:"answer,omitempty"`   // of the user, if asked: yes or no. Neither means that none came
	Waited     int         `json:"waited,omitempty"`   // seconds, if none came
	Check      string      `json:"check,omitempty"`    // what the automatic check said, if it is on
	Outcome    string      `json:"outcome"`
	Reason     string      `json:"reason,omitempty"`
	CodeUsed   bool        `json:"code_used,omitempty"`
	Program    string      `json:"program,omitempty"`
	Inline     bool        `json:"inline,omitempty"`
	Names      []string    `json:"names,omitempty"`
	Via        string      `json:"via,omitempty"`     // browser, file or terminal
	Removed    bool        `json:"removed,omitempty"` // the rule was deleted
	Rule       *proto.Rule `json:"rule,omitempty"`
}

// one makes looking at the size, moving the file and writing one step.
// Otherwise two writers could both move it, and the second would replace the
// old history with an almost empty one.
var one sync.Mutex

func files() (old, current string) {
	dir := paths.State()
	return filepath.Join(dir, "history.old.jsonl"), filepath.Join(dir, "history.jsonl")
}

func open() (*os.File, error) {
	if err := paths.MakePrivate(paths.State()); err != nil {
		return nil, err
	}
	old, current := files()
	if i, err := os.Stat(current); err == nil && i.Size() >= MaxBytes {
		if err := os.Rename(current, old); err != nil {
			return nil, err
		}
	}
	return os.OpenFile(current, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
}

// Check makes sure that a line can be written. It is called before a secret
// is fetched: no use without a record.
func Check() error {
	one.Lock()
	defer one.Unlock()
	f, err := open()
	if err != nil {
		return err
	}
	return f.Close()
}

// Append writes one line.
func Append(e Entry) error {
	e.V = 1
	e.Time = time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(e); err != nil {
		return err
	}
	one.Lock()
	defer one.Unlock()
	f, err := open()
	if err != nil {
		return err
	}
	_, err = f.Write(b.Bytes())
	if e := f.Close(); err == nil {
		err = e
	}
	return err
}

// Read calls yield for each line without its line end, oldest first, until it
// returns false.
func Read(yield func(line []byte) bool) error {
	if paths.State() == "" {
		return fs.ErrNotExist
	}
	old, current := files()
	for _, name := range []string{old, current} {
		more, err := readFile(name, yield)
		if err != nil || !more {
			return err
		}
	}
	return nil
}

func readFile(name string, yield func([]byte) bool) (more bool, err error) {
	f, err := os.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	r := bufio.NewReader(f)
	for {
		line, err := r.ReadBytes('\n')
		if line = bytes.TrimSuffix(line, []byte("\n")); len(line) > 0 && !yield(line) {
			return false, nil
		}
		if err == io.EOF {
			return true, nil
		}
		if err != nil {
			return false, err
		}
	}
}

// Clear deletes the history.
func Clear() error {
	if paths.State() == "" {
		return fs.ErrNotExist
	}
	var errs []error
	old, current := files()
	for _, name := range []string{old, current} {
		if err := os.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
