package site

import (
	_ "embed"
	"strings"
	"sync"
)

// The list from https://publicsuffix.org/list/, Mozilla Public License 2.0.
//
//go:embed public_suffix_list.dat
var listText string

type suffixKind byte

const (
	plain     suffixKind = 1 << iota // example
	wildcard                         // *.example
	exception                        // !www.example
)

var suffixes = sync.OnceValue(func() map[string]suffixKind {
	m := make(map[string]suffixKind, 12000)
	for line := range strings.Lines(listText) {
		f := strings.Fields(line)
		if len(f) == 0 || strings.HasPrefix(f[0], "//") {
			continue
		}
		name, kind := f[0], plain
		if s, ok := strings.CutPrefix(name, "*."); ok {
			name, kind = s, wildcard
		} else if s, ok := strings.CutPrefix(name, "!"); ok {
			name, kind = s, exception
		}
		if h, err := normalHost(name); err == nil {
			m[h] |= kind
		}
	}
	return m
})

// publicSuffix returns the suffix of a host under which anyone can register,
// and whether the list names it. Without a rule it is the last label.
func publicSuffix(host string) (suffix string, listed bool) {
	list := suffixes()
	for rest := host; ; {
		k := list[rest]
		_, parent, _ := strings.Cut(rest, ".")
		if k&exception != 0 {
			return parent, true
		}
		// The first match from the left is the longest rule. "*.x" matches
		// one more label than its name.
		if k&plain != 0 || parent != "" && list[parent]&wildcard != 0 {
			return rest, true
		}
		if parent == "" {
			return rest, false
		}
		rest = parent
	}
}

func isPublicSuffix(host string) bool {
	s, listed := publicSuffix(host)
	return listed && s == host
}

func domain(host string) string {
	if host == "" || isIP(host) {
		return host
	}
	s, _ := publicSuffix(host)
	if s == host {
		return host
	}
	rest := strings.TrimSuffix(host, "."+s)
	return rest[strings.LastIndexByte(rest, '.')+1:] + "." + s
}
