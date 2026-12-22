//go:build unix

package ipc

import (
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
)

const keepassxcName = "org.keepassxc.KeePassXC.BrowserServer"

func keepassxcAddresses(folder string) []string {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	switch {
	case os.Getenv("YGG_HOME") != "":
		// A test must never reach the KeePassXC of whoever runs it, so there
		// is nothing to fall back on.
		if !filepath.IsAbs(dir) {
			return nil
		}
	case folder != "":
		return []string{filepath.Join(folder, keepassxcName)}
	case !filepath.IsAbs(dir):
		dir = "/run/user/" + strconv.Itoa(os.Getuid())
	}
	return []string{filepath.Join(dir, "app", "org.keepassxc.KeePassXC", keepassxcName), filepath.Join(dir, keepassxcName)}
}

// DialKeePassXC connects to the browser integration of the user's KeePassXC.
// folder is where its socket is; if it is empty, where Linux has it.
func DialKeePassXC(folder string) (net.Conn, error) {
	var err error = fs.ErrNotExist
	for _, addr := range keepassxcAddresses(folder) {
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
