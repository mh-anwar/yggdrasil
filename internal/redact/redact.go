// Package redact removes secrets from the output of commands, in the encodings
// they usually turn up in.
package redact

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/mh-anwar/yggdrasil/internal/vault"
)

// Mark takes the place of a secret.
const Mark = "[redacted by yggdrasil]"

const alnum = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

// percent encodes every byte that is not in keep.
func percent(s, keep, space, format string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case strings.IndexByte(alnum, c) >= 0 || strings.IndexByte(keep, c) >= 0:
			b.WriteByte(c)
		case c == ' ':
			b.WriteString(space)
		default:
			fmt.Fprintf(&b, format, c)
		}
	}
	return b.String()
}

// jsonString is the inside of a JSON string: as JSON.stringify writes it, and
// with more characters as \u escapes, as Go, Python and PHP do by default.
func jsonString(s, escape string, ascii bool) string {
	var b strings.Builder
	for i, w := 0, 0; i < len(s); i += w {
		var r rune
		r, w = utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && w == 1 {
			b.WriteByte(s[i])
			continue
		}
		if short := strings.IndexRune("\"\\\b\f\n\r\t", r); short >= 0 {
			b.WriteByte('\\')
			b.WriteByte(`"\bfnrt`[short])
			continue
		}
		switch {
		case r == '/' && strings.ContainsRune(escape, r):
			b.WriteString(`\/`)
		case r < 0x20 || strings.ContainsRune(escape, r) || ascii && r > 0x7e:
			for _, u := range utf16.Encode([]rune{r}) {
				fmt.Fprintf(&b, `\u%04x`, u)
			}
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func forms(secret []byte) []string {
	s := string(secret)
	out := []string{s, hex.EncodeToString(secret), strings.ToUpper(hex.EncodeToString(secret))}

	// encodeURIComponent, RFC 3986, the same leaving out "/", URLSearchParams
	for _, keep := range []string{"-_.!~*'()", "-_.~", "-_.~/", "-_.*"} {
		for _, space := range []string{"%20", "+"} {
			out = append(out, percent(s, keep, space, "%%%02X"), percent(s, keep, space, "%%%02x"))
		}
	}

	for _, escape := range []string{"", "/", "<>&\u2028\u2029"} {
		for _, ascii := range []bool{false, true} {
			one := jsonString(s, escape, ascii)
			out = append(out, one, jsonString(one, escape, ascii), jsonString(one, "", false))
		}
	}

	h := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
	out = append(out, h)
	for _, dq := range []string{"&quot;", "&#34;"} {
		q := strings.ReplaceAll(h, `"`, dq)
		out = append(out, q)
		for _, sq := range []string{"&#39;", "&#039;", "&#x27;", "&apos;"} {
			out = append(out, strings.ReplaceAll(q, "'", sq))
		}
	}

	// base64 of anything that contains the secret, such as "user:secret" in a
	// Basic header: the characters that depend on the secret alone, at each
	// offset. The whole encoding comes on top, for when nothing follows.
	for pad := range 3 {
		enc := base64.RawStdEncoding.EncodeToString(append(make([]byte, pad), secret...))
		from := 0
		if pad > 0 {
			from = pad + 1
		}
		for _, core := range []string{enc[from:max(from, (pad+len(secret))/3*4)], enc[from:]} {
			if len(core) >= 4 {
				out = append(out, core, strings.NewReplacer("+", "-", "/", "_").Replace(core))
			}
		}
	}
	return out
}

type writer struct {
	dst     io.Writer
	byFirst [256][]string // longest first
	longest int
	buf     []byte
	covered int // so many bytes of buf belong to a mark already written
	err     error
}

// NewWriter passes everything on to dst without the secrets. The last bytes
// are held back until Close, which does not close dst. Secrets that overlap
// in the output become one mark.
func NewWriter(dst io.Writer, secrets ...vault.Secret) io.WriteCloser {
	w := &writer{dst: dst, longest: 1}
	seen := map[string]bool{"": true}
	for _, s := range secrets {
		if len(s.Reveal()) == 0 {
			continue
		}
		for _, f := range forms(s.Reveal()) {
			if !seen[f] {
				seen[f] = true
				w.byFirst[f[0]] = append(w.byFirst[f[0]], f)
				w.longest = max(w.longest, len(f))
			}
		}
	}
	for _, fs := range w.byFirst {
		slices.SortFunc(fs, func(a, b string) int { return len(b) - len(a) })
	}
	return w
}

func (w *writer) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	w.buf = append(w.buf, p...)
	// A position is decided once the longest form would fit behind it.
	if w.flush(len(w.buf) - w.longest + 1); w.err != nil {
		return 0, w.err
	}
	return len(p), nil
}

func (w *writer) Close() error {
	if w.err == nil {
		w.flush(len(w.buf))
	}
	if w.err == nil {
		w.err = io.ErrClosedPipe
		return nil
	}
	if w.err == io.ErrClosedPipe {
		return nil
	}
	return w.err
}

// flush writes out the first n bytes of the buffer.
func (w *writer) flush(n int) {
	if n <= 0 {
		return
	}
	out := make([]byte, 0, n)
	for i := range n {
		for _, f := range w.byFirst[w.buf[i]] {
			if len(f) <= len(w.buf)-i && string(w.buf[i:i+len(f)]) == f {
				if i >= w.covered {
					out = append(out, Mark...)
				}
				w.covered = max(w.covered, i+len(f))
				break
			}
		}
		if i >= w.covered {
			out = append(out, w.buf[i])
		}
	}
	rest := copy(w.buf, w.buf[n:])
	clear(w.buf[rest:])
	w.buf = w.buf[:rest]
	w.covered = max(0, w.covered-n)
	if len(out) > 0 {
		_, w.err = w.dst.Write(out)
	}
}
