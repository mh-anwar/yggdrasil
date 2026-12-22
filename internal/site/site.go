// Package site decides which addresses belong together: parsing of origins,
// the Public Suffix List, and how well a vault entry fits a page.
package site

import (
	"errors"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

var (
	ErrInvalid = errors.New("site: not a web address")
	// ErrNotHTTPS means the address is valid but secrets may not go there.
	ErrNotHTTPS = errors.New("site: not https")
)

// Site is the origin of a page that may receive secrets: https, or http on
// this computer. The zero Site is no site and matches nothing.
type Site struct{ scheme, host, port string }

// Page parses the address of a page as a browser reports it. The path and
// what follows it do not matter.
func Page(address string) (Site, error) {
	s, err := parse(address)
	if err != nil {
		return Site{}, err
	}
	if s.scheme == "https" || s.scheme == "http" && local(s.host) {
		return s, nil
	}
	return Site{}, ErrNotHTTPS
}

// Named parses an address that a person or agent typed, which may leave out
// https://.
func Named(address string) (Site, error) {
	return Page(withScheme(address))
}

// Origin returns the normal form of the origin of any http or https address,
// for comparing two of them.
func Origin(address string) (string, error) {
	s, err := parse(address)
	if err != nil {
		return "", err
	}
	return s.Origin(), nil
}

// HostOf returns the host of the address of a vault entry, in normal form,
// whatever its scheme is.
func HostOf(address string) (string, error) {
	u, err := url.Parse(withScheme(strings.TrimSpace(address)))
	if err != nil {
		return "", ErrInvalid
	}
	return normalHost(strings.TrimSuffix(bracketed(u), "."))
}

func bracketed(u *url.URL) string {
	if name := u.Hostname(); strings.Contains(name, ":") {
		return "[" + name + "]"
	}
	return u.Hostname()
}

func (s Site) Origin() string {
	if s.host == "" {
		return ""
	}
	if s.port == "" {
		return s.scheme + "://" + s.host
	}
	return s.scheme + "://" + s.host + ":" + s.port
}

// Host is in lower case and punycode, an IPv6 address in brackets.
func (s Site) Host() string { return s.host }

// Known reports whether the host can be that of a real site: one below a
// public suffix, an address of digits, or this computer. A key that was typed
// where the site belongs is none of these.
func (s Site) Known() bool {
	if local(s.host) || isIP(s.host) {
		return s.host != ""
	}
	suffix, listed := publicSuffix(s.host)
	return listed && suffix != s.host
}

// Domain is the registrable domain, or the host if it has none.
func (s Site) Domain() string { return domain(s.host) }

// Same reports whether both have the same registrable domain.
func (s Site) Same(o Site) bool { return s.host != "" && s.Domain() == o.Domain() }

// Match says how well the address of a vault entry fits the page: 3 same host,
// 2 the page is on a subdomain of it, 1 same registrable domain, 0 not at all.
func Match(entry string, page Site) int {
	e, err := parse(withScheme(strings.TrimSpace(entry)))
	if err != nil || page.host == "" {
		return 0
	}
	if e.explicitPort(entry) != "" && e.explicitPort(entry) != page.portNumber() {
		return 0
	}
	switch {
	case e.host == page.host:
		return 3
	case !e.Same(page):
		return 0
	case strings.HasSuffix(page.host, "."+e.host):
		return 2
	}
	return 1
}

// Covers reports whether a rule for the host rule covers host: itself and its
// subdomains. Both are in normal form.
func Covers(rule, host string) bool {
	return rule != "" && (rule == host || !isIP(host) && strings.HasSuffix(host, "."+rule))
}

// IsHost reports whether s is a host in normal form.
func IsHost(s string) bool {
	h, err := normalHost(s)
	return err == nil && h == s
}

// IsPublicSuffix reports whether anybody can own a host below s.
func IsPublicSuffix(s string) bool {
	suffix, listed := publicSuffix(s)
	return listed && suffix == s
}

func withScheme(s string) string {
	if strings.Contains(s, "://") {
		return s
	}
	return "https://" + s
}

func parse(address string) (Site, error) {
	u, err := url.Parse(address)
	if err != nil || u.Opaque != "" || u.Host == "" {
		if err == nil && u.Scheme != "" && u.Scheme != "http" && u.Scheme != "https" {
			return Site{}, ErrNotHTTPS // file:, about: and the like
		}
		return Site{}, ErrInvalid
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return Site{}, ErrNotHTTPS
	}
	host, err := normalHost(bracketed(u))
	if err != nil {
		return Site{}, err
	}
	s := Site{scheme: u.Scheme, host: host}
	if p := u.Port(); p != "" {
		n, err := strconv.ParseUint(p, 10, 16)
		if err != nil {
			return Site{}, ErrInvalid
		}
		if s.port = strconv.FormatUint(n, 10); s.port == defaultPort(s.scheme) {
			s.port = ""
		}
	}
	return s, nil
}

func defaultPort(scheme string) string {
	if scheme == "http" {
		return "80"
	}
	return "443"
}

func (s Site) portNumber() string {
	if s.port == "" {
		return defaultPort(s.scheme)
	}
	return s.port
}

// explicitPort is the port written in the address, even if it is the default.
func (s Site) explicitPort(address string) string {
	if u, err := url.Parse(withScheme(strings.TrimSpace(address))); err == nil && u.Port() != "" {
		return s.portNumber()
	}
	return ""
}

func local(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "[::1]"
}

func isIP(host string) bool {
	_, err := netip.ParseAddr(strings.Trim(host, "[]"))
	return err == nil
}

// normalHost gives the form browsers use in an origin.
func normalHost(s string) (string, error) {
	if strings.HasPrefix(s, "[") {
		a, err := netip.ParseAddr(strings.TrimSuffix(s[1:], "]"))
		if err != nil || !a.Is6() || a.Zone() != "" || !strings.HasSuffix(s, "]") {
			return "", ErrInvalid
		}
		return "[" + a.String() + "]", nil
	}
	labels := strings.Split(fold(s), ".")
	for i, l := range labels {
		a, err := toASCII(l)
		if err != nil || a == "" || len(a) > 63 || strings.Trim(a, "abcdefghijklmnopqrstuvwxyz0123456789-_") != "" {
			return "", ErrInvalid
		}
		labels[i] = a
	}
	h := strings.Join(labels, ".")
	if len(h) > 253 {
		return "", ErrInvalid
	}
	return h, nil
}
