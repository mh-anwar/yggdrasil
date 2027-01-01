//go:build !linux

package ipc

import "io"

func DialTether() (io.ReadWriteCloser, error) { return nil, ErrNotOurs }
