// Package policy holds the tests that keep Yggdrasil from talking to the
// network: docs/ARCHITECTURE.md section 10. They read the source and the list
// of everything that is linked into ygg, on all three systems.
package policy

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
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

// linked is every package outside the standard library that may be in ygg, one
// by one: other packages of the same modules do reach the network.
var linked = strings.Fields(`
	github.com/boombuler/barcode
	github.com/boombuler/barcode/utils
	github.com/boombuler/barcode/qr
	github.com/pquerna/otp
	github.com/pquerna/otp/internal
	github.com/pquerna/otp/hotp
	github.com/pquerna/otp/totp
	github.com/tobischo/argon2
	github.com/tobischo/gokeepasslib/v3
	github.com/tobischo/gokeepasslib/v3/crypto
	github.com/tobischo/gokeepasslib/v3/wrappers
	golang.org/x/crypto/chacha20
	golang.org/x/crypto/twofish
	github.com/makiuchi-d/gozxing
	github.com/makiuchi-d/gozxing/common
	github.com/makiuchi-d/gozxing/common/reedsolomon
	github.com/makiuchi-d/gozxing/common/util
	github.com/makiuchi-d/gozxing/qrcode
	github.com/makiuchi-d/gozxing/qrcode/decoder
	github.com/makiuchi-d/gozxing/qrcode/detector
	github.com/makiuchi-d/gozxing/qrcode/encoder
	golang.org/x/crypto/blake2b
	golang.org/x/crypto/curve25519
	golang.org/x/crypto/internal/alias
	golang.org/x/crypto/internal/poly1305
	golang.org/x/crypto/nacl/box
	golang.org/x/crypto/nacl/secretbox
	golang.org/x/crypto/salsa20/salsa
	golang.org/x/sys/cpu
	golang.org/x/term
	golang.org/x/text/encoding
	golang.org/x/text/encoding/charmap
	golang.org/x/text/encoding/ianaindex
	golang.org/x/text/encoding/internal
	golang.org/x/text/encoding/internal/identifier
	golang.org/x/text/encoding/japanese
	golang.org/x/text/encoding/korean
	golang.org/x/text/encoding/simplifiedchinese
	golang.org/x/text/encoding/traditionalchinese
	golang.org/x/text/encoding/unicode
	golang.org/x/text/internal/utf8internal
	golang.org/x/text/runes
	golang.org/x/text/transform
	golang.org/x/text/unicode/norm
	golang.org/x/xerrors
	golang.org/x/xerrors/internal
`)

var linkedOnly = map[string][]string{
	"linux":  {"golang.org/x/sys/unix", "github.com/ebitengine/purego", "github.com/ebitengine/purego/internal/fakecgo", "github.com/ebitengine/purego/internal/strings"},
	"darwin": {"golang.org/x/sys/unix"},
	"windows": {
		"golang.org/x/sys/windows", "golang.org/x/sys/windows/registry",
		"github.com/Microsoft/go-winio", "github.com/Microsoft/go-winio/internal/fs", "github.com/Microsoft/go-winio/internal/socket",
		"github.com/Microsoft/go-winio/internal/stringbuffer", "github.com/Microsoft/go-winio/pkg/guid",
	},
}

// netUsers import net for its types and errors only.
var netUsers = []string{"github.com/Microsoft/go-winio", "github.com/Microsoft/go-winio/internal/socket", "golang.org/x/sys/windows"}

// banned are the parts of the standard library that reach the network, open
// ports, write to a log service or load code.
var banned = regexp.MustCompile(`^(net/(http|smtp|rpc|textproto|mail)(/.*)?|crypto/tls|log/syslog|expvar|plugin)$`)

// checkLinked looks at the packages of the program for one system. overlay is
// an optional go build -overlay file, with which the test plants a mistake.
func checkLinked(root, goos, overlay string) ([]string, error) {
	args := []string{"list", "-deps", "-f", `{{.ImportPath}} {{.Standard}} {{join .Imports ","}}`}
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
		f := strings.Split(l, " ")
		path, standard, imports := f[0], f[1] == "true", strings.Split(f[2], ",")
		switch {
		case strings.HasPrefix(path, module):
		case standard && banned.MatchString(path):
			bad = append(bad, goos+": "+path+" is linked in")
		case !standard && !slices.Contains(linked, path) && !slices.Contains(linkedOnly[goos], path):
			bad = append(bad, goos+": "+path+" is not on the list of dependencies")
		case !slices.Contains(netUsers, path) && slices.Contains(imports, "net"), !standard && slices.Contains(imports, "os/exec"):
			bad = append(bad, goos+": "+path+" imports net or os/exec")
		}
	}
	if len(lines) < 20 {
		return nil, fmt.Errorf("go list for %s gave only %d packages", goos, len(lines))
	}
	return bad, nil
}

