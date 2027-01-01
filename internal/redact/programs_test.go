package redact

import (
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

var programSecrets = map[string]string{
	"quotes":    `it's a "secret" $HOME ` + "`x`" + ` \n !(a|b)&c;d~e#f*g?[h]{i},j=k^l<m>`,
	"both":      `test'one"two\three`,
	"accents":   `pässwörd-€-😀-x'y`,
	"newline":   "test-hunter2-long\n",
	"blanks":    " \t test-hunter2-long  ",
	"percent":   `100%25!$&'()*+,;=:@/?#[]x`,
	"backslash": `C:\dir\\new\x41`,
	"control":   "test\x1b[1m\tsecret\x07end",
	"key":       "-----BEGIN TEST KEY-----\nMIIBVgIBADANBgkqhkiG9w0BAQEFAASCAUAwggE8AgEAAkEAq7BFUpkGp3+LQmlQ\nYx2eqzDV+xeG8kx/sQFV18S5JhzGeIJNA72wSeukEPojtqUyX2J0CciPBh7eqclQ\n2zpAswIDAQABAkAgisq4+zRdrzkwH1ITV1vpytnkO/NiHcnePQiOW0VUybPyHoGM\n-----END TEST KEY-----\n",
}

// What real programs make of a secret in $S. want is a pattern for the whole
// output, where M is the mark; for a secret of several lines, M may repeat.
func TestRealPrograms(t *testing.T) {
	for name, c := range map[string]struct{ argv, want string }{
		"echo quoted":      {`sh -c|echo "a $S b"`, `a\s+M\s+b\s*`},
		"echo unquoted":    {`bash -c|set -f; echo a $S b`, `a M b\n`},
		"command subst":    {`sh -c|x=$(printf %s "$S"); echo "[$x]"`, `\[\s*M\s*\]\n`},
		"indented":         {`sh -c|printf '%s\n' "$S" | sed 's/^/    /'`, `\s*M\s*`},
		"line by line":     {`sh -c|printf '%s\n' "$S" | cat -n`, `(\s*\d+\s*M?)+\s*`},
		"crlf":             {`sh -c|printf '%s\n' "$S" | sed 's/$/\r/'`, `\s*M\s*`},
		"export -p":        {`bash -c|export -p | grep -A9 '^declare -x S='`, `(?s)declare -x S=[$'"]*(\\n|\\t|\s)*M.*`},
		"sh export -p":     {`sh -c|export -p | grep -A9 '^export S='`, `(?s)export S=[$'"]*(\\n|\\t|\s)*M.*`},
		"printf %q":        {`bash -c|printf '%q\n' "$S"`, `[$']*(\\n|\\t|\\ | )*M(\\n|\\t|\\ | )*'?\n`},
		"@Q":               {`bash -c|echo "${S@Q}"`, `[$']*(\\n|\\t|\s)*M(\\n|\\t|\s)*'?\n`},
		"bash -x":          {`bash -c|set -x; : "$S"`, `\+ : [$']*(\\n|\\t|\s)*M(\\n|\\t|\s)*'?\n`},
		"sh -x":            {`sh -c|set -x; : "$S"`, `\+ : [$']*(\\n|\\t|\s)*M(\\n|\\t|\s)*'?\n`},
		"gnu printf %q":    {`env|printf|%q|@S@`, `[$'"]*(\\n|\\t|\s|'\$'|'')*M(\\n|\\t|\s|'\$'|'')*['"]?`},
		"base64":           {`sh -c|printf %s "$S" | base64`, `(?s)\s*[\w+/]{0,6}M[\w+/=\s]{0,12}`},
		"base32":           {`sh -c|printf %s "$S" | base32`, `(?s)\s*[A-Z2-7]{0,6}M[A-Z2-7=\s]{0,14}`},
		"base32 in a line": {`sh -c|printf 'user:%s' "$S" | base32 -w0 | tr -d =`, `[A-Z2-7]{0,14}M[A-Z2-7]{0,14}`},
		"rev":              {`python3 -c|import os; print(os.environ["S"][::-1])`, `(?s)\s*(M\s*)+`},
		"base64 in a line": {`sh -c|printf 'user:%s' "$S" | base64 -w0`, `[\w+/]{0,12}M[\w+/=]{0,8}`},
		"xxd":              {`sh -c|printf %s "$S" | xxd -p`, `(20|09|0a|\s)*M(20|09|0a|\s)*`},
		"python repr":      {`python3 -c|import os; print(repr(os.environ["S"]))`, `['"](\\n|\\t| )*M(\\n|\\t| )*['"]\n`},
		"python ascii":     {`python3 -c|import os; print(ascii(os.environ["S"]))`, `['"](\\n|\\t| )*M(\\n|\\t| )*['"]\n`},
		"python bytes":     {`python3 -c|import os; print(os.environb[b"S"])`, `b['"](\\n|\\t| )*M(\\n|\\t| )*['"]\n`},
		"python json":      {`python3 -c|import os,json; print(json.dumps({"k":json.dumps({"s":os.environ["S"]})}))`, `\{"k": "\{\\"s\\": \\"[\\nt ]*M[\\nt ]*\\"\}"\}\n`},
		"python quote":     {`python3 -c|import os,urllib.parse as u; s=os.environ["S"]; print("|".join([u.quote(s),u.quote(s,safe=""),u.quote_plus(s),u.quote(s,safe="!$&'()*+,;=:@")]))`, `((%0A|%09|%20|\+)*M(%0A|%09|%20|\+)*\|?){4}\n`},
		"python html":      {`python3 -c|import os,html; s=html.escape(os.environ["S"]); print("["+s+"]["+html.escape(s)+"]")`, `(\[\s*M\s*\]){2}\n`},
		"python hex":       {`python3 -c|import os; b=os.environb[b"S"]; print(b.hex(), b.hex(":").upper())`, `(20|09|0a)*M(20|09|0a)* (20|09|0A|:)*M(20|09|0A|:)*\n`},
		"node console.log": {`node -e|console.log({a:{s:process.env.S}})`, `(?s)\{\s*a: \{\s*s: ['"\x60](\\n|\\t| )*(M['"\x60\s+\\n]*)+\s*\}\s*\}\n`},
		"node encode":      {`node -e|const s=process.env.S; console.log(encodeURI(s)+"|"+encodeURIComponent(s)+"|"+new URLSearchParams({k:s})+"|"+JSON.stringify(JSON.stringify(s)))`, `(%0A|%09|%20)*M(%0A|%09|%20)*\|(%0A|%09|%20)*M(%0A|%09|%20)*\|k=(%0A|%09|\+)*M(%0A|%09|\+)*\|"\\"[\\nt ]*M[\\nt ]*\\""\n`},
		"jq":               {`jq -nc|[env.S, (env.S|@sh), (env.S|@uri), (env.S|@base64)]`, `(?s)\["[\\nt ]*M[\\nt ]*","'[\\nt ]*M[\\nt ]*'","(%0A|%09|%20)*M(%0A|%09|%20)*","[\w+/]{0,6}M[\w+/=]{0,8}"\]\n`},
	} {
		t.Run(name, func(t *testing.T) {
			if name == "xxd" {
				if _, err := exec.LookPath("xxd"); err != nil {
					t.Skip(err)
				}
			}
			for kind, s := range programSecrets {
				argv := strings.Split(strings.ReplaceAll(c.argv, "|", "\x00"), "\x00")
				// Only the first bars separate arguments.
				switch argv[0] {
				case "env":
					argv = argv[1:]
				default:
					head, script, _ := strings.Cut(c.argv, "|")
					argv = append(strings.Fields(head), script)
				}
				for i := range argv {
					argv[i] = strings.ReplaceAll(argv[i], "@S@", s)
				}
				path, err := exec.LookPath(argv[0])
				if err != nil {
					t.Skip(err)
				}
				cmd := exec.Command(path, argv[1:]...)
				// A failing export fixture must never print the runner's other environment variables.
				cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "S=" + s, "LC_ALL=C.UTF-8"}
				raw, err := cmd.CombinedOutput()
				if err != nil {
					t.Errorf("%s: %v: %s", kind, err, raw)
					continue
				}
				got := run(t, []string{string(raw)}, s)
				if strings.Contains(s, "BEGIN") { // several marks are fine
					got = regexp.MustCompile(regexp.QuoteMeta(Mark)+`(\s|\\n|\\|'|n|\+)*(\d+\s*)?`+regexp.QuoteMeta(Mark)).ReplaceAllString(got, Mark)
					for strings.Count(got, Mark) > 1 && strings.Contains(c.want, "M") {
						next := regexp.MustCompile(regexp.QuoteMeta(Mark)+`(\s|\\n|\\|'|n|\+)*(\d+\s*)?`+regexp.QuoteMeta(Mark)).ReplaceAllString(got, Mark)
						if next == got {
							break
						}
						got = next
					}
				}
				want := "^(?:" + strings.ReplaceAll(c.want, "M", "\x01") + ")$"
				if !regexp.MustCompile(want).MatchString(strings.ReplaceAll(got, Mark, "\x01")) {
					t.Errorf("%s\nprinted %q\nbecame  %q", kind, raw, got)
				}
				// The same when the output comes in single bytes.
				if one := run(t, bytesOf(string(raw)), s); one != run(t, []string{string(raw)}, s) {
					t.Errorf("%s: bytes became %q", kind, one)
				}
			}
		})
	}
}
