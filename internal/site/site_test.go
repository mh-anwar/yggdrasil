package site

import (
	"encoding/json"
	"os"
	"testing"
)

func TestFixture(t *testing.T) {
	b, err := os.ReadFile("../../testdata/protocol/site-matching.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Cases []struct {
			Entry, Page string
			Want        int
		}
		Refused  []string `json:"refused_pages"`
		Accepted []string `json:"accepted_http_pages"`
	}
	if err := json.Unmarshal(b, &f); err != nil || len(f.Cases) == 0 {
		t.Fatal(err)
	}
	for _, c := range f.Cases {
		page, err := Page(c.Page)
		if err != nil {
			t.Errorf("%s: %v", c.Page, err)
		}
		if got := Match(c.Entry, page); got != c.Want {
			t.Errorf("Match(%q, %q) = %d, want %d", c.Entry, c.Page, got, c.Want)
		}
	}
	for _, p := range f.Refused {
		if _, err := Page(p); err != ErrNotHTTPS {
			t.Errorf("%s: %v", p, err)
		}
	}
	for _, p := range f.Accepted {
		if s, err := Page(p); err != nil || s.Origin() != p {
			t.Errorf("%s: %v %v", p, s, err)
		}
	}
}

func TestMatchMore(t *testing.T) {
	for _, c := range []struct {
		entry, page string
		want        int
	}{
		{"https://github.io", "https://a.github.io", 0}, // an entry for a public suffix
		{"https://co.uk", "https://a.co.uk", 0},
		{"https://github.io", "https://github.io", 3},
		{"https://example.com", "https://example.com:8443", 3},
		{"https://example.com:443", "https://example.com", 3},
		{"https://example.com:443", "https://example.com:8443", 0},
		{"http://example.com:80", "https://example.com", 0},
		{"https://10.0.0.1", "https://1.10.0.0.1", 0},
		{"https://1.2.3.4", "https://9.2.3.4", 0},
		{"https://[::1]:8080", "http://[::1]:8080", 3},
		{"https://example.com@evil.test", "https://example.com", 0},
		{"javascript:alert(1)", "https://example.com", 0},
		{"android://hash@com.example", "https://example.com", 0},
		{"nas", "https://nas", 3},
		{"nas", "https://other.nas", 0},
		{"https://EXAMPLE.com", "https://example.com", 3},
	} {
		page, err := Page(c.page)
		if err != nil && c.want != 0 {
			t.Errorf("%s: %v", c.page, err)
		}
		if got := Match(c.entry, page); got != c.want {
			t.Errorf("Match(%q, %q) = %d, want %d", c.entry, c.page, got, c.want)
		}
	}
	if Match("https://example.com", Site{}) != 0 || (Site{}).Same(Site{}) {
		t.Error("the zero site matches")
	}
}

func TestDomain(t *testing.T) {
	// From the test cases of publicsuffix.org.
	for host, want := range map[string]string{
		"example.com": "example.com", "a.b.example.com": "example.com", "com": "com",
		"b.example.uk.com": "example.uk.com", "a.b.c.test.jp": "test.jp",
		"a.b.ide.kyoto.jp": "b.ide.kyoto.jp", "www.city.kobe.jp": "city.kobe.jp",
		"a.b.c.kobe.jp": "b.c.kobe.jp", "test.ck": "test.ck", "a.b.test.ck": "b.test.ck",
		"www.www.ck": "www.ck", "xn--85x722f.xn--55qx5d.cn": "xn--85x722f.xn--55qx5d.cn",
		"www.xn--85x722f.xn--55qx5d.cn": "xn--85x722f.xn--55qx5d.cn",
		"b.example.unlisted":            "example.unlisted", "10.1.2.3": "10.1.2.3",
	} {
		if got := domain(host); got != want {
			t.Errorf("domain(%s) = %s, want %s", host, got, want)
		}
	}
}

func TestPunycode(t *testing.T) {
	for in, want := range map[string]string{
		"bücher": "xn--bcher-kva", "食狮": "xn--85x722f", "公司": "xn--55qx5d", "ü": "xn--tda",
		"他们为什么不说中文": "xn--ihqwcrb4cv8a8dqg056pqjye", "MajiでKoiする5秒前": "xn--MajiKoi5-783gue6qz075azm5e",
	} {
		if got, err := toASCII(in); got != want || err != nil {
			t.Errorf("%s = %s, want %s (%v)", in, got, want, err)
		}
	}
}

func TestHosts(t *testing.T) {
	for _, bad := range []string{"https://", "https://a..b", "https://a b", "https://exa%6dple.com/", "https://example.com:99999", "https://[fe80::1%25eth0]", "x"} {
		if s, err := Page(bad); err == nil {
			t.Errorf("%s accepted as %v", bad, s)
		}
	}
	if o, _ := Origin("HTTPS://Example.COM:443/x?y#z"); o != "https://example.com" {
		t.Error(o)
	}
	if s, err := Named("github.com/x"); err != nil || s.Origin() != "https://github.com" {
		t.Error(s, err)
	}
	if !Covers("a.b", "x.a.b") || Covers("a.b", "xa.b") || Covers("", "a") || Covers("0.0.1", "127.0.0.1") {
		t.Error("Covers")
	}
}

func TestHostOf(t *testing.T) {
	for in, want := range map[string]string{
		"example.com": "example.com", " https://Example.com./x ": "example.com", "ssh://git@hidden.test:22/x": "hidden.test",
		"androidapp://com.example": "com.example", "https://[::1]:8": "[::1]", "http://bücher.example": "xn--bcher-kva.example",
	} {
		if got, err := HostOf(in); got != want || err != nil {
			t.Errorf("%s: %s %v", in, got, err)
		}
	}
	for _, in := range []string{"", `^https://.*\.test`, "https://*.hidden.test", "about:blank", "https://{host}/"} {
		if got, err := HostOf(in); err == nil {
			t.Errorf("%s: %s", in, got)
		}
	}
}

func TestKnown(t *testing.T) {
	for in, want := range map[string]bool{
		"github.com": true, "a.b.co.uk": true, "localhost": true, "http://localhost:8080": true, "192.168.1.5": true, "me.github.io": true,
		"com": false, "co.uk": false, "github.io": false, "ghp0123456789abcdef": false, "nas.lan": false,
	} {
		s, err := Named(in)
		if err != nil {
			t.Fatal(in, err)
		}
		if s.Known() != want {
			t.Errorf("%s: %v", in, !want)
		}
	}
	if (Site{}).Known() {
		t.Error("no site")
	}
}
