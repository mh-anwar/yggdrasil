// Package nativehost is the pipe between a browser and the daemon. It turns the
// browser's framing into lines and back and understands no message.
package nativehost

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/install"
	"github.com/mh-anwar/yggdrasil/internal/ipc"
	"github.com/mh-anwar/yggdrasil/internal/proto"
)

// Started reports whether these are the arguments a browser starts its host
// with. The browsers choose them; a host manifest cannot add any.
func Started(args []string) bool {
	if len(args) > 0 && strings.HasPrefix(args[0], "chrome-extension://") {
		return true
	}
	return len(args) == 2 && strings.HasSuffix(args[0], install.ManifestFile) && slices.Contains(install.IDs().Firefox, args[1])
}

// Run copies messages both ways until one side ends.
func Run(ctx context.Context, in io.Reader, out io.Writer, dial func(context.Context) (io.ReadWriteCloser, error)) error {
	daemon, err := dial(ctx)
	if err != nil {
		if line, e := proto.Encode("", proto.NewError(proto.DaemonUnavailable)); e == nil {
			writeFrame(out, line)
		}
		return err
	}
	defer daemon.Close()
	up, down := make(chan error, 1), make(chan error, 1)
	go func() { up <- toDaemon(daemon, bufio.NewReader(in)) }()
	go func() { down <- toBrowser(out, bufio.NewReader(daemon)) }()
	select {
	case err = <-up:
		if errors.Is(err, errDaemonGone) {
			// It may have said why before it closed, such as version_mismatch.
			select {
			case <-down:
			case <-time.After(time.Second):
			}
		}
	case err = <-down:
	}
	return err
}

var (
	errDaemonGone = errors.New("nativehost: the daemon closed the connection")
	errTooLong    = errors.New("nativehost: message over the limit")
)

func toDaemon(w io.Writer, r *bufio.Reader) error {
	for {
		var size [4]byte
		if _, err := io.ReadFull(r, size[:]); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		n := binary.NativeEndian.Uint32(size[:])
		if n > proto.MaxMessage {
			return errTooLong
		}
		msg := make([]byte, n)
		if _, err := io.ReadFull(r, msg); err != nil {
			return err
		}
		line, err := compact(msg)
		if err != nil {
			return err
		}
		if ipc.WriteLine(w, line) != nil {
			return errDaemonGone
		}
	}
}

func toBrowser(w io.Writer, r *bufio.Reader) error {
	for {
		line, err := ipc.ReadLine(r)
		if err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		if line, err = compact(line); err != nil {
			return err
		}
		if err := writeFrame(w, line); err != nil {
			return err
		}
	}
}

// compact makes sure that one message is one line of JSON.
func compact(b []byte) ([]byte, error) {
	var out bytes.Buffer
	if json.Compact(&out, b) != nil { // its error may quote the message
		return nil, errors.New("nativehost: not JSON")
	}
	return out.Bytes(), nil
}

func writeFrame(w io.Writer, msg []byte) error {
	frame := binary.NativeEndian.AppendUint32(make([]byte, 0, 4+len(msg)), uint32(len(msg)))
	_, err := w.Write(append(frame, msg...))
	return err
}
