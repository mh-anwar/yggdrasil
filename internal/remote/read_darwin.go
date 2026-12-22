package remote

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"

	"golang.org/x/sys/unix"
)

func read(pid int) (process, error) {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return process{}, err
	}
	p := process{parent: int(k.Eproc.Ppid)}
	// The number of arguments, the path of the program, zeros, the arguments.
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return p, nil // a process of somebody else, such as launchd
	}
	if len(b) < 4 {
		return process{}, errors.New("remote: cannot read the arguments")
	}
	n := int(binary.NativeEndian.Uint32(b))
	exe, rest, _ := bytes.Cut(b[4:], []byte{0})
	p.exe = string(exe)
	all := strings.Split(string(bytes.TrimLeft(rest, "\x00")), "\x00")
	p.args = all[:min(max(n, 0), len(all))]
	return p, nil
}
