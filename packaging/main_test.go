package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mh-anwar/yggdrasil/internal/cli"
)

func TestExtensionFiles(t *testing.T) {
	dir := t.TempDir()
	for _, name := range extensionFiles {
		os.WriteFile(filepath.Join(dir, name), []byte(`{"version":"`+cli.Version+`"}`), 0o600)
	}
	if files, err := extension(dir); err != nil || len(files) != len(extensionFiles) {
		t.Fatal(len(files), err)
	}
	extra := filepath.Join(dir, "notes.txt")
	os.WriteFile(extra, nil, 0o600)
	if _, err := extension(dir); err == nil || !strings.Contains(err.Error(), "notes.txt") {
		t.Error("an extra file is packed:", err)
	}
	os.Remove(extra)
	os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(`{"version":"0.0.1"}`), 0o600)
	if _, err := extension(dir); err == nil {
		t.Error("another version is packed")
	}
	os.Remove(filepath.Join(dir, "page.js"))
	if _, err := extension(dir); err == nil {
		t.Error("a missing file is not noticed")
	}
}
