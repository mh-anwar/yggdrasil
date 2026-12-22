package client

import (
	"os"
	"os/exec"
	"strings"

	"github.com/mh-anwar/yggdrasil/internal/paths"
)

// startDaemon runs this program again as the daemon, detached from us. If
// another one is quicker, ours ends by itself.
func startDaemon() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe = strings.TrimSuffix(exe, " (deleted)") // Linux, after an update of the file
	dir := paths.State()
	if err := paths.MakePrivate(dir); err != nil {
		return err
	}
	var last error
	for _, attr := range detached {
		cmd := exec.Command(exe, "daemon") // standard streams go to the null device
		cmd.Dir = dir
		cmd.Env = append(paths.Environment(), paths.Desktop()...)
		cmd.SysProcAttr = attr
		if last = cmd.Start(); last == nil {
			go cmd.Wait() // leaves no zombie if it ends before us
			return nil
		}
	}
	return last
}
