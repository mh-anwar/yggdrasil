//go:build !linux

package kdbx

import "os"

func replace(tmp, path string, _ []byte) (bool, error) {
	if os.Rename(tmp, path) != nil {
		return true, ErrSave
	}
	return true, nil
}
