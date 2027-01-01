package kdbx

import (
	"bytes"
	"errors"

	"golang.org/x/sys/unix"
)

// An editor can replace the file between our last read and the rename.
// Exchange both names atomically so the exact file displaced is still ours
// to check. Never unlink a competing edit, even if both editors raced.
func replace(tmp, path string, expected []byte) (removeTemp bool, err error) {
	if unix.Renameat2(unix.AT_FDCWD, tmp, unix.AT_FDCWD, path, unix.RENAME_EXCHANGE) != nil {
		return true, ErrSave
	}
	b, e := read(tmp)
	if e != nil || !bytes.Equal(b, expected) {
		return false, errors.New("Concurrent save. Both files were kept. Lock and check the hidden .ygg-*.kdbx file in this folder.")
	}
	return true, nil
}
