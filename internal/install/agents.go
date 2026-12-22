package install

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Agents that install can register with.
var Agents = []string{"claude", "codex"}

const server = "yggdrasil"

// launch is the command line an agent starts.
func launch(program, agent string) []string { return []string{program, "mcp", "--agent", agent} }

// carried are the variables that say where our own files are. Codex starts its
// servers with a few variables only, and none of these. Without them ygg would
// look for the rules somewhere else and find none.
var carried = []string{"YGG_HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR"}

func (s *System) carry() []string {
	var env []string
	for _, k := range carried {
		if v := s.Getenv(k); v != "" && (s.OS != "windows" || k == "YGG_HOME") {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// entry is what an agent has under our name.
type entry struct {
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
}

func (e *entry) starts(program, agent string) bool {
	return e != nil && slices.Equal(append([]string{e.Command}, e.Args...), launch(program, agent))
}

// carries reports whether e has what carry says. A runtime folder is missing in
// a cron job or over ssh, which is no reason to take it out.
func (e *entry) carries(env []string) bool {
	for _, k := range carried {
		want := ""
		for _, kv := range env {
			if v, ok := strings.CutPrefix(kv, k+"="); ok {
				want = v
			}
		}
		if e.Env[k] != want && (want != "" || k != "XDG_RUNTIME_DIR") {
			return false
		}
	}
	return true
}

var homeVariable = map[string]string{"claude": "CLAUDE_CONFIG_DIR", "codex": "CODEX_HOME"}

// at makes the agent use the settings in home, or its usual ones.
func at(agent, home string) []string { return []string{homeVariable[agent] + "=" + home} }

// registered returns the agent's entry with our name, nil if there is none.
func (s *System) registered(ctx context.Context, agent, home, exe string) (*entry, error) {
	if agent == "claude" {
		// Asking the program would make it start every server for a check.
		file := s.agentFile(agent, home)
		b, err := os.ReadFile(file)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		var v struct {
			Servers map[string]json.RawMessage `json:"mcpServers"`
		}
		if json.Unmarshal(b, &v) != nil {
			return nil, errors.New("its settings file could not be read: " + file)
		}
		raw, ok := v.Servers[server]
		if !ok {
			return nil, nil
		}
		e := new(entry)
		json.Unmarshal(raw, e) // what does not fit is not ours
		return e, nil
	}
	b, err := s.Command(ctx, at(agent, home), exe, "mcp", "list", "--json")
	if err != nil {
		return nil, err
	}
	var list []struct {
		Name      string `json:"name"`
		Transport entry  `json:"transport"`
	}
	if json.Unmarshal(b, &list) != nil {
		return nil, errors.New("its list of servers could not be read")
	}
	for _, e := range list {
		if e.Name == server {
			return &e.Transport, nil
		}
	}
	return nil, nil
}

func (s *System) agentFile(agent, home string) string {
	switch {
	case agent == "claude" && home != "":
		return filepath.Join(home, ".claude.json")
	case agent == "claude":
		return filepath.Join(s.Home, ".claude.json")
	case home != "":
		return filepath.Join(home, "config.toml")
	}
	return filepath.Join(s.Home, ".codex", "config.toml")
}

func addArgs(agent string, env, line []string) []string {
	args := []string{"mcp", "add", server}
	if agent == "claude" {
		args = []string{"mcp", "add", "--scope", "user", server}
	}
	for _, kv := range env {
		args = append(args, "--env", kv)
	}
	return append(append(args, "--"), line...)
}

func removeArgs(agent string) []string {
	if agent == "claude" {
		return []string{"mcp", "remove", "--scope", "user", server}
	}
	return []string{"mcp", "remove", server}
}

// byHand is the command line that removes our entry.
func byHand(agent, home string) string {
	line := strings.Join(append([]string{agent}, removeArgs(agent)...), " ")
	if home != "" {
		line = homeVariable[agent] + "='" + home + "' " + line
	}
	return line
}

func (s *System) addAgent(ctx context.Context, r *record, agent string, dry bool) error {
	exe, err := s.LookPath(agent)
	if err != nil {
		return fmt.Errorf("the program %q was not found", agent)
	}
	home, env := s.Getenv(homeVariable[agent]), s.carry()
	if home != "" && !filepath.IsAbs(home) {
		return fmt.Errorf("%s must be a full path", homeVariable[agent])
	}
	want := launch(s.Program, agent)
	have, err := s.registered(ctx, agent, home, exe)
	if err != nil {
		return err
	}
	old := r.agent(agent, home)
	switch {
	case have.starts(s.Program, agent) && have.carries(env):
		if old == nil && !dry { // exactly ours, from an install whose record is lost
			r.Agents = append(r.Agents, recordedAgent{Name: agent, Program: s.Program, Home: home})
		}
	case have != nil && !have.starts(s.Program, agent) && (old == nil || !have.starts(old.Program, agent)):
		return fmt.Errorf("it already has another server called %q, which was left alone. Remove or rename it (%s), then run ygg install again", server, byHand(agent, home))
	case dry:
		s.Say(fmt.Sprintf("Would run: %s", strings.Join(append([]string{agent}, addArgs(agent, env, want)...), " ")))
		return nil
	default:
		if old == nil {
			a := recordedAgent{Name: agent, Home: home}
			if _, err := os.Lstat(s.agentFile(agent, home)); errors.Is(err, fs.ErrNotExist) {
				a.Config = s.agentFile(agent, home)
			}
			r.Agents = append(r.Agents, a)
			old = r.agent(agent, home)
		}
		if have != nil {
			if _, err := s.Command(ctx, at(agent, home), exe, removeArgs(agent)...); err != nil {
				return err
			}
		}
		old.Program = s.Program
		if err := s.save(r); err != nil {
			return err
		}
		if _, err := s.Command(ctx, at(agent, home), exe, addArgs(agent, env, want)...); err != nil {
			r.Agents = slices.DeleteFunc(r.Agents, func(a recordedAgent) bool { return a.Name == agent && a.Home == home })
			return errors.Join(err, s.save(r))
		}
	}
	if dry {
		s.Say(title[agent] + " needs no change.")
		return nil
	}
	s.Say(fmt.Sprintf("%s can use Yggdrasil. Start it anew if it is open.", title[agent]))
	if agent == "codex" {
		// Codex gives up after 60 s, less than a question may take.
		if file := s.agentFile(agent, home); addTimeout(file) != nil {
			s.Say(fmt.Sprintf("Please raise Codex's time limit yourself, since its settings are written in a way ygg does not change: in %s, add tool_timeout_sec = 300 to the entry %q. Otherwise Codex gives up after 60 seconds, before you may have answered a question.", file, server))
		}
	}
	return nil
}

// addTimeout puts the limit below the table header that Codex has just written.
func addTimeout(path string) error {
	path = real(path) // settings are often links into a folder of dotfiles
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := strings.SplitAfter(string(b), "\n")
	for i, l := range lines {
		if strings.TrimSpace(l) != "[mcp_servers."+server+"]" {
			continue
		}
		for _, l := range lines[i+1:] {
			l = strings.TrimSpace(l)
			if strings.HasPrefix(l, "[") {
				break
			}
			if strings.HasPrefix(l, "tool_timeout_sec") {
				return nil
			}
		}
		end := "\n"
		if strings.HasSuffix(l, "\r\n") {
			end = "\r\n"
		}
		lines = slices.Insert(lines, i+1, "tool_timeout_sec = 300"+end)
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		return replace(path, []byte(strings.Join(lines, "")), info.Mode().Perm())
	}
	return errors.New("no entry of ours in " + path)
}

func (s *System) removeAgent(ctx context.Context, a recordedAgent) error {
	exe, err := s.LookPath(a.Name)
	if err != nil {
		if _, err := os.Lstat(s.agentFile(a.Name, a.Home)); errors.Is(err, fs.ErrNotExist) {
			return nil // the agent is gone with its settings
		}
		return fmt.Errorf("the program was not found, so its entry %q is still there. When the program is back, run: %s", server, byHand(a.Name, a.Home))
	}
	have, err := s.registered(ctx, a.Name, a.Home, exe)
	if err != nil {
		return err
	}
	switch {
	case have == nil:
	case !have.starts(a.Program, a.Name):
		s.Say(fmt.Sprintf("%s: its server %q was changed since, so it was left alone.", title[a.Name], server))
		return nil
	default:
		if _, err := s.Command(ctx, at(a.Name, a.Home), exe, removeArgs(a.Name)...); err != nil {
			return err
		}
		if have, err := s.registered(ctx, a.Name, a.Home, exe); err != nil || have != nil {
			return errors.Join(fmt.Errorf("its entry %q is still there. Run: %s", server, byHand(a.Name, a.Home)), err)
		}
	}
	if a.Config != "" {
		if i, err := os.Lstat(a.Config); err == nil && i.Mode().IsRegular() && i.Size() == 0 {
			os.Remove(a.Config)
		}
	}
	s.Say(title[a.Name] + " no longer uses Yggdrasil.")
	return nil
}
