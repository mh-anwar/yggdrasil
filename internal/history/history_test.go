package history

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func lines(t *testing.T) (out []string) {
	t.Helper()
	if err := Read(func(b []byte) bool { out = append(out, string(b)); return true }); err != nil {
		t.Fatal(err)
	}
	return out
}

// Every line of the fixture has exactly the fields and the order of Entry.
func TestForm(t *testing.T) {
	b, err := os.ReadFile("../../testdata/protocol/history.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var e Entry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatal(err)
		}
		if got, _ := json.Marshal(e); !sameFields(got, []byte(line)) {
			t.Errorf("got  %s\nwant %s", got, line)
		}
	}
}

func sameFields(a, b []byte) bool {
	var x, y map[string]any
	json.Unmarshal(a, &x)
	json.Unmarshal(b, &y)
	p, _ := json.Marshal(x)
	q, _ := json.Marshal(y)
	return bytes.Equal(p, q)
}

func TestAppendReadClear(t *testing.T) {
	home := t.TempDir()
	t.Setenv("YGG_HOME", home)
	if got := lines(t); got != nil {
		t.Error(got)
	}
	for i := range 3 {
		if err := Append(Entry{Use: "sign_in", Site: fmt.Sprint(i), Outcome: "signed_in"}); err != nil {
			t.Fatal(err)
		}
	}
	got := lines(t)
	if len(got) != 3 || !strings.Contains(got[0], `"site":"0"`) || !strings.HasPrefix(got[0], `{"v":1,"time":"2`) {
		t.Error(got)
	}
	n := 0
	Read(func([]byte) bool { n++; return false })
	if n != 1 {
		t.Error("did not stop")
	}
	if i, _ := os.Stat(filepath.Join(home, "history.jsonl")); runtime.GOOS != "windows" && i.Mode().Perm() != 0o600 {
		t.Error(i.Mode())
	}
	if err := Clear(); err != nil || lines(t) != nil {
		t.Error("not cleared", err)
	}
}

func TestRotation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("YGG_HOME", home)
	current, old := filepath.Join(home, "history.jsonl"), filepath.Join(home, "history.old.jsonl")
	os.WriteFile(old, []byte("oldest\n"), 0o600)
	os.WriteFile(current, []byte("first\n"+strings.Repeat("x", MaxBytes)+"\n"), 0o600)
	if err := Append(Entry{Use: "sign_in", Outcome: "x"}); err != nil {
		t.Fatal(err)
	}
	if got := lines(t); len(got) != 3 || got[0] != "first" || !strings.HasPrefix(got[2], `{"v":1`) {
		t.Error(len(got))
	}
	if i, _ := os.Stat(current); i.Size() > 1000 {
		t.Error("not rotated")
	}
}

func TestCheckFails(t *testing.T) {
	home := t.TempDir()
	t.Setenv("YGG_HOME", home)
	os.Mkdir(filepath.Join(home, "history.jsonl"), 0o700)
	if Check() == nil {
		t.Error("a folder is no history file")
	}
}

func TestRotationWithManyWriters(t *testing.T) {
	for range 20 {
		home := t.TempDir()
		t.Setenv("YGG_HOME", home)
		os.WriteFile(filepath.Join(home, "history.jsonl"), []byte("first\n"+strings.Repeat("x", MaxBytes)+"\n"), 0o600)
		var wg sync.WaitGroup
		for range 16 {
			wg.Go(func() {
				if err := Append(Entry{Use: "sign_in", Outcome: "x"}); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if got := lines(t); len(got) != 18 || got[0] != "first" {
			t.Fatalf("%d lines are left", len(got))
		}
	}
}
