// Package policy holds the tests that keep Yggdrasil from talking to the
// network: docs/ARCHITECTURE.md section 10. They read the source and the list
// of everything that is linked into ygg, on all three systems.
package policy

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const module = "github.com/mh-anwar/yggdrasil/"

// linked is everything outside the standard library that may be in ygg.
var linked = []string{
	module,
	"golang.org/x/crypto/", "golang.org/x/sys/", "golang.org/x/term",
	"github.com/makiuchi-d/gozxing", "golang.org/x/text/", "golang.org/x/xerrors",
	"github.com/Microsoft/go-winio", // windows only
}

// banned are the parts of the standard library that reach the network, open
// ports, write to a log service or load code.
var banned = regexp.MustCompile(`^(net/(http|smtp|rpc|textproto|mail)(/.*)?|crypto/tls|log/syslog|expvar|plugin)$`)

// checkLinked looks at the packages of the program for one system. overlay is
// an optional go build -overlay file, with which the test plants a mistake.
func checkLinked(root, goos, overlay string) ([]string, error) {
	args := []string{"list", "-deps", "-f", "{{.ImportPath}} {{.Standard}}"}
	if overlay != "" {
		args = append(args, "-overlay", overlay)
	}
	cmd := exec.Command("go", append(args, "./cmd/ygg")...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH=amd64", "CGO_ENABLED=0", "GOFLAGS=-mod=readonly", "GOPROXY=off")
	var errOut strings.Builder
	cmd.Stderr = &errOut
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list for %s: %v\n%s", goos, err, errOut.String())
	}
	var bad []string
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for _, l := range lines {
		path, standard, _ := strings.Cut(l, " ")
		switch {
		case standard == "true" && banned.MatchString(path):
			bad = append(bad, goos+": "+path+" is linked in")
		case standard == "true":
		case !slices.ContainsFunc(linked, func(p string) bool {
			return path == strings.TrimSuffix(p, "/") || strings.HasPrefix(path, strings.TrimSuffix(p, "/")+"/")
		}):
			bad = append(bad, goos+": "+path+" is not on the list of dependencies")
		case strings.Contains(path, "go-winio") && goos != "windows":
			bad = append(bad, goos+": "+path+" is for windows only")
		}
	}
	if len(lines) < 20 {
		return nil, fmt.Errorf("go list for %s gave only %d packages", goos, len(lines))
	}
	return bad, nil
}

// Who may import what. Paths are relative to the module.
var importers = map[string][]string{
	"net":                           {"internal/ipc"},
	"os/exec":                       {"internal/run", "internal/vault", "internal/client", "internal/install"},
	"github.com/Microsoft/go-winio": {"internal/ipc"},
}

// All that internal/ipc may use of package net: nothing but unix sockets.
var netNames = []string{"DialUnix", "ListenUnix", "UnixAddr", "UnixConn", "UnixListener", "Conn", "Listener", "Error", "ErrClosed"}

// System calls that make or use a socket, or that can be any call at all.
var rawSocket = regexp.MustCompile(`^(WSA)?(Socket|Socketpair|Connect|ConnectEx|Bind|Listen|Accept4?|Sendto|SendmsgN?|Sendmsg)$|^(Raw)?Syscall(6|9|N|NoError|No)?$|^SYS_(SOCKET|CONNECT|BIND|LISTEN)|^AF_(INET|PACKET|NETLINK)`)

var starters = regexp.MustCompile(`^(ForkExec|StartProcess|Exec|CreateProcess(AsUser)?)$`)

// scan reads every Go file that can end up in the program, for all systems.
func scan(root string) ([]string, error) {
	var bad []string
	files := 0
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			switch ext := filepath.Ext(path); {
			case d.IsDir() || strings.HasSuffix(path, "_test.go"):
				return nil
			case ext == ".s" || ext == ".c" || ext == ".h" || ext == ".syso":
				bad = append(bad, path+": only Go code can be checked")
				return nil
			case ext != ".go":
				return nil
			}
			files++
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			found, err := scanFile(filepath.ToSlash(rel), b)
			bad = append(bad, found...)
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	if files < 20 {
		return nil, fmt.Errorf("only %d files found", files)
	}
	return bad, nil
}

