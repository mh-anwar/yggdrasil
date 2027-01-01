package notify

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/paths"
)

// The terminals that can be asked to run a command, and how. The first is the
// one the user has chosen on Debian and Ubuntu.
var terminals = [][]string{
	{"/usr/bin/x-terminal-emulator", "-e"}, {"/usr/bin/gnome-terminal", "--"}, {"/usr/bin/konsole", "-e"},
	{"/usr/bin/xfce4-terminal", "-x"}, {"/usr/bin/kitty"}, {"/usr/bin/alacritty", "-e"}, {"/usr/bin/foot"}, {"/usr/bin/xterm", "-e"},
}

func terminal() []string {
	for _, t := range terminals {
		if _, err := os.Stat(t[0]); err == nil {
			return t
		}
	}
	return nil
}

func question(ctx context.Context, title, text, program string, terminalOnly bool) {
	args := []string{"--app-name=Yggdrasil", "--print-id"}
	if end, ok := ctx.Deadline(); ok {
		args = append(args, "--expire-time="+strconv.FormatInt(time.Until(end).Milliseconds(), 10))
	}
	var term []string
	if !terminalOnly {
		args = append(args, "--action=answer=Open Yggdrasil")
	} else if term = terminal(); term != nil {
		args = append(args, "--action=answer=Answer")
	}
	id, pressed := show(ctx, append(args, "--", title, text))
	if pressed && ctx.Err() == nil {
		if !terminalOnly {
			open([]string{program, "open"})
		} else if term != nil {
			open(append(append([]string{}, term...), program, "approve"))
		}
	}
	if ctx.Err() != nil && id != "" { // answered elsewhere, or too late: do not leave it there
		ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer stop()
		show(ctx, []string{"--app-name=Yggdrasil", "--replace-id=" + id, "--expire-time=1500", "--", title, "This question is closed."})
	}
}

// show returns the number of the notification, and whether its button was
// pressed.
func show(ctx context.Context, args []string) (id string, pressed bool) {
	send := "/usr/bin/notify-send"
	if _, err := os.Stat(send); os.IsNotExist(err) {
		send = "/run/current-system/sw/bin/notify-send"
	}
	cmd := exec.CommandContext(ctx, send, args...)
	cmd.Env = append(paths.Environment(), paths.Desktop()...)
	cmd.WaitDelay = time.Second
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return "", false
	}
	lines := bufio.NewScanner(out)
	for lines.Scan() {
		switch l := strings.TrimSpace(lines.Text()); {
		case l == "answer":
			pressed = true
		case l != "" && strings.Trim(l, "0123456789") == "":
			id = l
		}
	}
	cmd.Wait()
	return id, pressed
}

func open(argv []string) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = append(paths.Environment(), paths.Desktop()...)
	if cmd.Start() == nil {
		go cmd.Wait()
	}
}
