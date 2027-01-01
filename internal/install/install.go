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
	"time"
	"unicode/utf8"

	"github.com/mh-anwar/yggdrasil/icon"
)

// Options are the flags of ygg install. A nil list means what was found.
type Options struct {
	Browsers, Agents []string
	DryRun, Local    bool
}

// ErrPartly means that something was reported and the rest was done.
var ErrPartly = errors.New("not everything could be done")

// Install registers with browsers and agents. Running it again repairs or
// updates, and changes nothing if all is well.
func (s *System) Install(ctx context.Context, o Options) error {
	source := s.Program
	if o.Local {
		if s.OS != "linux" {
			return errors.New("--local requires Linux")
		}
		s.Program = filepath.Join(s.suggestedFolder(), "ygg")
	}
	if s.inTemp() {
		return fmt.Errorf("ygg is in a temporary folder (%s), and the browsers need it to stay in one place. Move it to a folder that lasts, such as %s, and run ygg install from there", s.Program, s.suggestedFolder())
	}
	if !utf8.ValidString(s.Program + s.State) {
		return errors.New("the path of ygg or of your home folder has characters that are not UTF-8, which the browsers cannot read. Move ygg to a folder with a plain name and run ygg install from there")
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
	if o.Local {
		body, err := os.ReadFile(source)
		if err != nil {
			return err
		}
		if err := s.writeFile(r, s.Program, body, 0o755, o.DryRun); err != nil {
			return err
		}
	}
	var failed error
	for _, b := range browsers {
		if err := s.addBrowser(r, b, o.DryRun); err != nil {
			s.Say(fmt.Sprintf("%s: %v.", title[b], err))
			failed = ErrPartly
		}
	}
	if len(browsers) == 0 && o.Browsers == nil && s.OS != "linux" {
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
	if s.OS == "linux" && failed == nil {
		path, body := s.launcher()
		if path == "" {
			return errors.New("invalid program path")
		}
		if err := s.addIcons(r, o.DryRun); err != nil {
			s.Say(fmt.Sprintf("Icon: %v.", err))
			failed = ErrPartly
		}
		if err := s.addFile(r, path, body, o.DryRun); err != nil {
			return err
		}
	}
	if !o.DryRun && !r.empty() {
		r.Program = s.Program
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
		hosts = []string{s.windowsHosts(browser)}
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

// windowsHosts is the folder of a manifest that a registry key points to.
func (s *System) windowsHosts(browser string) string {
	if browser == "firefox" {
		return filepath.Join(s.State, "firefox")
	}
	return filepath.Join(s.State, "chromium")
}

func (s *System) addFile(r *record, path string, body []byte, dry bool) error {
	return s.writeFile(r, path, body, 0o600, dry)
}

func (s *System) writeFile(r *record, path string, body []byte, mode fs.FileMode, dry bool) error {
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
			if old == nil && !dry { // exactly ours, from an install whose record is lost
				r.Files = append(r.Files, recordedFile{path, []string{have}})
			}
			return nil
		}
		// The official v0.1.0 Linux tarballs predate managed executables.
		legacy := mode == 0o755 && (have == "04e3a9cab526a0d02255ff066338de35150a7022c5ea709720ef4a85eb2d752d" ||
			have == "c2bf0539da8a2b1d4ea434fb390cd83b68f487cbdb2e9ffd12134eeb9001a7f2")
		if !legacy && (old == nil || !slices.Contains(old.SHA256, have)) {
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
	return replace(path, body, mode)
}

func (s *System) addValue(r *record, key, value string, dry bool) error {
	have, ok, err := s.Registry.Get(key)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(r.Values, func(v recordedValue) bool { return v.Key == key })
	if ok {
		if have == value {
			if i < 0 && !dry {
				r.Values = append(r.Values, recordedValue{key, value})
			}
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
		if err := s.Registry.Create(k); err != nil {
			return err
		}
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
	return s.Registry.Set(key, value)
}

// data is what the daemon keeps; only a purge deletes it.
var (
	configData = []string{"rules.json", "config.json"}
	stateData  = []string{"history.jsonl", "history.old.jsonl", "keepassxc.json", "daemon.lock", "run/ygg.sock", "agentsurf.sha256", "window.json"}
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
	s.adopt(ctx, r)
	if r.empty() && !purge {
		s.Say("Nothing of this ygg is installed.")
	}

	r.Agents = slices.DeleteFunc(r.Agents, func(a recordedAgent) bool {
		if err := s.removeAgent(ctx, a); err != nil {
			fail(title[a.Name], err)
			return false
		}
		return true
	})
	kept := false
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
			kept = true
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
		i, err := os.Lstat(f.Path)
		if errors.Is(err, fs.ErrNotExist) {
			return true
		}
		var b []byte
		if err == nil && i.Mode().IsRegular() {
			b, err = os.ReadFile(f.Path)
		}
		if err != nil {
			fail(f.Path, err)
			return false
		}
		if !i.Mode().IsRegular() || !slices.Contains(f.SHA256, hash(b)) {
			s.Say(f.Path + " was changed since, so it was left alone.")
			kept = true
			return true
		}
		if err := os.Remove(f.Path); err != nil {
			fail(f.Path, err)
			return false
		}
		return true
	})
	if len(r.Files) == 0 && len(r.Values) == 0 && !kept {
		for _, b := range r.Browsers {
			s.Say(title[b] + " no longer starts Yggdrasil.")
		}
		r.Browsers = nil
	}
	if err := s.Stop(ctx); err != nil {
		// It would write its files again after a purge.
		fail("The background process", fmt.Errorf("it could not be stopped (%w). Close your browsers and try again", err))
		return errors.Join(failed, s.save(r))
	}
	if purge {
		s.purge(fail)
	}

	if failed != nil {
		return errors.Join(failed, s.save(r))
	}
	if err := os.Remove(filepath.Join(s.State, recordFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if s.OS == "linux" {
		s.touchIcons()
	}
	// Only empty folders go, and only ours.
	for _, d := range slices.Backward(r.Folders) {
		removeFolder(d)
	}
	if purge {
		removeFolder(s.State)
		removeFolder(s.Config)
	}
	return nil
}

// adopt puts into the record what is exactly ours but not listed, as after
// the record was lost, and names what looks like ours and is not.
func (s *System) adopt(ctx context.Context, r *record) {
	if s.OS == "linux" {
		path, body := s.launcher()
		if i, err := os.Lstat(path); err == nil && i.Mode().IsRegular() && r.file(path) == nil {
			if have, e := os.ReadFile(path); e == nil && hash(have) == hash(body) {
				r.Files = append(r.Files, recordedFile{path, []string{hash(have)}})
				// Another ygg has the same icons: they are ours only with the launcher.
				for _, f := range icon.Theme() {
					path := filepath.Join(s.icons(), f.Path)
					if i, err := os.Lstat(path); err != nil || !i.Mode().IsRegular() || r.file(path) != nil {
						continue
					}
					if have, err := os.ReadFile(path); err == nil && hash(have) == hash(f.Body) {
						r.Files = append(r.Files, recordedFile{path, []string{hash(have)}})
					}
				}
			}
		}
	}
	named := map[string]bool{}
	for _, b := range Browsers {
		p, body := s.place(b), s.manifest(b)
		hosts, key := p.hosts, ""
		if p.key != "" {
			hosts, key = []string{s.windowsHosts(b)}, p.key+`\`+IDs().NativeHost
		}
		found := false
		for _, dir := range hosts {
			path := filepath.Join(dir, ManifestFile)
			i, err := os.Lstat(path)
			if err != nil || r.file(path) != nil {
				continue
			}
			if have, err := os.ReadFile(path); err == nil && i.Mode().IsRegular() && hash(have) == hash(body) {
				r.Files = append(r.Files, recordedFile{path, []string{hash(have)}})
				found = true
			} else if !named[path] {
				named[path] = true
				s.Say(path + " belongs to another installation, so it was left alone.")
			}
		}
		if key != "" && !slices.ContainsFunc(r.Values, func(v recordedValue) bool { return v.Key == key }) {
			value := filepath.Join(hosts[0], ManifestFile)
			if have, ok, err := s.Registry.Get(key); err == nil && ok && have == value && r.file(value) != nil {
				r.Values = append(r.Values, recordedValue{key, value})
				found = true
			}
		}
		if found && !slices.Contains(r.Browsers, b) {
			r.Browsers = append(r.Browsers, b)
		}
	}
	for _, a := range Agents {
		home := s.Getenv(homeVariable[a])
		exe, err := s.LookPath(a)
		if err != nil || r.agent(a, home) != nil {
			continue
		}
		have, err := s.registered(ctx, a, home, exe)
		switch {
		case err != nil:
			s.Say(fmt.Sprintf("%s: %v. If it has an entry %q, remove it with: %s", title[a], err, server, byHand(a, home)))
		case have.starts(s.Program, a):
			r.Agents = append(r.Agents, recordedAgent{Name: a, Program: s.Program, Home: home})
		case have != nil:
			s.Say(fmt.Sprintf("%s has an entry %q for another program, so it was left alone.", title[a], server))
		}
	}
}

func (s *System) purge(fail func(string, error)) {
	files := []string{}
	for _, name := range configData {
		files = append(files, filepath.Join(s.Config, name))
	}
	// The daemon notes its socket in the lock file. It may lie in the runtime
	// folder of another session than ours.
	var folder string
	if b, err := os.ReadFile(filepath.Join(s.State, "daemon.lock")); err == nil {
		if sock := string(b); filepath.IsAbs(sock) && filepath.Base(sock) == "ygg.sock" {
			files, folder = append(files, sock), filepath.Dir(sock)
		}
	}
	for _, name := range stateData {
		files = append(files, filepath.Join(s.State, filepath.FromSlash(name)))
	}
	for _, path := range files {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			fail(path, err)
		}
	}
	if folder != "" {
		removeFolder(folder)
	}
	removeFolder(filepath.Join(s.State, "run"))
}

// Installed names the browsers and agents that were set up, and what is wrong
// with that now.
func (s *System) Installed() (names, troubles []string, err error) {
	r, err := s.load()
	if err != nil {
		return nil, nil, err
	}
	for _, b := range r.Browsers {
		names = append(names, title[b])
	}
	for _, a := range r.Agents {
		if name := title[a.Name]; !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	programs := []string{r.Program}
	for _, a := range r.Agents {
		programs = append(programs, a.Program)
	}
	slices.Sort(programs)
	for _, p := range slices.Compact(programs) {
		if p == "" {
			continue
		}
		if i, err := os.Stat(p); err != nil || i.IsDir() {
			troubles = append(troubles, fmt.Sprintf("The browsers or agents look for ygg at %s, where it no longer is.", p))
		} else if this, err := os.Stat(s.Program); err == nil && !os.SameFile(i, this) {
			troubles = append(troubles, fmt.Sprintf("The browsers or agents use another ygg, at %s.", p))
		}
	}
	for _, f := range r.Files {
		if b, err := os.ReadFile(f.Path); err != nil || !slices.Contains(f.SHA256, hash(b)) {
			troubles = append(troubles, f.Path+" is missing or was changed.")
		}
	}
	return names, troubles, nil
}

func (s *System) data() string {
	if dir := s.Getenv("XDG_DATA_HOME"); filepath.IsAbs(dir) {
		return dir
	}
	return filepath.Join(s.Home, ".local", "share")
}

func (s *System) icons() string { return filepath.Join(s.data(), "icons", "hicolor") }

func (s *System) addIcons(r *record, dry bool) error {
	var errs []error
	for _, f := range icon.Theme() {
		errs = append(errs, s.addFile(r, filepath.Join(s.icons(), f.Path), f.Body, dry))
	}
	if !dry {
		s.touchIcons()
	}
	return errors.Join(errs...)
}

// touchIcons makes desktops look again: an icon cache counts only while it is
// newer than the theme's folder.
func (s *System) touchIcons() {
	now := time.Now()
	os.Chtimes(s.icons(), now, now)
}

// Desktop Entry unescapes the string before interpreting Exec quoting.
func (s *System) launcher() (string, []byte) {
	if strings.ContainsAny(s.Program, "\r\n") {
		return "", nil
	}
	var exe strings.Builder
	for _, r := range s.Program {
		switch r {
		case '%':
			exe.WriteRune('%')
		case '\\':
			exe.WriteString(`\\`)
			exe.WriteRune('\\')
		case '"', '$', '`':
			exe.WriteString(`\\`)
		}
		exe.WriteRune(r)
	}
	return filepath.Join(s.data(), "applications", "yggdrasil.desktop"), []byte("[Desktop Entry]\nType=Application\nName=Yggdrasil Passwords\nIcon=" + icon.Name + "\nStartupWMClass=yggdrasil\nCategories=Utility;Security;\nTerminal=false\nExec=\"" + exe.String() + "\" open\n")
}
