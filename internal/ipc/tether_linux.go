package ipc

import (
	"github.com/mh-anwar/yggdrasil/internal/paths"
	"io"
)

func DialTether() (io.ReadWriteCloser, error) {
	if !paths.TetherEnabled() {
		return nil, ErrNotOurs
	}
	return dialUnix(paths.TetherSocket())
}
