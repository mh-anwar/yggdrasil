package site

import (
	"math"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// fold maps a host to the form that is compared. Browsers follow UTS 46, which
// differs for a few characters; then a site is not recognised, never confused.
func fold(s string) string {
	s = norm.NFKC.String(strings.ToLower(norm.NFKC.String(s)))
	return strings.ReplaceAll(s, "\u3002", ".") // the ideographic full stop separates labels too
}

// toASCII is Punycode, RFC 3492 section 6.3.
func toASCII(label string) (string, error) {
	ascii := true
	for _, r := range label {
		if r == utf8.RuneError {
			return "", ErrInvalid
		}
		ascii = ascii && r < 0x80
	}
	if ascii {
		return label, nil
	}
	const base, tMin, tMax, skew, damp = 36, 1, 26, 38, 700
	in := []rune(label)
	out := []byte("xn--")
	n, delta, bias := rune(0x80), 0, 72
	basic := 0
	for _, r := range in {
		if r < 0x80 {
			out = append(out, byte(r))
			basic++
		}
	}
	if basic > 0 {
		out = append(out, '-')
	}
	digit := func(d int) byte {
		if d < 26 {
			return byte('a' + d)
		}
		return byte('0' + d - 26)
	}
	for done := basic; done < len(in); {
		next := rune(math.MaxInt32)
		for _, r := range in {
			if r >= n && r < next {
				next = r
			}
		}
		if len(in) > 63 {
			return "", ErrInvalid
		}
		delta += int(next-n) * (done + 1)
		n = next
		for _, r := range in {
			if r < n {
				delta++
			}
			if r != n {
				continue
			}
			q := delta
			for k := base; ; k += base {
				t := min(max(k-bias, tMin), tMax)
				if q < t {
					break
				}
				out = append(out, digit(t+(q-t)%(base-t)))
				q = (q - t) / (base - t)
			}
			out = append(out, digit(q))
			if done == basic {
				delta /= damp
			} else {
				delta /= 2
			}
			delta += delta / (done + 1)
			k := 0
			for ; delta > (base-tMin)*tMax/2; k += base {
				delta /= base - tMin
			}
			bias = k + (base-tMin+1)*delta/(delta+skew)
			delta = 0
			done++
		}
		delta++
		n++
	}
	return string(out), nil
}
