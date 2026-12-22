package program

import "io/fs"

// ours would need the access list. The user's own folders are the usual case,
// and those are not told apart here.
func ours(fs.FileInfo) bool { return false }
