//go:build unix

package child

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/vault"
	"github.com/mh-anwar/yggdrasil/internal/vault/fakeprogram"
)

func TestTimeoutEndsTheWholeGroup(t *testing.T) {
	p := fakeprogram.New(t, "slow", "sleep 30 & wait")
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := Run(ctx, p.Path, nil, nil, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Error(err)
	}
	if time.Since(start) > 900*time.Millisecond { // WaitDelay would be a second
		t.Error("a child of the child kept us waiting")
	}
}

func TestErrors(t *testing.T) {
	if _, err := Run(t.Context(), "/no/such/program", nil, nil, nil); err != vault.ErrNotRunning {
		t.Error(err)
	}
	p := fakeprogram.New(t, "bad", "echo out; echo test-secret >&2; exit 3")
	if out, err := Run(t.Context(), p.Path, nil, nil, nil); err != vault.ErrRefused || out != nil {
		t.Error(out, err)
	}
}

func TestLeavesAProcessBehind(t *testing.T) {
	p := fakeprogram.New(t, "bw", "sleep 20 & echo out")
	if out, err := Run(t.Context(), p.Path, nil, nil, nil); err != nil || string(out) != "out\n" {
		t.Errorf("%q %v", out, err)
	}
}

func TestTooMuchOutput(t *testing.T) {
	p := fakeprogram.New(t, "bw", "head -c 70000000 /dev/zero")
	if out, err := Run(t.Context(), p.Path, nil, nil, nil); err != vault.ErrRefused || out != nil {
		t.Error(len(out), err)
	}
	p = fakeprogram.New(t, "bw", "head -c 60000000 /dev/zero")
	if out, err := Run(t.Context(), p.Path, nil, nil, nil); err != nil || len(out) != 60000000 {
		t.Error(len(out), err)
	}
}
