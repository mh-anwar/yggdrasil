//go:build unix

package ipc

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
)

const keepassxcName = "org.keepassxc.KeePassXC.BrowserServer"

func keepassxcAddresses() []string {
	if runtime.GOOS == "darwin" {
		// TMPDIR is the user's own temporary folder in every login session.
		return []string{filepath.Join(os.TempDir(), keepassxcName)}
	}
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if !filepath.IsAbs(dir) {
		dir = "/run/user/" + strconv.Itoa(os.Getuid())
	}
	return []string{filepath.Join(dir, "app", "org.keepassxc.KeePassXC", keepassxcName), filepath.Join(dir, keepassxcName)}
}

// DialKeePassXC connects to the browser integration of the user's KeePassXC.
func DialKeePassXC() (net.Conn, error) {
	var err error
	for _, addr := range keepassxcAddresses() {
		var c *net.UnixConn
		if c, err = net.DialUnix("unix", nil, &net.UnixAddr{Name: addr, Net: "unix"}); err != nil {
			continue
		}
		if err = checkPeer(c); err == nil {
			return c, nil
		}
		c.Close()
	}
	return nil, err
}