// Who may import what. Paths are relative to the module, and cover what is
// below them.
var importers = map[string][]string{
	"github.com/ebitengine/purego":  {"internal/window"},
	"net":                           {"internal/ipc"},
	"github.com/Microsoft/go-winio": {"internal/ipc"},
	"os/exec":                       {"internal/run", "internal/program", "internal/vault/child", "internal/client", "internal/install", "internal/notify"},
	module + "internal/run":         {"internal/cli", "internal/mcpserver"},
	module + "internal/vault/child": {"internal/vault", "internal/judge"},
	"unsafe":                        {"internal/remote"}, // and there only in read_windows.go
}

// All that may be used of the packages with which one could open a socket or
// start a program in another way. Whoever needs a new name has to add it here
// and can see what for.
var allowedNames = map[string][]string{
	"github.com/ebitengine/purego": strings.Fields("Dlopen RTLD_NOW RTLD_LOCAL NewCallback RegisterLibFunc"),
	// Nothing but unix sockets.
	"net":     strings.Fields(`DialUnix ListenUnix UnixAddr UnixConn UnixListener Conn Listener Error ErrClosed`),
	"os/exec": strings.Fields(`Command CommandContext Cmd ExitError LookPath ErrNotFound ErrWaitDelay`),
	"syscall": strings.Fields(`Kill SIGKILL SIGTERM Stat_t SysProcAttr WaitStatus`),
	"golang.org/x/sys/unix": strings.Fields(`Renameat2 AT_FDCWD RENAME_EXCHANGE Flock LOCK_EX LOCK_NB EWOULDBLOCK
		GetsockoptUcred GetsockoptXucred SOL_SOCKET SO_PEERCRED SOL_LOCAL LOCAL_PEERCRED
		Getpgrp IoctlGetInt IoctlSetPointerInt TIOCGPGRP TIOCSPGRP Kill SIGCHLD SIGCONT SIGKILL SIGTSTP SIGTTOU
		Waitid Siginfo P_PID WNOHANG WSTOPPED SysctlKinfoProc SysctlRaw GetsockoptInt LOCAL_PEERPID
		IoctlSetInt TCFLSH TCIFLUSH TIOCFLUSH
		Prctl PR_SET_DUMPABLE PtraceDenyAttach Getrlimit Setrlimit Rlimit RLIMIT_CORE`),
	"golang.org/x/sys/windows": strings.Fields(`Handle CloseHandle SID GetCurrentProcessToken GetSecurityInfo SE_KERNEL_OBJECT OWNER_SECURITY_INFORMATION
		LockFileEx LOCKFILE_EXCLUSIVE_LOCK LOCKFILE_FAIL_IMMEDIATELY Overlapped ERROR_IO_PENDING ERROR_LOCK_VIOLATION
		CREATE_BREAKAWAY_FROM_JOB CREATE_NEW_PROCESS_GROUP CREATE_NO_WINDOW DETACHED_PROCESS
		OpenProcess PROCESS_SET_QUOTA PROCESS_TERMINATE CreateJobObject AssignProcessToJobObject TerminateJobObject
		PROCESS_QUERY_LIMITED_INFORMATION NtQueryInformationProcess ProcessCommandLineInformation NTUnicodeString DecomposeCommandLine
		CreateToolhelp32Snapshot TH32CS_SNAPPROCESS ProcessEntry32 Process32First Process32Next UTF16ToString GetNamedPipeClientProcessId
		FlushConsoleInputBuffer GetConsoleMode SetConsoleMode ENABLE_PROCESSED_OUTPUT ENABLE_VIRTUAL_TERMINAL_PROCESSING`),
	"unsafe":                        strings.Fields(`Pointer Sizeof`),
	"github.com/Microsoft/go-winio": strings.Fields(`DialPipeContext ListenPipe PipeConfig`),
}