func scanFile(rel string, src []byte) ([]string, error) {
	set := token.NewFileSet()
	f, err := parser.ParseFile(set, rel, src, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	var bad []string
	report := func(n ast.Node, format string, v ...any) {
		bad = append(bad, fmt.Sprintf("%s: %s", set.Position(n.Pos()), fmt.Sprintf(format, v...)))
	}
	dir := rel[:strings.LastIndex(rel, "/")]
	within := func(dirs []string) bool {
		return slices.ContainsFunc(dirs, func(d string) bool { return dir == d || strings.HasPrefix(dir, d+"/") })
	}
	ipc, starter := within(importers["net"]), within(importers["os/exec"])

	names := map[string]string{} // local name to import path
	for _, i := range f.Imports {
		path, _ := strconv.Unquote(i.Path.Value)
		if banned.MatchString(path) || path == "C" {
			report(i, "imports %s", path)
		}
		if dirs, limited := importers[path]; limited && !within(dirs) {
			report(i, "only %s may import %s", strings.Join(dirs, ", "), path)
		}
		name := path[strings.LastIndex(path, "/")+1:]
		if i.Name != nil {
			name = i.Name.Name
		}
		if name == "." {
			report(i, "imports %s into its own names, which hides their use", path)
		}
		names[name] = path
	}
	for _, g := range f.Comments {
		for _, c := range g.List {
			if strings.HasPrefix(c.Text, "//go:linkname") || strings.HasPrefix(c.Text, "//go:cgo") {
				report(c, "%s", strings.Fields(c.Text)[0])
			}
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		s, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		x, ok := s.X.(*ast.Ident)
		if !ok {
			return true
		}
		switch path := names[x.Name]; path {
		case "net":
			if !slices.Contains(netNames, s.Sel.Name) {
				report(s, "uses net.%s", s.Sel.Name)
			}
		case "syscall", "golang.org/x/sys/unix", "golang.org/x/sys/windows":
			if rawSocket.MatchString(s.Sel.Name) && !ipc {
				report(s, "uses %s.%s", x.Name, s.Sel.Name)
			}
			if strings.HasPrefix(s.Sel.Name, "AF_INET") {
				report(s, "uses %s.%s", x.Name, s.Sel.Name)
			}
			if starters.MatchString(s.Sel.Name) && !starter {
				report(s, "starts a program with %s.%s", x.Name, s.Sel.Name)
			}
		case "os":
			if s.Sel.Name == "StartProcess" && !starter {
				report(s, "starts a program with os.StartProcess")
			}
		}
		return true
	})
	slices.Sort(bad)
	return slices.Compact(bad), nil
}

const root = "../.."

func TestLinked(t *testing.T) {
	for _, goos := range []string{"linux", "darwin", "windows"} {
		bad, err := checkLinked(root, goos, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range bad {
			t.Error(b)
		}
	}
}

func TestSource(t *testing.T) {
	bad, err := scan(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range bad {
		t.Error(b)
	}
}

// The checks above are worth something only if they find a mistake.
func TestLinkedFindsMistakes(t *testing.T) {
	abs, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, pkg := range []string{"net/http", "net/http/httptrace", "crypto/tls", "net/smtp", "log/syslog", "plugin", "expvar"} {
		src := filepath.Join(dir, "planted.go")
		os.WriteFile(src, []byte("package main\n\nimport _ \""+pkg+"\"\n"), 0o600)
		overlay := filepath.Join(dir, "overlay.json")
		b, _ := json.Marshal(map[string]any{"Replace": map[string]string{filepath.Join(abs, "cmd/ygg/planted.go"): src}})
		os.WriteFile(overlay, b, 0o600)
		bad, err := checkLinked(root, "linux", overlay)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(bad, "linux: "+pkg+" is linked in") {
			t.Errorf("%s was not noticed: %v", pkg, bad)
		}
	}
}

func TestSourceFindsMistakes(t *testing.T) {
	for _, c := range []struct{ file, src string }{
		{"internal/cli/x.go", `import "net"; var _ net.Conn`},
		{"internal/daemon/x.go", `import "net/http"; var _ = http.Get`},
		{"internal/ipc/x.go", `import "net"; var _, _ = net.Listen("tcp", ":80")`},
		{"internal/ipc/x.go", `import n "net"; var _, _ = n.Dial("tcp", "example.com:80")`},
		{"internal/ipc/x.go", `import "net"; var _ = net.ListenTCP`},
		{"internal/ipc/x.go", `import "net"; var _ = net.LookupHost`},
		{"internal/ipc/x.go", `import "net"; var _ net.Dialer`},
		{"internal/ipc/x.go", `import . "net"; var _ = DialUnix`},
		{"internal/ipc/x.go", `import "golang.org/x/sys/unix"; var _ = unix.AF_INET6`},
		{"internal/cli/x.go", `import "golang.org/x/sys/unix"; var _ = unix.Socket`},
		{"internal/cli/x.go", `import "syscall"; var _ = syscall.RawSyscall6`},
		{"internal/vault/keepassxc/x.go", `import "syscall"; var _ = syscall.Connect`},
		{"internal/ipcx/x.go", `import "net"; var _ net.Conn`},
		{"internal/daemon/x.go", `import "os/exec"; var _ = exec.Command`},
		{"internal/daemon/x.go", `import "os"; var _ = os.StartProcess`},
		{"cmd/ygg/x.go", `import "syscall"; var _ = syscall.ForkExec`},
		{"internal/cli/x.go", "import \"C\""},
		{"internal/cli/x.go", "import _ \"unsafe\"\n//go:linkname dial net.Dial\nfunc dial()"},
		{"internal/cli/x.go", `import "github.com/Microsoft/go-winio"; var _ = winio.DialPipe`},
	} {
		bad, err := scanFile(c.file, []byte("package x\n"+c.src))
		if err != nil {
			t.Errorf("%s: %v", c.src, err)
		} else if len(bad) == 0 {
			t.Errorf("not noticed in %s: %s", c.file, c.src)
		}
	}
	for _, c := range []struct{ file, src string }{
		{"internal/ipc/x.go", `import "net"; func f() (net.Conn, error) { return net.DialUnix("unix", nil, &net.UnixAddr{}) }`},
		{"internal/vault/child/x.go", `import "os/exec"; var _ = exec.Command`},
	} {
		if bad, err := scanFile(c.file, []byte("package x\n"+c.src)); err != nil || len(bad) > 0 {
			t.Errorf("allowed code is refused: %v %v", bad, err)
		}
	}
}
