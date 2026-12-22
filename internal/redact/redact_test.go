package redact

import (
	"bytes"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/mh-anwar/yggdrasil/internal/vault"
)

func fixture(t *testing.T) (secret string) {
	var f struct{ Mark, Secret string }
	b, err := os.ReadFile("../../testdata/protocol/redaction.json")
	if err == nil {
		err = json.Unmarshal(b, &f)
	}
	if err != nil {
		t.Fatal(err)
	}
	if f.Mark != Mark {
		t.Errorf("mark is %q", Mark)
	}
	return f.Secret
}

func run(t *testing.T, chunks []string, secrets ...string) string {
	t.Helper()
	var ss []vault.Secret
	for _, s := range secrets {
		ss = append(ss, vault.NewSecret([]byte(s)))
	}
	var b bytes.Buffer
	w := NewWriter(&b, ss...)
	for _, c := range chunks {
		if n, err := w.Write([]byte(c)); n != len(c) || err != nil {
			t.Fatal(n, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// The expected encodings are written down or come from other code, not from
// this package. Those marked "node" were printed by Node 24.
func encodings(s string) map[string]string {
	js, _ := json.Marshal(s)
	var plain bytes.Buffer
	e := json.NewEncoder(&plain)
	e.SetEscapeHTML(false)
	e.Encode(s)
	inside := strings.Trim(plain.String(), "\n")
	inside = inside[1 : len(inside)-1]
	var twice bytes.Buffer
	e = json.NewEncoder(&twice)
	e.SetEscapeHTML(false)
	e.Encode(inside)
	b := []byte(s)
	backwards := []rune(s)
	slices.Reverse(backwards)
	return map[string]string{
		"reversed":                  string(backwards),
		"base32":                    base32.StdEncoding.EncodeToString(b),
		"base32 at 1":               base32.StdEncoding.EncodeToString([]byte("a" + s + "xyzw")),
		"base32 at 2":               base32.StdEncoding.EncodeToString([]byte("me" + s + "xyzw")),
		"base32 at 3":               strings.ToLower(base32.StdEncoding.EncodeToString([]byte("use" + s + "xyzw"))),
		"base32 at 4":               base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("user" + s)),
		"raw":                       s,
		"encodeURIComponent (node)": "c0rrect%20%22horse%22%20%3Cb%26t%3E%2F%C3%A9%2Bawait%209",
		"URLSearchParams (node)":    "c0rrect+%22horse%22+%3Cb%26t%3E%2F%C3%A9%2Bawait+9",
		"QueryEscape":               url.QueryEscape(s),
		"PathEscape":                strings.ReplaceAll(url.QueryEscape(s), "+", "%20"),
		"JSON (node)":               `c0rrect \"horse\" <b&t>/é+await 9`,
		"JSON twice (node)":         `c0rrect \\\"horse\\\" <b&t>/é+await 9`,
		"JSON twice":                strings.Trim(twice.String(), "\"\n"),
		"JSON by Go":                string(js[1 : len(js)-1]),
		"JSON by Python":            `c0rrect \"horse\" <b&t>/\u00e9+await 9`,
		"HTML text":                 `c0rrect "horse" &lt;b&amp;t&gt;/é+await 9`,
		"HTML attribute":            `c0rrect &quot;horse&quot; &lt;b&amp;t&gt;/é+await 9`,
		"HTML by Go":                html.EscapeString(s),
		"hex":                       hex.EncodeToString(b),
		"HEX":                       strings.ToUpper(hex.EncodeToString(b)),
		"base64":                    base64.StdEncoding.EncodeToString(b),
		"base64 at 1":               base64.StdEncoding.EncodeToString([]byte("a" + s + "xyz")),
		"base64 at 2":               base64.StdEncoding.EncodeToString([]byte("me" + s + "xyz")),
		"base64url at 0":            base64.RawURLEncoding.EncodeToString([]byte("use" + s + "xy")),
		"base64url at 1":            base64.RawURLEncoding.EncodeToString([]byte("u:me" + s)),
		"base64url at 2":            base64.RawURLEncoding.EncodeToString([]byte("me" + s)),
	}
}

// For base64 a few characters at the edges also depend on the neighbours and
// may stay. No run of the encoding longer than that may survive.
func leaks(name, out, enc string) bool {
	if !strings.Contains(name, "base") {
		return strings.Contains(out, enc[:len(enc)/2]) || strings.Contains(out, enc[len(enc)/2:])
	}
	enc = strings.TrimRight(enc, "=")
	for i := 0; i+8 <= len(enc); i++ {
		if strings.Contains(out, enc[i:i+8]) {
			return true
		}
	}
	return false
}

func TestEncodingsAtEveryCut(t *testing.T) {
	secret := fixture(t)
	for name, enc := range encodings(secret) {
		text := "before " + enc + " after"
		whole := run(t, []string{text}, secret)
		if strings.Count(whole, Mark) != 1 || !strings.HasPrefix(whole, "before ") || !strings.HasSuffix(whole, " after") || leaks(name, whole, enc) {
			t.Errorf("%s: %q became %q", name, text, whole)
			continue
		}
		for i := range text {
			if got := run(t, []string{text[:i], text[i:]}, secret); got != whole {
				t.Errorf("%s cut at %d: %q", name, i, got)
			}
		}
		if got := run(t, strings.Split(text, ""), secret); got != whole {
			t.Errorf("%s in single bytes: %q", name, got)
		}
	}
}

func TestWriter(t *testing.T) {
	for _, c := range []struct {
		in, want string
		secrets  []string
	}{
		{"nothing here", "nothing here", []string{"hunter22"}},
		{"", "", []string{"hunter22"}},
		{"xhunter22hunter22y", "x" + Mark + Mark + "y", []string{"hunter22"}},
		{"long: hunter22-and-more.", "long: " + Mark + ".", []string{"hunter22", "hunter22-and-more"}},
		{"[abcdefgh]", "[" + Mark + "]", []string{"abcdef", "defgh"}}, // overlapping
		{"\xff\xfe hunter22 \x00", "\xff\xfe " + Mark + " \x00", []string{"hunter22"}},
		{"plain", "plain", nil},
	} {
		for _, chunks := range [][]string{{c.in}, bytesOf(c.in)} {
			if got := run(t, chunks, c.secrets...); got != c.want {
				t.Errorf("%q: got %q, want %q", c.in, got, c.want)
			}
		}
	}
	// What cannot be the start of a secret does not wait for Close for ever.
	var b bytes.Buffer
	w := NewWriter(&b, vault.NewSecret([]byte("hunter22")))
	w.Write(make([]byte, 1000))
	if b.Len() < 900 {
		t.Error("held back too much")
	}
	bad := NewWriter(failing{}, vault.NewSecret([]byte("hunter22")))
	if _, err := bad.Write(make([]byte, 1000)); err == nil {
		t.Error("lost the error")
	}
}

func bytesOf(s string) (out []string) {
	for i := range len(s) {
		out = append(out, s[i:i+1])
	}
	return out
}

type failing struct{}

func (failing) Write([]byte) (int, error) { return 0, errors.New("x") }

// A prompt has to appear although nothing follows it yet.
func TestPromptsAppear(t *testing.T) {
	for _, prompt := range []string{"Password: ", "Continue? [y/N] ", ">>> ", "100% done\r", "user@host:~$ ", "secret: hunter22-long done? "} {
		var b bytes.Buffer
		w := NewWriter(&b, vault.NewSecret([]byte("hunter22-long")), vault.NewSecret([]byte("sk_test/+x\n")))
		w.Write([]byte(prompt))
		if got := b.String(); got != strings.ReplaceAll(prompt, "hunter22-long", Mark) {
			t.Errorf("%q shows as %q", prompt, got)
		}
	}
	// But not the beginning of a secret, in any form.
	for _, start := range []string{"hunter22-lon", "hunter22%2", "hunter22&#4", "sk_test", `sk_test\`} {
		var b bytes.Buffer
		w := NewWriter(&b, vault.NewSecret([]byte("hunter22-long")), vault.NewSecret([]byte("sk_test/+x\n")))
		w.Write([]byte("x " + start))
		if b.String() != "x " {
			t.Errorf("%q shows %q", start, b.String())
		}
	}
}

func TestTooShort(t *testing.T) {
	for s, want := range map[string]bool{"": true, "abc": true, "abc\n\n\n": true, "abcd": false, " abcd ": false} {
		if TooShort(vault.NewSecret([]byte(s))) != want {
			t.Errorf("%q", s)
		}
	}
}

func BenchmarkBigKeyAndOutput(b *testing.B) {
	key := make([]byte, 48*1024)
	for i := range key {
		key[i] = byte(i * i >> 3)
	}
	text := base64.StdEncoding.EncodeToString(key)
	var lines []string
	for ; len(text) > 64; text = text[64:] {
		lines = append(lines, text[:64])
	}
	s := vault.NewSecret([]byte(strings.Join(lines, "\n")))
	out := []byte(strings.Repeat("some ordinary output, 50% done & \\n more of it\n", 20000))
	b.SetBytes(int64(len(out)))
	for b.Loop() {
		w := NewWriter(&bytes.Buffer{}, s)
		for c := out; len(c) > 0; c = c[min(len(c), 32<<10):] {
			w.Write(c[:min(len(c), 32<<10)])
		}
		w.Write([]byte(strings.Join(lines, "\n")))
		w.Close()
	}
}