// The calls that start a program or open a pipe, word for word by file. No
// other call, and no other use of these names, is possible.
var calls = map[string][]string{
	"internal/run/run.go":           {`exec.CommandContext(limited, s.Program, s.Argv[1:]...)`},
	"internal/vault/child/child.go": {`exec.CommandContext(ctx, program, args...)`},
	"internal/judge/judge.go": { // the only way to the network: a program of the user's, and only after ygg auto on
		`child.Run(ctx, command, args, environment(command), in)`,
		`child.Run(ctx, command, []string{"auth", "status", "--json"}, environment(command), nil)`,
	},
	"internal/notify/notify_linux.go": {`exec.CommandContext(ctx, send, args...)`, `exec.Command(argv[0], argv[1:]...)`},
	"internal/client/start.go":        {`exec.Command(exe, "daemon")`},
	"internal/install/system.go":      {`exec.CommandContext(ctx, name, args...)`},
	"internal/install/agents.go": {
		`s.Command(ctx, at(agent, home), exe, "mcp", "list", "--json")`,
		`s.Command(ctx, at(agent, home), exe, removeArgs(agent)...)`,
		`s.Command(ctx, at(agent, home), exe, addArgs(agent, env, want)...)`,
		`s.Command(ctx, at(a.Name, a.Home), exe, removeArgs(a.Name)...)`,
	},
	"internal/cli/use.go":                       {`run.Run(ctx, run.Spec{Program: path, Argv: argv, Stdin: os.Stdin, Secrets: secrets}, os.Stdout, os.Stderr)`},
	"internal/mcpserver/tools.go":               {`run.Run(ctx, run.Spec{ Program: path, Argv: q.Argv, Dir: q.Cwd, Stdin: io.Reader(strings.NewReader(q.Stdin)), Secrets: secrets, Timeout: time.Duration(timeout) * time.Second, }, &stdout, &stderr)`},
	"internal/vault/keepassxc/folder_darwin.go": {`child.Run(ctx, "/usr/bin/getconf", []string{"DARWIN_USER_TEMP_DIR"}, nil, nil)`},
	"internal/vault/bitwarden/bitwarden.go":     {`child.Run(ctx, p.command, append(args, "--nointeraction"), extra, []byte(stdin))`},
	"internal/vault/onepassword/onepassword.go": {`child.Run(ctx, p.command, args, []string{"OP_SERVICE_ACCOUNT_TOKEN=" + token, "OP_BIOMETRIC_UNLOCK_ENABLED=false"}, nil)`},
	"internal/ipc/ipc_windows.go":               {`winio.DialPipeContext(ctx, address(sid))`},
	"internal/ipc/keepassxc_windows.go":         {"winio.DialPipeContext(ctx, `\\\\.\\pipe\\org.keepassxc.KeePassXC.BrowserServer_`+os.Getenv(\"USERNAME\"))"},
}

