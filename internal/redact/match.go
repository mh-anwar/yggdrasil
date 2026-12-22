package redact

import (
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mh-anwar/yggdrasil/internal/proto"
)

// A pattern is something to find: a secret as text, or its hex, base64
// or base32 digits. It is matched unit by unit, and every unit accepts all the ways in
// which encoders write that character. So it does not matter which characters
// an encoder leaves alone, or how deeply JSON is nested in JSON.
type pattern struct {
	kind  kind
	units []unit
	min   int // so many units make a match; the rest belongs to it if it is there
}

type kind int

const (
	text kind = iota
	hexDigits
	base64Digits
	base32Digits
)

type unit struct {
	r rune   // -1 for a byte that is not UTF-8
	b []byte // the same as bytes
}

func newPattern(k kind, s string, min int) *pattern {
	p := &pattern{kind: k}
	for i, w := 0, 0; i < len(s); i += w {
		var r rune
		if r, w = utf8.DecodeRuneInString(s[i:]); r == utf8.RuneError && w == 1 {
			r = -1
		}
		p.units = append(p.units, unit{r, []byte(s[i : i+w])})
	}
	if p.min = len(p.units); min > 0 {
		p.min = min
	}
	return p
}

// lineBytes is how long a line of a secret must be to count on its own.
const lineBytes = 8

