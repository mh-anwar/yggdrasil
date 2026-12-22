// Package ipc is the socket between the daemon and everything else, and its
// framing: one JSON object per line. It is the only package that imports net,
// and it knows no other addresses than the user's own socket or pipe.
package ipc

import (
	"bufio"
	"errors"
	"io"

	"github.com/mh-anwar/yggdrasil/internal/proto"
)

var (
	// ErrInUse means another daemon holds the lock.
	ErrInUse = errors.New("ipc: another daemon is running")
	// ErrNotOurs means the socket or its folder could belong to another user.
	// Starting a daemon does not help then.
	ErrNotOurs = errors.New("ipc: the socket is not ours")
)

// ReadLine reads one message without its line end. A longer one than
// proto.MaxMessage gives proto.ErrMalformed; the connection is of no use then.
func ReadLine(r *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		part, err := r.ReadSlice('\n')
		if err == nil {
			part = part[:len(part)-1]
		}
		if len(line)+len(part) > proto.MaxMessage {
			return nil, proto.ErrMalformed
		}
		line = append(line, part...)
		if err == nil {
			return line, nil
		}
		if err == io.EOF && len(line) > 0 {
			return nil, io.ErrUnexpectedEOF
		}
		if err != bufio.ErrBufferFull {
			return nil, err
		}
	}
}

// WriteLine writes one message and its line end in one call.
func WriteLine(w io.Writer, line []byte) error {
	b := make([]byte, len(line)+1)
	copy(b, line)
	b[len(line)] = '\n'
	_, err := w.Write(b)
	clear(b) // it may have held a secret
	return err
}