// guarded reports whether a use of x.name has to be one of those calls.
func guarded(path, name string) bool {
	switch path {
	case "os/exec":
		return name == "Command" || name == "CommandContext"
	case module + "internal/run", module + "internal/vault/child":
		return name == "Run"
	case "github.com/Microsoft/go-winio":
		return name == "DialPipeContext"
	}
	return false
}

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

	names := map[string]string{} // local name to import path
	for _, i := range f.Imports {
		path, _ := strconv.Unquote(i.Path.Value)
		if banned.MatchString(path) || path == "C" {
			report(i, "imports %s", path)
		}
		if dirs, limited := importers[path]; limited && !within(dirs) {
			report(i, "only %s may import %s", strings.Join(dirs, ", "), path)
		}
		if path == "unsafe" && rel != "internal/remote/read_windows.go" {
			report(i, "imports unsafe")
		}
		name := path[strings.LastIndex(path, "/")+1:]
		if i.Name != nil {
			name = i.Name.Name
		}
		if name == "." {
			report(i, "imports %s into its own names, which hides their use", path)
		}
		if i.Name == nil && path == "github.com/Microsoft/go-winio" {
			name = "winio"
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
	fine := map[ast.Node]bool{} // the names in allowed calls, and types behind a *
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			var b strings.Builder
			printer.Fprint(&b, set, n)
			if slices.Contains(calls[rel], strings.Join(strings.Fields(b.String()), " ")) {
				fine[n.Fun] = true
			}
			if s, ok := n.Fun.(*ast.SelectorExpr); ok && s.Sel.Name == "Command" && !fine[s] {
				report(n, "calls Command in a way that is not listed") // exec's or that of install.System
			}
			if id, ok := n.Fun.(*ast.Ident); ok && id.Name == "command" && dir == "internal/install" {
				report(n, "calls command itself instead of System.Command")
			}
		case *ast.StarExpr:
			fine[n.X] = true
		case *ast.AssignStmt:
			for _, l := range n.Lhs {
				if x, ok := l.(*ast.IndexExpr); ok {
					l = x.X
				}
				if s, ok := l.(*ast.SelectorExpr); ok && (s.Sel.Name == "Path" || s.Sel.Name == "Args") && within(importers["os/exec"]) {
					report(n, "changes which program is started")
				}
			}
		case *ast.BasicLit:
			// Windows takes such a path to another computer.
			if v, err := strconv.Unquote(n.Value); err == nil && len(v) > 2 && (strings.HasPrefix(v, `\\`) || strings.HasPrefix(v, "//")) && !strings.HasPrefix(v, `\\.\pipe\`) {
				report(n, "holds the address of another computer")
			}
		case *ast.SelectorExpr:
			path := ""
			if x, ok := n.X.(*ast.Ident); ok {
				path = names[x.Name]
			}
			name := n.Sel.Name
			if list, limited := allowedNames[path]; limited && !slices.Contains(list, name) {
				report(n, "uses %s of %s", name, path)
			}
			if guarded(path, name) && !fine[n] {
				report(n, "uses %s of %s in a way that is not listed", name, path)
			}
			if path == "os/exec" && name == "Cmd" && !fine[n] {
				report(n, "makes an exec.Cmd by hand")
			}
			if path == "os" && name == "StartProcess" {
				report(n, "starts a program with os.StartProcess")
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
	for _, pkg := range []string{"golang.org/x/crypto/ssh", "net/http", "net/http/httptrace", "crypto/tls", "net/smtp", "log/syslog", "plugin", "expvar"} {
		src := filepath.Join(dir, "planted.go")
		os.WriteFile(src, []byte("package main\n\nimport _ \""+pkg+"\"\n"), 0o600)
		overlay := filepath.Join(dir, "overlay.json")
		b, _ := json.Marshal(map[string]any{"Replace": map[string]string{filepath.Join(abs, "cmd/ygg/planted.go"): src}})
		os.WriteFile(overlay, b, 0o600)
		bad, err := checkLinked(root, "linux", overlay)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(bad, func(b string) bool { return strings.HasPrefix(b, "linux: "+pkg+" is ") }) {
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
		{"internal/cli/x.go", `import "golang.org/x/sys/unix"; var _ unix.SockaddrInet4`},
		{"internal/ipc/x.go", `import "golang.org/x/sys/unix"; var _, _ = unix.Socket(2, 1, 0)`},
		{"internal/ipc/x.go", `import "syscall"; var _ = syscall.SockaddrInet4{}`},
		{"internal/ipc/x_windows.go", `import "github.com/Microsoft/go-winio"; var _ = winio.DialPipe`},
		{"internal/ipc/ipc_windows.go", "import \"github.com/Microsoft/go-winio\"; var _ = winio.DialPipeContext(ctx, name)"},
		{"internal/ipc/ipc_windows.go", "const name = `\\\\server\\pipe\\x`"},
		{"internal/ipc/ipc_windows.go", "import \"os\"; var _ = os.Open(\"//server/share\")"},
		{"internal/cli/x_windows.go", `import "golang.org/x/sys/windows"; var _ = windows.NewLazySystemDLL("ws2_32.dll")`},
		{"internal/cli/x_windows.go", `import "golang.org/x/sys/windows"; var _ = windows.LoadLibrary`},
		{"internal/cli/x_windows.go", `import "syscall"; var _ = syscall.LoadLibrary`},
		{"internal/ipc/x_windows.go", `import w "golang.org/x/sys/windows"; var _ = w.DnsQuery`},
		{"internal/ipc/x_windows.go", `import "golang.org/x/sys/windows"; var _ = windows.GetAddrInfoW`},
		{"internal/run/run.go", `import "os/exec"; var _ = exec.Command("curl", "https://example.com")`},
		{"internal/run/other.go", `import "os/exec"; var _ = exec.CommandContext(limited, s.Program, s.Argv[1:]...)`},
		{"internal/run/run.go", `import "os/exec"; var _ = &exec.Cmd{Path: "/usr/bin/curl"}`},
		{"internal/run/run.go", `import "os/exec"; var start = exec.Command`},
		{"internal/run/run.go", `func f() { cmd.Path = "/usr/bin/curl" }`},
		{"internal/daemon/x.go", `import "github.com/mh-anwar/yggdrasil/internal/run"; var _ = run.Run`},
		{"internal/cli/use.go", `import "github.com/mh-anwar/yggdrasil/internal/run"; var _, _ = run.Run(ctx, run.Spec{Argv: []string{"curl"}}, nil, nil)`},
		{"internal/daemon/x.go", `import "github.com/mh-anwar/yggdrasil/internal/vault/child"; var _ = child.Run`},
		{"internal/vault/bitwarden/bitwarden.go", `import "github.com/mh-anwar/yggdrasil/internal/vault/child"; var _, _ = child.Run(ctx, "curl", nil, nil, nil)`},
		{"internal/cli/setup.go", `var _, _ = s.Command(ctx, nil, "curl")`},
		{"internal/install/agents.go", `var _, _ = command(ctx, nil, "curl")`},
		{"internal/cli/x.go", `import "unsafe"; var _ unsafe.Pointer`},
		{"internal/remote/x.go", `import "unsafe"; var _ unsafe.Pointer`},
		{"internal/remote/read_windows.go", `import "unsafe"; var _ = unsafe.String`},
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
		{"internal/client/start.go", `import "os/exec"; var _ = exec.Command(exe,
			"daemon")`},
		{"internal/run/x.go", `import "os/exec"; func f(c *exec.Cmd) {}`},
	} {
		if bad, err := scanFile(c.file, []byte("package x\n"+c.src)); err != nil || len(bad) > 0 {
			t.Errorf("allowed code is refused: %v %v", bad, err)
		}
	}
}
