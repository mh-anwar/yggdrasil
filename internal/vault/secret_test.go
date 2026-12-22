package vault

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestSecretHidesItself(t *testing.T) {
	s := NewSecret([]byte("hunter2"))
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
		if got := fmt.Sprintf(verb, s); got != hidden {
			t.Errorf("%s printed %q", verb, got)
		}
		if got := fmt.Sprintf(verb, struct{ S Secret }{s}); verb != "%#v" && got != "{"+hidden+"}" && got != "{S:"+hidden+"}" {
			t.Errorf("%s in a struct printed %q", verb, got)
		}
	}
	if b, err := json.Marshal(s); err == nil {
		t.Errorf("marshalled to %s", b)
	}
}

func TestSecretWipe(t *testing.T) {
	b := []byte("hunter2")
	s := NewSecret(b)
	c := s
	if string(c.Reveal()) != "hunter2" {
		t.Fatal("Reveal")
	}
	s.Wipe()
	if c.Reveal() != nil || string(b) != "\x00\x00\x00\x00\x00\x00\x00" {
		t.Error("not wiped")
	}
	Secret{}.Wipe()
	if NewSecret(nil) != (Secret{}) {
		t.Error("an empty secret is not the zero value")
	}
}