// patterns returns everything to look for because of one secret.
func patterns(secret string) []*pattern {
	secret = strings.ReplaceAll(strings.TrimSpace(secret), "\r\n", "\n")
	secret = strings.ReplaceAll(secret, "\r", "\n")
	if secret == "" {
		return nil
	}
	parts := []string{secret, strings.Join(strings.Fields(secret), " ")}
	if strings.Contains(secret, `\`) {
		parts = append(parts, strings.TrimSpace(echoed(secret)))
	}
	if lines := strings.Split(secret, "\n"); len(lines) > 1 {
		for _, l := range lines {
			if l = strings.TrimSpace(l); len(l) >= lineBytes {
				parts = append(parts, l)
			}
		}
	}
	var out []*pattern
	seen := map[string]bool{}
	for _, s := range parts {
		if len(s) < proto.MinSecret || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, newPattern(text, s, 0), newPattern(text, reversed(s), 0))
		out = append(out, encoded(s)...)
		if strings.Contains(s, "\n") {
			out = append(out, encoded(strings.ReplaceAll(s, "\n", "\r\n"))...)
		}
	}
	return out
}

// echoed is what the echo of some shells makes of backslashes, among them the
// sh of Debian.
func echoed(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		if at := strings.IndexByte(`abfnrtv\`, s[i]); at >= 0 {
			b.WriteByte("\a\b\f\n\r\t\v\\"[at])
			continue
		}
		if s[i] == 'c' {
			break // the end of the output
		}
		if s[i] == '0' {
			v, n := 0, 1
			for ; n <= 3 && i+n < len(s) && '0' <= s[i+n] && s[i+n] <= '7'; n++ {
				v = v*8 + int(s[i+n]-'0')
			}
			b.WriteByte(byte(v))
			i += n - 1
			continue
		}
		b.WriteString(s[i-1 : i+1])
	}
	return b.String()
}

func reversed(s string) string {
	r := []rune(s)
	slices.Reverse(r)
	return string(r)
}

// encoded returns hex, and base64 and base32 of anything that contains s, such as
// "user:secret" in a Basic header: the characters that depend on s alone at
// each offset, and those after them for when nothing follows.
func encoded(s string) []*pattern {
	out := []*pattern{newPattern(hexDigits, hex.EncodeToString([]byte(s)), 0)}
	for pad := range 3 {
		enc := base64.RawStdEncoding.EncodeToString(append(make([]byte, pad), s...))
		from := 0
		if pad > 0 {
			from = pad + 1
		}
		core := (pad+len(s))/3*4 - from
		if core < 4 {
			core = len(enc) - from
		}
		if core >= 4 {
			out = append(out, newPattern(base64Digits, enc[from:], core))
		}
	}
	// Base32 has five offsets: 5 bytes are 8 digits.
	for pad := range 5 {
		enc := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(append(make([]byte, pad), s...))
		from := (8*pad + 4) / 5
		if core := 8*(pad+len(s))/5 - from; core >= 4 {
			out = append(out, newPattern(base32Digits, enc[from:], core))
		}
	}
	return out
}

// starts returns the bytes that a match can begin with.
func (p *pattern) starts() []byte {
	u := p.units[0]
	switch p.kind {
	case hexDigits, base32Digits:
		return []byte{lower(u.b[0]), byte(unicode.ToUpper(u.r))}
	case base64Digits:
		switch u.r {
		case '+':
			return []byte("+-%")
		case '/':
			return []byte(`/_%\`)
		}
		return u.b
	}
	return append([]byte(`%&\`), u.b[0])
}

// matcher runs patterns. It keeps its buffers.
type matcher struct {
	t         []byte
	more      bool // the text ended where a match could still go on
	cur, next []int
}

// match reports how long the longest match at the beginning of t is, and
// whether more text could make one, or a longer one.
func (m *matcher) match(p *pattern, t []byte) (n int, more bool) {
	m.t, m.more, m.cur = t, false, append(m.cur[:0], 0)
	for i, u := range p.units {
		m.next = m.next[:0]
		for _, at := range m.cur {
			if i > 0 && p.kind != text {
				at = m.skipBreak(p.kind, at)
			}
			if at >= len(t) {
				m.more = true
				continue
			}
			switch p.kind {
			case text:
				m.char(u, at)
			case hexDigits, base32Digits:
				if lower(t[at]) == lower(u.b[0]) {
					m.reach(at + 1)
				}
			case base64Digits:
				m.digit64(u, at)
			}
		}
		m.cur, m.next = m.next, m.cur
		if len(m.cur) == 0 {
			break
		}
		if i+1 >= p.min {
			for _, at := range m.cur {
				n = max(n, at)
			}
		}
	}
	return n, m.more
}

// reach adds a position up to which the text matches.
func (m *matcher) reach(at int) {
	for _, have := range m.next {
		if have == at {
			return
		}
	}
	m.next = append(m.next, at)
}

// at returns a byte, or 0 at the end, where a match might go on.
func (m *matcher) at(i int) byte {
	if i >= len(m.t) {
		m.more = true
		return 0
	}
	return m.t[i]
}

func (m *matcher) has(i int, s string) bool {
	rest := m.t[min(i, len(m.t)):]
	if len(rest) < len(s) {
		m.more = m.more || strings.HasPrefix(s, string(rest))
		return false
	}
	return string(rest[:len(s)]) == s
}

// maxSlashes is enough for five levels of escaping.
const maxSlashes = 32

func (m *matcher) slashes(i int) (n int) {
	for n < maxSlashes && m.at(i+n) == '\\' {
		n++
	}
	return n
}

// skipBreak skips a line break and indentation between digits, and between
// hex digits also what hex dumps put there.
func (m *matcher) skipBreak(k kind, i int) int {
	from := i
	for i-from < 80 && i < len(m.t) {
		switch c := m.t[i]; {
		case c == '\n' || c == '\r':
		case (c == ' ' || c == '\t') && (k == hexDigits || i > from):
		case c == ':' && k == hexDigits:
		case c == '\\':
			n := m.slashes(i)
			if e := m.at(i + n); e != 'n' && e != 'r' {
				return i
			}
			i += n
		default:
			return i
		}
		i++
	}
	return i
}

func (m *matcher) digit64(u unit, i int) {
	c := m.t[i]
	if c == u.b[0] || u.r == '+' && c == '-' || u.r == '/' && c == '_' {
		m.reach(i + 1)
		return
	}
	if u.r == '+' || u.r == '/' {
		m.byteForms(u.b[0], i, m.reach)
		if n := m.slashes(i); n > 0 && m.at(i+n) == u.b[0] {
			m.reach(i + n + 1)
		}
	}
}

// char finds all ways to write one character of a text.
func (m *matcher) char(u unit, i int) {
	switch u.r {
	case '\n':
		m.lineBreak(u, i)
		return
	case ' ':
		if m.t[i] == '+' {
			m.reach(i + 1)
		}
	case '\'':
		m.quote(i)
	}
	m.plain(u, i, m.reach)
}

func (m *matcher) plain(u unit, i int, reach func(int)) {
	// Itself, after backslashes if it is one that is ever escaped.
	n := 0
	if u.r >= 0 && u.r < 0x80 && !alnum(byte(u.r)) {
		n = m.slashes(i)
	}
	if u.r == '\\' {
		for j := 1; j <= n; j++ {
			reach(i + j)
		}
	} else if m.has(i+n, string(u.b)) {
		reach(i + n + len(u.b))
	}

	// Byte by byte: %C3%A9, \xc3\xa9, \303\251.
	ends := []int{i}
	for _, b := range u.b {
		var next []int
		for _, at := range ends {
			m.byteForms(b, at, func(to int) { next = append(next, to) })
			if len(u.b) > 1 && at < len(m.t) && m.t[at] == b {
				next = append(next, at+1)
			}
		}
		if ends = next; len(ends) == 0 {
			break
		}
	}
	for _, at := range ends {
		reach(at)
	}
	if u.r < 0 {
		return
	}
	switch m.t[i] {
	case '\\':
		m.escape(u.r, i, reach)
	case '&':
		m.entity(u.r, i, reach)
	}
	// 'a'$'\n''b', as ls and printf of GNU write a control character.
	if u.r < 0x20 && m.has(i, "'$'") && m.at(i+3) == '\\' {
		closed := func(to int) {
			if m.has(to, "''") {
				reach(to + 2)
			}
		}
		m.escape(u.r, i+3, closed)
		m.byteForms(byte(u.r), i+3, closed)
	}
}

// byteForms finds %XX, also with the % encoded again, \xXX and octal.
func (m *matcher) byteForms(b byte, i int, reach func(int)) {
	switch m.at(i) {
	case '%':
		i++
		if m.hex(i, 2) == int(b) {
			reach(i + 2)
		}
		for m.has(i, "25") {
			if i += 2; m.hex(i, 2) == int(b) {
				reach(i + 2)
			}
		}
	case '\\':
		i += m.slashes(i)
		if m.at(i) == 'x' {
			if m.hex(i+1, 2) == int(b) {
				reach(i + 3)
			}
			return
		}
		v := 0
		for j := 0; j < 3; j++ {
			c := m.at(i + j)
			if c < '0' || c > '7' {
				break
			}
			if v = v*8 + int(c-'0'); v == int(b) {
				reach(i + j + 1)
			}
		}
	}
}

// hex reads n hex digits, or returns -1.
func (m *matcher) hex(i, n int) int {
	v := 0
	for j := range n {
		d := strings.IndexByte("0123456789abcdef", lower(m.at(i+j)))
		if d < 0 {
			return -1
		}
		v = v<<4 | d
	}
	return v
}

var letters = map[rune]string{
	'\a': "a", '\b': "b", '\t': "t", '\n': "n", '\v': "v", '\f': "f", '\r': "r", 0x1b: "eE",
}

// escape finds \n, \u00e9, \u{e9}, \U000000e9 and é as \xe9.
func (m *matcher) escape(r rune, i int, reach func(int)) {
	i += m.slashes(i)
	c := m.at(i)
	if c == 0 {
		return
	}
	if strings.IndexByte(letters[r], c) >= 0 {
		reach(i + 1)
	}
	switch c {
	case 'x':
		if r < 0x100 && m.hex(i+1, 2) == int(r) {
			reach(i + 3)
		}
	case 'U':
		if m.hex(i+1, 8) == int(r) {
			reach(i + 9)
		}
	case 'u':
		if m.at(i+1) == '{' {
			for n := 1; n <= 6; n++ {
				if m.hex(i+2, n) == int(r) && m.at(i+2+n) == '}' {
					reach(i + 3 + n)
				}
			}
			return
		}
		v := m.hex(i+1, 4)
		if v == int(r) {
			reach(i + 5)
		} else if r > 0xffff && v == 0xd800+int(r-0x10000)>>10 {
			if n := m.slashes(i + 5); n > 0 && m.at(i+5+n) == 'u' && m.hex(i+6+n, 4) == 0xdc00+int(r-0x10000)&0x3ff {
				reach(i + 10 + n)
			}
		}
	}
}

var names = map[rune]string{'&': "amp;", '<': "lt;", '>': "gt;", '"': "quot;", '\'': "apos;", 0xa0: "nbsp;"}

// entity finds &quot;, &#34; and &#x22;, also with the & encoded again.
func (m *matcher) entity(r rune, i int, reach func(int)) {
	i++
	for m.has(i, "amp;") {
		if i += 4; r == '&' {
			reach(i)
		}
	}
	if name := names[r]; name != "" && r != '&' && m.has(i, name) {
		reach(i + len(name))
	}
	if m.at(i) != '#' {
		return
	}
	i++
	base, v := 10, 0
	if m.at(i) == 'x' || m.at(i) == 'X' {
		base, i = 16, i+1
	}
	for range 8 {
		c := lower(m.at(i))
		i++
		if c == ';' {
			if v == int(r) {
				reach(i)
			}
			return
		}
		d := strings.IndexByte("0123456789abcdef"[:base], c)
		if d < 0 {
			return
		}
		v = v*base + d
	}
}

// quote finds '\” and '"'"', which shells need inside single quotes.
func (m *matcher) quote(i int) {
	if m.t[i] != '\'' {
		return
	}
	i++
	n := m.slashes(i)
	if n > 0 && m.has(i+n, "''") {
		m.reach(i + n + 2)
	}
	if i += n; m.at(i) != '"' || m.at(i+1) != '\'' {
		return
	}
	i += 2
	if i += m.slashes(i); m.has(i, `"'`) {
		m.reach(i + 2)
	}
}

// lineBreak finds LF, CR and CRLF in every form, with indentation after them,
// and the single space that is left when a shell splits words.
func (m *matcher) lineBreak(u unit, i int) {
	if c := m.t[i]; c == ' ' || c == '+' {
		m.reach(i + 1)
	}
	indented := func(at int) {
		m.reach(at)
		for n := 0; n < 80 && (m.at(at) == ' ' || m.at(at) == '\t'); n++ {
			at++
			m.reach(at)
		}
	}
	m.plain(u, i, indented)
	m.plain(unit{'\r', []byte("\r")}, i, func(at int) {
		indented(at)
		if at < len(m.t) {
			m.plain(u, at, indented)
		}
	})
}

func alnum(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

func lower(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		c += 'a' - 'A'
	}
	return c
}
