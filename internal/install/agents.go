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

// registered returns the command line behind the agent's server of our name,
// nil if there is none.
func (s *System) registered(ctx context.Context, agent, exe string) ([]string, error) {
	type entry struct {
		Name    string   `json:"name"`
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	if agent == "claude" {
		// Asking the program would make it start every server for a check.
		b, err := os.ReadFile(s.claudeFile())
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
			return nil, errors.New("its settings file could not be read: " + s.claudeFile())
		}
		raw, ok := v.Servers[server]
		if !ok {
			return nil, nil
		}
		var e entry
		json.Unmarshal(raw, &e) // what does not fit is not ours
		return append([]string{e.Command}, e.Args...), nil
	}
	b, err := s.Command(ctx, exe, "mcp", "list", "--json")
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
			return append([]string{e.Transport.Command}, e.Transport.Args...), nil
		}
	}
	return nil, nil
}

func (s *System) claudeFile() string {
	if dir := s.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, ".claude.json")
	}
	return filepath.Join(s.Home, ".claude.json")
}

func (s *System) codexFile() string {
	if dir := s.Getenv("CODEX_HOME"); dir != "" {
		return filepath.Join(dir, "config.toml")
	}
	return filepath.Join(s.Home, ".codex", "config.toml")
}

func (s *System) agentFile(agent string) string {
	if agent == "claude" {
		return s.claudeFile()
	}
	return s.codexFile()
}

func addArgs(agent string, line []string) []string {
	args := []string{"mcp", "add"}
	if agent == "claude" {
		args = append(args, "--scope", "user")
	}
	return append(append(args, server, "--"), line...)
}

func removeArgs(agent string) []string {
	if agent == "claude" {
		return []string{"mcp", "remove", "--scope", "user", server}
	}
	return []string{"mcp", "remove", server}
}

func (s *System) addAgent(ctx context.Context, r *record, agent string, dry bool) error {
	exe, err := s.LookPath(agent)
	if err != nil {
		return fmt.Errorf("the program %q was not found", agent)
	}
	want := launch(s.Program, agent)
	have, err := s.registered(ctx, agent, exe)
	if err != nil {
		return err
	}
	old := r.agent(agent)
	switch {
	case slices.Equal(have, want):
		if old == nil {
			s.Say(fmt.Sprintf("%s already knows Yggdrasil from before; uninstall will leave that alone.", title[agent]))
			return nil
		}
	case have != nil && (old == nil || !slices.Equal(have, launch(old.Program, agent))):
		return fmt.Errorf("it already has another server called %q, which was left alone. Remove or rename it (%s), then run ygg install again",
			server, strings.Join(append([]string{agent}, removeArgs(agent)...), " "))
	default:
		if dry {
			s.Say(fmt.Sprintf("Would run: %s", strings.Join(append([]string{agent}, addArgs(agent, want)...), " ")))
			return nil
		}
		if old == nil {
			a := recordedAgent{Name: agent}
			if _, err := os.Lstat(s.agentFile(agent)); errors.Is(err, fs.ErrNotExist) {
				a.Config = s.agentFile(agent)
			}
			r.Agents = append(r.Agents, a)
			old = r.agent(agent)
		}
		if have != nil {
			if _, err := s.Command(ctx, exe, removeArgs(agent)...); err != nil {
				return err
			}
		}
		old.Program = s.Program
		if err := s.save(r); err != nil {
			return err
		}
		if _, err := s.Command(ctx, exe, addArgs(agent, want)...); err != nil {
			r.Agents = slices.DeleteFunc(r.Agents, func(a recordedAgent) bool { return a.Name == agent })
			return errors.Join(err, s.save(r))
		}
	}
	if agent == "codex" && !dry {
		// Codex gives up after 60 s, less than a question may take.
		if err := addTimeout(s.codexFile()); err != nil {
			return fmt.Errorf("the time limit could not be set: %w", err)
		}
	}
	s.Say(fmt.Sprintf("%s can use Yggdrasil. Start it anew if it is open.", title[agent]))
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
	manual := strings.Join(append([]string{a.Name}, removeArgs(a.Name)...), " ")
	exe, err := s.LookPath(a.Name)
	if err != nil {
		if _, err := os.Lstat(s.agentFile(a.Name)); errors.Is(err, fs.ErrNotExist) {
			return nil // the agent is gone with its settings
		}
		return fmt.Errorf("the program was not found. When it is back, run: %s", manual)
	}
	have, err := s.registered(ctx, a.Name, exe)
	if err != nil {
		return err
	}
	switch {
	case have == nil:
	case !slices.Equal(have, launch(a.Program, a.Name)):
		s.Say(fmt.Sprintf("%s: its server %q was changed since, so it was left alone.", title[a.Name], server))
		return nil
	default:
		if _, err := s.Command(ctx, exe, removeArgs(a.Name)...); err != nil {
			return err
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
