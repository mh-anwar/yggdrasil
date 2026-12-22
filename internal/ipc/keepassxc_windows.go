package ipc

import (
	"context"
	"io/fs"
	"net"
	"os"
	"time"

	winio "github.com/Microsoft/go-winio"
)

// DialKeePassXC connects to the browser integration of the user's KeePassXC.
func DialKeePassXC(string) (net.Conn, error) {
	if os.Getenv("YGG_HOME") != "" {
		return nil, fs.ErrNotExist // a test must never reach the real one
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	return winio.DialPipeContext(ctx, `\\.\pipe\org.keepassxc.KeePassXC.BrowserServer_`+os.Getenv("USERNAME"))
}
