package program

import (
	"io/fs"
	"os"
	"strings"
)

// outside reports whether a program is not in one of the folders that only an
// administrator can write to. The access list itself is not read.
func outside(path string) bool {
	for _, name := range []string{"SystemRoot", "ProgramFiles", "ProgramFiles(x86)", "ProgramW6432"} {
		dir := strings.TrimSuffix(os.Getenv(name), `\`)
		if dir != "" && len(path) > len(dir) && strings.EqualFold(path[:len(dir)], dir) && path[len(dir)] == '\\' {
			return false
		}
	}
	return true
}

func ours(fs.FileInfo) bool { return false }
