// Package program finds the file that a command would start, and tells whether
// that program only runs what it is told.
package program

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mh-anwar/yggdrasil/internal/proto"
)

// ErrUnusable is a program that is there but cannot be named in a rule or
// started: no permission, or a path that is too long or does not show as what it is.
var ErrUnusable = errors.New("program: cannot be used")

// Resolve returns the full path of what name means in the folder dir, or in
// the current one if dir is empty. Links are left as they are: many names can
// lead to one file that behaves differently for each. Whoever asks about the
// path has to start exactly it.
func Resolve(name, dir string) (string, error) {
	if name == "" {
		return "", fs.ErrNotExist
	}
	path := name
	if strings.ContainsRune(name, filepath.Separator) || strings.ContainsRune(name, '/') {
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path) // as a shell in dir would
		}
		var err error
		if path, err = filepath.Abs(path); err != nil {
			return "", ErrUnusable
		}
	}
	// This also refuses what is found through a "." in PATH.
	path, err := exec.LookPath(path)
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
		return "", fs.ErrNotExist
	}
	if err != nil || !filepath.IsAbs(path) || !Readable(path) || utf8.RuneCountInString(path) > proto.MaxProgram {
		return "", ErrUnusable
	}
	return filepath.Clean(path), nil
}

// Readable reports whether a path shows on a screen as what it is: nothing
// invisible, no line break, nothing that changes the direction of the text, and
// no space that looks like another number of spaces.
func Readable(path string) bool {
	for _, r := range path {
		if !unicode.IsPrint(r) || strings.ContainsRune("\u115f\u1160\u2800\u3164\uffa0", r) { // the last are letters without a shape
			return false
		}
	}
	return !strings.Contains(path, "  ") && utf8.ValidString(path)
}

// Programs whose work is to run code or other programs that they are given:
// in an argument, on their input, or in a file or folder that whoever starts
// them picks. The list cannot be complete, since many others can do it on the
// side. It holds those that are made for it.
var runners = regexp.MustCompile(`(?i)^(` + strings.Join(strings.Fields(`
	sh bash rbash dash ash zsh ksh mksh oksh lksh yash csh tcsh fish nu elvish xonsh pwsh powershell cmd busybox toybox
	python pythonw pypy ipython perl ruby irb jruby node nodejs deno bun ts-node tsx php lua luajit tclsh wish expect
	osascript r rscript julia octave guile racket sbcl clisp clojure clj bb emacs vi vim vim\.basic vim\.tiny nvim ed ex
	awk gawk mawk nawk original-awk sed gsed jq gojq jaq yq m4 bc dc gnuplot sqlite sqlite3 psql mysql mariadb
	java jshell scala kotlin groovy erl escript iex elixir ghci runghc runhaskell stack cabal ocaml swift dotnet go cargo rustup
	wscript cscript mshta rundll32
	env nice nohup timeout gtimeout xargs gxargs sudo doas su runuser pkexec setsid stdbuf time ionice chrt taskset chroot
	unshare nsenter setpriv capsh prlimit numactl setarch linux32 linux64 systemd-run dbus-run-session dbus-launch xvfb-run
	strace ltrace gdb lldb perf valgrind script watch flock parallel entr tmux screen find gfind fd fdfind
	start-stop-daemon ld\.so ld-linux.* ld-musl.*
	make gmake cmake ninja just task rake ant mvn gradle gradlew scons bazel meson
	npm npx pnpm pnpx yarn yarnpkg bunx corepack uv uvx pipx poetry pipenv conda mamba nix nix-shell bundle direnv mise asdf
`), "|") + `)$`)

// Endings such as the 3.12 in python3.12, and those of Windows.
var (
	version = regexp.MustCompile(`[-.0-9]+$`)
	windows = regexp.MustCompile(`(?i)\.(exe|com)$`)
)

func isRunner(path string) bool {
	base := windows.ReplaceAllString(filepath.Base(path), "")
	return runners.MatchString(base) || runners.MatchString(version.ReplaceAllString(base, ""))
}

// Inline reports whether what happens is decided not by the program but by
// what it is given. It goes by the names of the program and of the file it is
// a link to, since the agent can give a shell any name.
func Inline(path string) bool {
	if isRunner(path) {
		return true
	}
	to, err := filepath.EvalSymlinks(path)
	return err == nil && isRunner(to)
}

// Replaceable reports whether programs of the user can put something else in
// the place of this one.
func Replaceable(path string) bool {
	if outside(path) || outside(target(path)) {
		return true
	}
	for _, start := range []string{path, target(path)} {
		for p := start; ; p = filepath.Dir(p) {
			if writable(p) {
				return true
			}
			if p == filepath.Dir(p) {
				break
			}
		}
	}
	return false
}

func target(path string) string {
	if to, err := filepath.EvalSymlinks(path); err == nil {
		return to
	}
	return path
}

func writable(path string) bool {
	i, err := os.Lstat(path)
	return err == nil && i.Mode()&fs.ModeSymlink == 0 && ours(i)
}
