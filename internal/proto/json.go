package proto

import (
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/mh-anwar/yggdrasil/internal/vault"
)

// secretJSON is the only way a vault.Secret gets into or out of JSON.
type secretJSON struct{ vault.Secret }

func (s secretJSON) MarshalJSON() ([]byte, error) {
	b := s.Reveal()
	if len(b) == 0 {
		return nil, errors.New("proto: empty or wiped secret")
	}
	if !utf8.Valid(b) {
		// JSON would silently turn it into another value.
		return nil, errors.New("proto: secret is not UTF-8")
	}
	return marshal(string(b))
}

func (s *secretJSON) UnmarshalJSON(b []byte) error {
	var v string
	if json.Unmarshal(b, &v) != nil {
		return errors.New("proto: secret is not a string")
	}
	s.Secret = vault.NewSecret([]byte(v))
	return nil
}

type valuesJSON struct {
	Username string     `json:"username,omitempty"`
	Password secretJSON `json:"password,omitzero"`
	Code     secretJSON `json:"code,omitzero"`
}

func (v Values) MarshalJSON() ([]byte, error) {
	return marshal(valuesJSON{v.Username, secretJSON{v.Password}, secretJSON{v.Code}})
}

func (v *Values) UnmarshalJSON(b []byte) error {
	var j valuesJSON
	err := json.Unmarshal(b, &j)
	*v = Values{j.Username, j.Password.Secret, j.Code.Secret}
	return err
}

type unlockJSON struct {
	Provider string     `json:"provider"`
	Secret   secretJSON `json:"secret"`
}

func (m Unlock) MarshalJSON() ([]byte, error) {
	return marshal(unlockJSON{m.Provider, secretJSON{m.Secret}})
}

func (m *Unlock) UnmarshalJSON(b []byte) error {
	var j unlockJSON
	err := json.Unmarshal(b, &j)
	*m = Unlock{j.Provider, j.Secret.Secret}
	return err
}

type addCodeJSON struct {
	URL     string     `json:"url"`
	Account string     `json:"account,omitempty"`
	OTPAuth secretJSON `json:"otpauth"`
}

func (m AddCode) MarshalJSON() ([]byte, error) {
	return marshal(addCodeJSON{m.URL, m.Account, secretJSON{m.OTPAuth}})
}

func (m *AddCode) UnmarshalJSON(b []byte) error {
	var j addCodeJSON
	err := json.Unmarshal(b, &j)
	*m = AddCode{j.URL, j.Account, j.OTPAuth.Secret}
	return err
}

type secretsResultJSON struct {
	Values map[string]secretJSON `json:"values"`
}

func (r SecretsResult) MarshalJSON() ([]byte, error) {
	j := secretsResultJSON{make(map[string]secretJSON, len(r.Values))}
	for k, v := range r.Values {
		j.Values[k] = secretJSON{v}
	}
	return marshal(j)
}

func (r *SecretsResult) UnmarshalJSON(b []byte) error {
	var j secretsResultJSON
	err := json.Unmarshal(b, &j)
	r.Values = make(map[string]vault.Secret, len(j.Values))
	for k, v := range j.Values {
		r.Values[k] = v.Secret
	}
	return err
}

// Lists are always written, empty as [] and never as null.

func list[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func (m Status) MarshalJSON() ([]byte, error) {
	type plain Status
	m.Browsers, m.Providers = list(m.Browsers), list(m.Providers)
	return marshal(plain(m))
}

func (m Tabs) MarshalJSON() ([]byte, error) {
	type plain Tabs
	m.Tabs = list(m.Tabs)
	return marshal(plain(m))
}

func (m Approvals) MarshalJSON() ([]byte, error) {
	type plain Approvals
	m.Items = list(m.Items)
	return marshal(plain(m))
}

func (m Approval) MarshalJSON() ([]byte, error) {
	type plain Approval
	m.Accounts = list(m.Accounts)
	return marshal(plain(m))
}

func (m Rules) MarshalJSON() ([]byte, error) {
	type plain Rules
	m.Rules = list(m.Rules)
	return marshal(plain(m))
}
