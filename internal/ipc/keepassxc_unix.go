//go:build unix

package ipc

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
)

const keepassxcName = "org.keepassxc.KeePassXC.BrowserServer"

func keepassxcAddresses(folder string) []string {
	if folder != "" {
		return []string{filepath.Join(folder, keepassxcName)}
	}
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if !filepath.IsAbs(dir) {
		dir = "/run/user/" + strconv.Itoa(os.Getuid())
	}
	return []string{filepath.Join(dir, "app", "org.keepassxc.KeePassXC", keepassxcName), filepath.Join(dir, keepassxcName)}
}

// DialKeePassXC connects to the browser integration of the user's KeePassXC.
// folder is where its socket is; if it is empty, where Linux has it.
func DialKeePassXC(folder string) (net.Conn, error) {
	var err error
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
