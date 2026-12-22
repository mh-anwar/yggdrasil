package run

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

const maxDescription = 256 // characters, as the protocol allows

const inline = ", running code typed on the spot"

// Describe names a command for the question the user is asked: the full path of
// what would run, since anything can be called "gh", and whether it is a shell
// or interpreter that gets its code from the agent instead of from a file.
func Describe(argv []string, dir string) string {
	if len(argv) == 0 {
		return ""
	}
	name := argv[0]
	if found, err := exec.LookPath(name); err == nil {
		name = found
	}
	if strings.ContainsRune(name, filepath.Separator) && !filepath.IsAbs(name) {
		if dir == "" {
			dir = "."
		}
		name = filepath.Join(dir, name) // as exec does it
		if abs, err := filepath.Abs(name); err == nil {
			name = abs
		}
	}
	tail := ""
	if runsInline(append([]string{name}, argv[1:]...), dir) {
		tail = inline
	}
	name = strings.ToValidUTF8(name, "\uFFFD")
	if max := maxDescription - len(tail); utf8.RuneCountInString(name) > max {
		r := []rune(name)
		half := (max - 3) / 2
		name = string(r[:half]) + "..." + string(r[len(r)-half:])
	}
	return name + tail
}

var (
	shells       = regexp.MustCompile(`^(sh|bash|dash|ash|zsh|ksh|mksh|csh|tcsh|fish|busybox|pwsh|powershell|cmd)$`)
	interpreters = regexp.MustCompile(`^(python|pypy|perl|ruby|node|nodejs|deno|bun|php|lua|luajit|tclsh|osascript|Rscript|awk|gawk|mawk)$`)
	version      = regexp.MustCompile(`[-0-9.]+$`)
	// Programs that start the one named in their arguments.
	launchers = regexp.MustCompile(`^(env|nice|nohup|timeout|xargs|sudo|doas|setsid|stdbuf|time|command|exec|ionice|chrt|taskset|strace|script|watch|flock|parallel|ssh|uv|npx|find)$`)
	// -c and -e, also together with others as in -lc, and their long names.
	codeFlag = regexp.MustCompile(`^(-[a-zA-Z]*[ceEprx]|--?(eval|print|command|code|run|encodedcommand|execute)(=.*)?|/[cCkK])$`)
)

func kind(path string) string {
	base := filepath.Base(path)
	base = strings.TrimSuffix(strings.TrimSuffix(base, ".exe"), ".EXE")
	switch short := version.ReplaceAllString(base, ""); {
	case shells.MatchString(base), shells.MatchString(short):
		return "shell"
	case interpreters.MatchString(short):
		return "interpreter"
	case launchers.MatchString(base):
		return "launcher"
	}
	return ""
}

// realKind also looks where a link leads: the agent can give a shell any name.
func realKind(path string) string {
	if k := kind(path); k != "" {
		return k
	}
	if to, err := filepath.EvalSymlinks(path); err == nil {
		return kind(to)
	}
	return ""
}

// runsInline errs on the side of saying so.
func runsInline(argv []string, dir string) bool {
	switch realKind(argv[0]) {
	case "":
		return false
	case "launcher":
		for i, a := range argv[1:] {
			if k := realKind(lookup(a)); k == "shell" || k == "interpreter" {
				return runsInline(argv[i+1:], dir)
			}
		}
		return false
	}
	if len(argv) == 2 && (argv[1] == "--version" || argv[1] == "--help") {
		return false
	}
	for _, a := range argv[1:] {
		if a == "-m" {
			return false // a Python module, which is a file
		}
		if codeFlag.MatchString(a) || a == "-" || a == "eval" {
			return true
		}
		if !strings.HasPrefix(a, "-") {
			file := a
			if !filepath.IsAbs(a) {
				file = filepath.Join(dir, a)
			}
			i, err := os.Stat(file)
			if err == nil && i.Mode().IsRegular() {
				return false // a script in a file; what follows belongs to it
			}
			// An awk program. Anything else may be the value of an option.
			if strings.ContainsAny(a, " ;{}()\n") {
				return true
			}
		}
	}
	return len(argv) == 1 || strings.HasPrefix(argv[len(argv)-1], "-") // reads its code from the input
}

func lookup(name string) string {
	if found, err := exec.LookPath(name); err == nil {
		return found
	}
	return name
}
