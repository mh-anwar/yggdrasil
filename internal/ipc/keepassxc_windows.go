package ipc

import (
	"context"
	"net"
	"os"
	"time"

	winio "github.com/Microsoft/go-winio"
)

// DialKeePassXC connects to the browser integration of the user's KeePassXC.
func DialKeePassXC(string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	return winio.DialPipeContext(ctx, `\\.\pipe\org.keepassxc.KeePassXC.BrowserServer_`+os.Getenv("USERNAME"))
}
