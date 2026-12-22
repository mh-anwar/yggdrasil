package remote

import (
	"bytes"
	"errors"
	"os"
	"strconv"
	"strings"
)

func read(pid int) (process, error) {
	dir := "/proc/" + strconv.Itoa(pid) + "/"
	stat, err := os.ReadFile(dir + "stat")
	if err != nil {
		return process{}, err
	}
	// "pid (name) state parent ...", and the name may hold anything.
	f := strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))
	if len(f) < 2 {
		return process{}, errors.New("remote: cannot read the parent")
	}
	var p process
	if p.parent, err = strconv.Atoi(f[1]); err != nil {
		return process{}, err
	}
	p.exe, _ = os.Readlink(dir + "exe") // not of another ygg, which hides it
	p.args = list(dir + "cmdline")
	p.env = list(dir + "environ")
	return p, nil
}

func list(file string) []string {
	b, _ := os.ReadFile(file)
	if len(b) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
}
