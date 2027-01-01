package vault

import (
	"bytes"
	"testing"
	"time"
)

func TestAuthenticatorResponse(t *testing.T) {
	for _, test := range []struct {
		code, setup string
		period      time.Duration
	}{
		{"012345\r\n", "", 30 * time.Second},
		{"BCDF2", "steam://test", 30 * time.Second},
		{"01234567", "otpauth://totp/test?secret=test&period=60", time.Minute},
		{"1234567890", "otpauth://totp/test?secret=test&period=15", 15 * time.Second},
		{"otpauth://totp/test?secret=example", "", 0},
		{"123456\n234567", "", 0},
		{"JBSWY3DPEHPK3PXP", "", 0},
		{"bad output", "", 0},
		{"123456", "otpauth://hotp/test?secret=test", 0},
		{"123456", "otpauth://totp/test?period=x", 0},
		{"123456", "otpauth://totp/test?period=30&period=10", 0},
		{"123456", "otpauth://totp/test?digits=8", 0},
	} {
		raw := []byte(test.code)
		got, err := NewAuthenticator(raw, test.setup)
		if !bytes.Equal(raw, make([]byte, len(raw))) {
			t.Fatal("provider output was not cleared")
		}
		if test.period == 0 {
			if err != ErrRefused || len(got.Reveal()) != 0 {
				t.Error("invalid output accepted")
			}
			continue
		}
		if err != nil || got.CodePeriod() != test.period || !bytes.Equal(got.Reveal(), bytes.TrimSpace([]byte(test.code))) {
			t.Error("wrong code or time step")
		}
		got.Wipe()
	}
}
