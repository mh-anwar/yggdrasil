// Command packaging builds the files of a release: ygg for every system, both
// extension packages and their checksums. It signs and uploads nothing.
//
//	go run ./packaging [-out packaging/dist]
//
// The extension has to be built first; `make packages` does both. Two builds
// of the same source with the same Go give the same bytes.
package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/cli"
)

//go:embed install.sh
var installer string

// stamp is the time of every file in every package.
var stamp = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

type file struct {
	name string
	body []byte
	exec bool
}

func main() {
	log.SetFlags(0)
	out := flag.String("out", "packaging/dist", "folder for the packages")
	flag.Parse()
	if err := build(*out); err != nil {
		log.Fatal("packaging: ", err)
	}
}

func build(out string) error {
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	sums := map[string]string{}
	put := func(name string, b []byte, err error) error {
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		sums[name] = fmt.Sprintf("%x  %s\n", sha256.Sum256(b), name)
		return os.WriteFile(filepath.Join(out, name), b, 0o644)
	}

	script := []byte(strings.ReplaceAll(installer, "@VERSION@", cli.Version))
	if err := put("install.sh", script, nil); err != nil {
		return err
	}
	var texts []file // in every package
	for _, name := range []string{"README.md", "LICENSE"} {
		b, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		texts = append(texts, file{name, b, false})
	}
	for _, goos := range []string{"linux", "darwin", "windows"} {
		others, err := licenses(goos)
		if err != nil {
			return err
		}
		for _, arch := range []string{"amd64", "arm64"} {
			b, err := compile(goos, arch)
			if err != nil {
				return err
			}
			files := append([]file{{"ygg", b, true}, {"LICENSES-OTHERS.txt", others, false}}, texts...)
			if goos == "linux" {
				files = append(files, file{"install.sh", script, true}, file{"SHA256SUMS", []byte(fmt.Sprintf("%x  ygg\n", sha256.Sum256(b))), false})
			}
			name := fmt.Sprintf("ygg-%s-%s-%s", cli.Version, goos, arch)
			if goos == "windows" {
				files[0].name = "ygg.exe"
				b, err = zipped(files)
				name += ".zip"
			} else {
				b, err = tarred(files)
				name += ".tar.gz"
			}
			if err := put(name, b, err); err != nil {
				return err
			}
		}
	}
	for _, browser := range []string{"firefox", "chromium"} {
		files, err := extension(filepath.Join("extension", "dist", browser))
		if err != nil {
			return err
		}
		b, err := zipped(append(files, texts...))
		if err := put(fmt.Sprintf("yggdrasil-%s-%s.zip", cli.Version, browser), b, err); err != nil {
			return err
		}
	}
	var list string
	names := []string{}
	for name := range sums {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		list += sums[name]
	}
	return os.WriteFile(filepath.Join(out, "SHA256SUMS"), []byte(list), 0o644)
}

func goTool(env []string, args ...string) ([]byte, error) {
	cmd := exec.Command("go", args...)
	cmd.Env = append(os.Environ(), env...)
	var errOut bytes.Buffer
	cmd.Stderr = &errOut
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go %s: %v\n%s", args[0], err, errOut.String())
	}
	return out, nil
}

func compile(goos, arch string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "ygg-build-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	bin := filepath.Join(dir, "ygg")
	_, err = goTool([]string{"GOOS=" + goos, "GOARCH=" + arch, "CGO_ENABLED=0", "GOFLAGS=-mod=readonly", "GOAMD64=v1", "GOARM64=v8.0"},
		"build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w -buildid=", "-o", bin, "./cmd/ygg")
	if err != nil {
		return nil, err
	}
	return os.ReadFile(bin)
}

// licenses collects what the authors of the code inside ygg ask to pass on.
func licenses(goos string) ([]byte, error) {
	goroot, err := goTool(nil, "env", "GOROOT")
	if err != nil {
		return nil, err
	}
	out, err := goTool([]string{"GOOS=" + goos, "CGO_ENABLED=0"}, "list", "-deps",
		"-f", "{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}\t{{.Dir}}{{end}}{{end}}", "./cmd/ygg")
	if err != nil {
		return nil, err
	}
	var modules []string
	for _, l := range strings.Split(string(out), "\n") {
		if l != "" && !slices.Contains(modules, l) {
			modules = append(modules, l)
		}
	}
	slices.Sort(modules)
	modules = append([]string{"Go\t" + strings.TrimSpace(string(goroot))}, modules...)
	var b bytes.Buffer
	b.WriteString(`Yggdrasil contains code and data of others.

Public Suffix List, https://publicsuffix.org/list/, under the Mozilla Public
License 2.0, https://mozilla.org/MPL/2.0/. Its source is
internal/site/public_suffix_list.dat in the source of Yggdrasil.
`)
	for _, m := range modules {
		name, dir, _ := strings.Cut(m, "\t")
		found, err := filepath.Glob(filepath.Join(dir, "LICENSE*"))
		if err != nil || len(found) == 0 {
			return nil, errors.New("no license found for " + name)
		}
		for _, f := range found {
			text, err := os.ReadFile(f)
			if err != nil {
				return nil, err
			}
			fmt.Fprintf(&b, "\n%s\n%s\n\n%s\n", strings.Repeat("-", 78), name, bytes.TrimSpace(text))
		}
	}
	return b.Bytes(), nil
}

// extensionFiles are all files of the extension. A new one has to be added
// here, so that nothing gets into a package by accident.
var extensionFiles = []string{
	"address.js", "background.js", "fields.js", "icon128.png", "icon16.png", "icon32.png", "icon48.png", "judge.js",
	"manifest.json", "off16.png", "off32.png", "off48.png", "page.js", "popup.css", "popup.html", "popup.js", "words.js",
}

// extension reads a built extension and checks that it fits this program.
func extension(dir string) ([]file, error) {
	there, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("build the extension first (node extension/build.mjs): %w", err)
	}
	for _, d := range there {
		if !slices.Contains(extensionFiles, d.Name()) {
			return nil, errors.New("not on the list of the extension's files: " + filepath.Join(dir, d.Name()))
		}
	}
	var files []file
	for _, name := range extensionFiles {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		files = append(files, file{name, b, false})
	}
	manifest := files[slices.Index(extensionFiles, "manifest.json")].body
	var m struct{ Version string }
	if err := json.Unmarshal(manifest, &m); err != nil {
		return nil, err
	}
	if m.Version != cli.Version {
		return nil, fmt.Errorf("%s is version %q, the program %q", dir, m.Version, cli.Version)
	}
	return files, nil
}

func zipped(files []file) ([]byte, error) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, f := range files {
		h := &zip.FileHeader{Name: f.name, Method: zip.Deflate, Modified: stamp}
		h.SetMode(mode(f))
		w, err := z.CreateHeader(h)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(f.body); err != nil {
			return nil, err
		}
	}
	err := z.Close()
	return b.Bytes(), err
}

func tarred(files []file) ([]byte, error) {
	var b bytes.Buffer
	g := gzip.NewWriter(&b)
	t := tar.NewWriter(g)
	for _, f := range files {
		h := &tar.Header{Name: f.name, Mode: int64(mode(f)), Size: int64(len(f.body)), ModTime: stamp, Format: tar.FormatUSTAR}
		if err := t.WriteHeader(h); err != nil {
			return nil, err
		}
		if _, err := t.Write(f.body); err != nil {
			return nil, err
		}
	}
	err := errors.Join(t.Close(), g.Close())
	return b.Bytes(), err
}

func mode(f file) fs.FileMode {
	if f.exec {
		return 0o755
	}
	return 0o644
}
