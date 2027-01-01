package cli

import (
	"context"
	"io"
	"os"

	"golang.org/x/term"

	"github.com/mh-anwar/yggdrasil/internal/client"
	"github.com/mh-anwar/yggdrasil/internal/ipc"
	"github.com/mh-anwar/yggdrasil/internal/proto"
)

// surface is a private stdio transport for tools with their own pages. Send
// hello ourselves so the pipe can never select a more privileged role.
// Like the native host this runs until either pipe closes, then Main exits.
func surface(ctx context.Context, args []string) int {
	if len(args) != 3 || !proto.ValidSurface(args[0]) || !proto.ValidAgent(args[1]) || term.IsTerminal(int(os.Stdin.Fd())) || term.IsTerminal(int(os.Stdout.Fd())) {
		return exitUsage
	}
	hello, err := proto.Encode("", proto.Hello{
		Protocol: proto.Protocol, Role: proto.RoleSurface,
		Browser: args[0], Agent: args[1], Version: args[2],
	})
	if err != nil {
		return exitUsage
	}
	conn, err := client.DialRaw(ctx)
	if err != nil {
		return exitFailed
	}
	defer conn.Close()
	if ipc.WriteLine(conn, hello) != nil {
		return exitFailed
	}
	done := make(chan error, 2)
	copyPipe := func(dst io.Writer, src io.Reader) {
		_, err := io.Copy(dst, src)
		done <- err
	}
	go copyPipe(conn, os.Stdin)
	go copyPipe(os.Stdout, conn)
	select {
	case err := <-done:
		if err != nil {
			return exitFailed
		}
	case <-ctx.Done():
		return exitFailed
	}
	return 0
}
