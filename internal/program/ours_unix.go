//go:build unix

package program

import (
	"io/fs"
	"os"
	"slices"
	"syscall"
)

// outside is for Windows, where the access list is not read.
func outside(string) bool { return false }

// ours reports whether we may write there, or give ourselves the right to.
func ours(i fs.FileInfo) bool {
	st, ok := i.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	mode := i.Mode()
	if int(st.Uid) == os.Getuid() {
		return true
	}
	if mode.IsDir() && mode&fs.ModeSticky != 0 { // /tmp: only the owner of a file can replace it
		return false
	}
	groups, _ := os.Getgroups()
	return mode&0o002 != 0 || mode&0o020 != 0 && slices.Contains(groups, int(st.Gid))
}
