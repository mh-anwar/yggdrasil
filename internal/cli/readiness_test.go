package cli

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/mh-anwar/yggdrasil/internal/proto"
)

func TestReadinessForHosts(t *testing.T) {
	if r := classify(nil); r.State != "idle" || r.Blockers == nil {
		t.Fatal(r)
	}
	st := proto.Status{Version: Version, PrivateOnly: true}
	if r := classify(&st); !slices.Equal(r.Blockers, []string{"invalid_rules", "browser_missing", "vault_unavailable"}) {
		t.Fatal(r)
	}
	st.Rules.OK = true
	st.Browsers = []proto.Browser{{Version: "obsolete", MayAnswer: true}}
	st.Providers = []proto.ProviderState{{Name: "must-not-leak", State: "not_paired"}}
	if r := classify(&st); !slices.Equal(r.Blockers, []string{"extension_version", "vault_unpaired"}) || r.BrowserCanAnswer {
		t.Fatal(r)
	}
	st.Browsers = append(st.Browsers, proto.Browser{Browser: "must-not-leak", Version: Version})
	st.Providers = append(st.Providers, proto.ProviderState{State: "locked"})
	if r := classify(&st); !slices.Equal(r.Blockers, []string{"vault_locked"}) {
		t.Fatal(r)
	}
	st.Providers = append(st.Providers, proto.ProviderState{State: "ready"})
	r := classify(&st)
	if r.State != "ready" || len(r.Blockers) != 0 || r.BrowserCanAnswer || !r.PrivateOnly {
		t.Fatal(r)
	}
	b, err := json.Marshal(r)
	if err != nil || strings.Contains(string(b), "must-not-leak") || !strings.Contains(string(b), `"blockers":[]`) {
		t.Fatal(string(b), err)
	}
	st.Version = "obsolete"
	st.Browsers[1].MayAnswer = true
	if r := classify(&st); !r.BrowserCanAnswer || !slices.Equal(r.Blockers, []string{"daemon_version"}) {
		t.Fatal(r)
	}
}
