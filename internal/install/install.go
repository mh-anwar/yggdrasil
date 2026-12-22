package install

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Options are the flags of ygg install. A nil list means what was found.
type Options struct {
	Browsers, Agents []string
	DryRun           bool
}

// ErrPartly means that something was reported and the rest was done.
var ErrPartly = errors.New("not everything could be done")

// Install registers with browsers and agents. Running it again repairs or
// updates, and changes nothing if all is well.
func (s *System) Install(ctx context.Context, o Options) error {
	if s.inTemp() {
		return fmt.Errorf("ygg is in a temporary folder (%s), and the browsers need it to stay in one place. Move it to a folder that lasts, such as %s, and run ygg install from there", s.Program, s.suggestedFolder())
	}
	if s.State == "" {
		return errors.New("there is no folder to keep settings in: the home folder is unknown")
	}
	for _, b := range o.Browsers {
		if !slices.Contains(Browsers, b) {
			return fmt.Errorf("unknown browser %q. Known are: %s", b, strings.Join(Browsers, ", "))
		}
	}
	for _, a := range o.Agents {
		if !slices.Contains(Agents, a) {
			return fmt.Errorf("unknown agent %q. Known are: %s. For another one, leave --agent out and follow the last lines ygg install prints", a, strings.Join(Agents, ", "))
		}
	}
	browsers, agents := o.Browsers, o.Agents
	if browsers == nil {
		browsers = s.detect()
	}
	if agents == nil {
		for _, a := range Agents {
			if _, err := s.LookPath(a); err == nil {
				agents = append(agents, a)
			}
		}
	}
	r, err := s.load()
	if err != nil {
		return err
	}
	var failed error
	for _, b := range browsers {
		if err := s.addBrowser(r, b, o.DryRun); err != nil {
			s.Say(fmt.Sprintf("%s: %v.", title[b], err))
			failed = ErrPartly
		}
	}
	if len(browsers) == 0 && o.Browsers == nil {
		s.Say("No browser was found. Name one yourself, for example: ygg install --browser firefox")
	}
	for _, b := range s.boxed() {
		s.Say(b + " was found but is not supported: browsers from Snap or Flatpak may not start other programs the usual way. Use the browser's own package instead.")
	}
	for _, a := range agents {
		if err := s.addAgent(ctx, r, a, o.DryRun); err != nil {
			s.Say(fmt.Sprintf("%s: %v.", title[a], err))
			failed = ErrPartly
		}
	}
	if !o.DryRun && !r.empty() {
		if err := s.save(r); err != nil {
			return err
		}
	}
	return failed
}

func (s *System) suggestedFolder() string {
	if s.OS == "windows" {
		return filepath.Join(s.Getenv("LOCALAPPDATA"), "Programs", "Yggdrasil")
	}
	return filepath.Join(s.Home, ".local", "bin")
}

