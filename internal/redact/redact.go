// Package redact removes secrets from the output of commands, in the encodings
// they usually turn up in.
package redact

import (
	"bytes"
	"io"

	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/vault"
)

// Mark takes the place of a secret.
const Mark = "[redacted by yggdrasil]"

// TooShort reports whether a secret cannot be removed safely, because it would
// blank out ordinary text. White space around it does not count.
func TooShort(s vault.Secret) bool {
	return len(bytes.TrimSpace(s.Reveal())) < proto.MinSecret
}

type writer struct {
	dst     io.Writer
	starts  [256][]*pattern
	m       matcher
	buf     []byte
	covered int // so many bytes of buf belong to a mark already written
	err     error
}

// NewWriter passes everything on to dst without the secrets. An end that could
// be the beginning of a secret is held back until more comes, or until Close,
// which does not close dst. Secrets that overlap in the output become one mark.
func NewWriter(dst io.Writer, secrets ...vault.Secret) io.WriteCloser {
	w := &writer{dst: dst}
	for _, s := range secrets {
		for _, p := range patterns(string(s.Reveal())) {
			seen := [256]bool{}
			for _, b := range p.starts() {
				if !seen[b] {
					seen[b] = true
					w.starts[b] = append(w.starts[b], p)
				}
			}
		}
	}
	return w
}

func (w *writer) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	w.buf = append(w.buf, p...)
	if w.flush(false); w.err != nil {
		return 0, w.err
	}
	return len(p), nil
}

func (w *writer) Close() error {
	if w.err == nil {
		w.flush(true)
	}
	if w.err == nil || w.err == io.ErrClosedPipe {
		w.err = io.ErrClosedPipe
		return nil
	}
	return w.err
}

// flush writes out what is decided: everything before the first position
// where a match could begin that needs more text to tell.
func (w *writer) flush(last bool) {
	var out []byte
	i := 0
scan:
	for ; i < len(w.buf); i++ {
		longest := 0
		for _, p := range w.starts[w.buf[i]] {
			n, more := w.m.match(p, w.buf[i:])
			if more && !last {
				break scan
			}
			longest = max(longest, n)
		}
		if longest > 0 {
			if i >= w.covered {
				out = append(out, Mark...)
			}
			w.covered = max(w.covered, i+longest)
		}
		if i >= w.covered {
			out = append(out, w.buf[i])
		}
	}
	rest := copy(w.buf, w.buf[i:])
	clear(w.buf[rest:])
	w.buf = w.buf[:rest]
	w.covered = max(0, w.covered-i)
	if len(out) > 0 {
		_, w.err = w.dst.Write(out)
	}
}
