package install

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"slices"
)

// Browsers in the order they are shown.
var Browsers = []string{"firefox", "chrome", "chromium", "edge", "brave"}

var title = map[string]string{
	"firefox": "Firefox", "chrome": "Chrome", "chromium": "Chromium", "edge": "Edge", "brave": "Brave",
	"claude": "Claude Code", "codex": "Codex",
}

// place is where one browser looks for host manifests.
type place struct {
	profiles []string // the browser is in use if one of these folders exists
	hosts    []string // folders for the manifest
	key      string   // windows: the registry key instead
}

func (s *System) place(browser string) place {
	join := filepath.Join
	switch s.OS {
	case "windows":
		local, roaming := s.Getenv("LOCALAPPDATA"), s.Getenv("APPDATA")
		return map[string]place{
			"firefox":  {profiles: []string{join(roaming, "Mozilla", "Firefox")}, key: `Software\Mozilla\NativeMessagingHosts`},
			"chrome":   {profiles: []string{join(local, "Google", "Chrome", "User Data")}, key: `Software\Google\Chrome\NativeMessagingHosts`},
			"chromium": {profiles: []string{join(local, "Chromium", "User Data")}, key: `Software\Chromium\NativeMessagingHosts`},
			"edge":     {profiles: []string{join(local, "Microsoft", "Edge", "User Data")}, key: `Software\Microsoft\Edge\NativeMessagingHosts`},
			// Brave reads Chrome's key.
			"brave": {profiles: []string{join(local, "BraveSoftware", "Brave-Browser", "User Data")}, key: `Software\Google\Chrome\NativeMessagingHosts`},
		}[browser]
	case "darwin":
		lib := join(s.Home, "Library", "Application Support")
		if browser == "firefox" {
			return place{profiles: []string{join(lib, "Firefox")}, hosts: []string{join(lib, "Mozilla", "NativeMessagingHosts")}}
		}
		dir := map[string]string{
			"chrome": join(lib, "Google", "Chrome"), "chromium": join(lib, "Chromium"),
			"edge": join(lib, "Microsoft Edge"), "brave": join(lib, "BraveSoftware", "Brave-Browser"),
		}
		p := place{profiles: []string{dir[browser]}, hosts: []string{join(dir[browser], "NativeMessagingHosts")}}
		if browser == "brave" {
			p.hosts = append(p.hosts, join(dir["chrome"], "NativeMessagingHosts"))
		}
		return p
	}
	config := join(s.Home, ".config")
	if dir := s.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(dir) {
		config = dir // the Chromium browsers follow it
	}
	if browser == "firefox" {
		return place{
			profiles: []string{join(s.Home, ".mozilla", "firefox"), join(config, "mozilla", "firefox")},
			hosts:    []string{join(s.Home, ".mozilla", "native-messaging-hosts")},
		}
	}
	dir := join(config, map[string]string{
		"chrome": "google-chrome", "chromium": "chromium", "edge": "microsoft-edge",
		"brave": filepath.Join("BraveSoftware", "Brave-Browser"),
	}[browser])
	return place{profiles: []string{dir}, hosts: []string{join(dir, "NativeMessagingHosts")}}
}

func (s *System) detect() []string {
	return slices.DeleteFunc(slices.Clone(Browsers), func(b string) bool {
		return !slices.ContainsFunc(s.place(b).profiles, isDir)
	})
}

// boxed names browsers from Snap or Flatpak, which start hosts under other
// rules.
func (s *System) boxed() (found []string) {
	if s.OS != "linux" {
		return nil
	}
	for _, b := range []struct{ name, dir string }{
		{"Firefox (Snap)", "snap/firefox"}, {"Chromium (Snap)", "snap/chromium"}, {"Brave (Snap)", "snap/brave"},
		{"Firefox (Flatpak)", ".var/app/org.mozilla.firefox"}, {"Chromium (Flatpak)", ".var/app/org.chromium.Chromium"},
		{"Chrome (Flatpak)", ".var/app/com.google.Chrome"}, {"Edge (Flatpak)", ".var/app/com.microsoft.Edge"},
		{"Brave (Flatpak)", ".var/app/com.brave.Browser"},
	} {
		if isDir(filepath.Join(s.Home, filepath.FromSlash(b.dir))) {
			found = append(found, b.name)
		}
	}
	return found
}

func (s *System) manifest(browser string) []byte {
	ids := IDs()
	m := struct {
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Path        string   `json:"path"`
		Type        string   `json:"type"`
		Origins     []string `json:"allowed_origins,omitempty"`
		Extensions  []string `json:"allowed_extensions,omitempty"`
	}{Name: ids.NativeHost, Description: "Yggdrasil", Path: s.Program, Type: "stdio"}
	if browser == "firefox" {
		m.Extensions = ids.Firefox
	} else {
		for _, id := range ids.Chromium {
			m.Origins = append(m.Origins, "chrome-extension://"+id+"/")
		}
	}
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	e.Encode(m) // strings only, cannot fail
	return b.Bytes()
}