func (s *System) addBrowser(r *record, browser string, dry bool) error {
	p, body := s.place(browser), s.manifest(browser)
	hosts := p.hosts
	if p.key != "" {
		family := "chromium"
		if browser == "firefox" {
			family = "firefox"
		}
		hosts = []string{filepath.Join(s.State, family)}
	}
	for _, dir := range hosts {
		if err := s.addFile(r, filepath.Join(dir, ManifestFile), body, dry); err != nil {
			return err
		}
	}
	if p.key != "" {
		if err := s.addValue(r, p.key+`\`+IDs().NativeHost, filepath.Join(hosts[0], ManifestFile), dry); err != nil {
			return err
		}
	}
	if !dry {
		if !slices.Contains(r.Browsers, browser) {
			r.Browsers = append(r.Browsers, browser)
		}
		s.Say(title[browser] + " can start Yggdrasil.")
	}
	return nil
}

func (s *System) addFile(r *record, path string, body []byte, dry bool) error {
	info, err := os.Lstat(path)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	old := r.file(path)
	var have string
	if exists {
		foreign := fmt.Errorf("%s was not made by this installation, so it was left alone. Delete it if you do not need it, then run ygg install again", path)
		if !info.Mode().IsRegular() {
			return foreign
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		have = hash(b)
		if have == hash(body) {
			return nil
		}
		if old == nil || !slices.Contains(old.SHA256, have) {
			return foreign
		}
	}
	if dry {
		s.Say("Would write " + path)
		return nil
	}
	if err := s.mkdir(r, filepath.Dir(path)); err != nil {
		return err
	}
	if old == nil {
		r.Files = append(r.Files, recordedFile{Path: path})
		old = r.file(path)
	}
	old.SHA256 = []string{hash(body)}
	if have != "" {
		old.SHA256 = append(old.SHA256, have)
	}
	if err := s.save(r); err != nil {
		return err
	}
	return replace(path, body, 0o600)
}

func (s *System) addValue(r *record, key, value string, dry bool) error {
	have, ok, err := s.Registry.Get(key)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(r.Values, func(v recordedValue) bool { return v.Key == key })
	if ok {
		if have == value {
			return nil
		}
		if i < 0 || r.Values[i].Value != have {
			return fmt.Errorf(`the registry key HKEY_CURRENT_USER\%s was not made by this installation, so it was left alone`, key)
		}
	}
	if dry {
		s.Say(`Would set HKEY_CURRENT_USER\` + key)
		return nil
	}
	var missing []string
	for k := key; ; {
		exists, err := s.Registry.Exists(k)
		if err != nil {
			return err
		}
		if exists {
			break
		}
		missing = append(missing, k)
		cut := strings.LastIndex(k, `\`)
		if cut < 0 {
			break
		}
		k = k[:cut]
	}
	slices.Reverse(missing)
	for _, k := range missing {
		if !slices.Contains(r.Keys, k) {
			r.Keys = append(r.Keys, k)
		}
	}
	if i < 0 {
		r.Values = append(r.Values, recordedValue{key, value})
	} else {
		r.Values[i].Value = value
	}
	if err := s.save(r); err != nil {
		return err
	}
	for _, k := range missing {
		if err := s.Registry.Create(k); err != nil {
			return err
		}
	}
	return s.Registry.Set(key, value)
}

// data is what the daemon keeps; only a purge deletes it.
var (
	configData = []string{"rules.json", "config.json"}
	stateData  = []string{"history.jsonl", "history.old.jsonl", "keepassxc.json", "daemon.lock", "run/ygg.sock"}
)

// Uninstall removes what the record lists, as long as it is still ours. What
// could not be removed stays in the record for another try.
func (s *System) Uninstall(ctx context.Context, purge bool) error {
	r, err := s.load()
	if err != nil {
		return err
	}
	var failed error
	fail := func(what string, err error) {
		s.Say(fmt.Sprintf("%s: %v.", what, err))
		failed = ErrPartly
	}
	if r.empty() && !purge {
		s.Say("Nothing is installed.")
	}

	r.Agents = slices.DeleteFunc(r.Agents, func(a recordedAgent) bool {
		if err := s.removeAgent(ctx, a); err != nil {
			fail(title[a.Name], err)
			return false
		}
		return true
	})
	r.Values = slices.DeleteFunc(r.Values, func(v recordedValue) bool {
		have, ok, err := s.Registry.Get(v.Key)
		if err != nil {
			fail(v.Key, err)
			return false
		}
		if !ok {
			return true
		}
		if have != v.Value {
			s.Say(v.Key + " was changed since, so it was left alone.")
			return true
		}
		if err := s.Registry.Delete(v.Key); err != nil {
			fail(v.Key, err)
			return false
		}
		return true
	})
	for _, k := range slices.Backward(r.Keys) {
		if ok, err := s.Registry.Exists(k); err != nil || !ok {
			continue
		}
		if empty, err := s.Registry.Empty(k); err == nil && empty {
			if err := s.Registry.Delete(k); err != nil {
				fail(k, err)
			}
		}
	}
	r.Files = slices.DeleteFunc(r.Files, func(f recordedFile) bool {
		b, err := os.ReadFile(f.Path)
		if errors.Is(err, fs.ErrNotExist) {
			return true
		}
		if err != nil {
			fail(f.Path, err)
			return false
		}
		if i, err := os.Lstat(f.Path); err != nil || !i.Mode().IsRegular() || !slices.Contains(f.SHA256, hash(b)) {
			s.Say(f.Path + " was changed since, so it was left alone.")
			return true
		}
		if err := os.Remove(f.Path); err != nil {
			fail(f.Path, err)
			return false
		}
		return true
	})
	for _, b := range r.Browsers {
		s.Say(title[b] + " no longer starts Yggdrasil.")
	}
	if purge {
		for _, d := range []struct {
			dir   string
			names []string
		}{{s.Config, configData}, {s.State, stateData}} {
			for _, name := range d.names {
				path := filepath.Join(d.dir, filepath.FromSlash(name))
				if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
					fail(path, err)
				}
			}
		}
		os.Remove(filepath.Join(s.State, "run"))
	}

	if failed != nil {
		return errors.Join(failed, s.save(r))
	}
	if err := os.Remove(filepath.Join(s.State, recordFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	// Only empty folders go, and only ours: Remove refuses the others.
	for _, d := range slices.Backward(r.Folders) {
		os.Remove(d)
	}
	if purge {
		os.Remove(s.State)
		os.Remove(s.Config)
	}
	return nil
}

// Installed names the browsers and agents that were set up.
func (s *System) Installed() (browsers, agents []string, err error) {
	r, err := s.load()
	if err != nil {
		return nil, nil, err
	}
	for _, b := range r.Browsers {
		browsers = append(browsers, title[b])
	}
	for _, a := range r.Agents {
		agents = append(agents, title[a.Name])
	}
	return browsers, agents, nil
}
