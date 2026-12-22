package nativehost

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/proto"
)

type pipes struct {
	io.Reader
	io.WriteCloser
	closed chan struct{}
}

func (p pipes) Close() error {
	select {
	case <-p.closed:
	default:
		close(p.closed)
	}
	return p.WriteCloser.Close()
}

type rig struct {
	toHost     *io.PipeWriter // from the browser
	fromHost   *io.PipeReader // to the browser
	daemonIn   *bufio.Reader  // what the daemon gets
	daemonOut  *io.PipeWriter
	done       chan error
	connClosed chan struct{}
}

func start(t *testing.T) rig {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	upR, upW := io.Pipe()
	downR, downW := io.Pipe()
	r := rig{inW, outR, bufio.NewReader(upR), downW, make(chan error, 1), make(chan struct{})}
	go func() {
		r.done <- Run(context.Background(), inR, outW, func(context.Context) (io.ReadWriteCloser, error) {
			return pipes{downR, upW, r.connClosed}, nil
		})
	}()
	t.Cleanup(func() { inW.Close(); outR.Close(); upR.Close(); downW.Close() })
	return r
}

func frame(s string) []byte {
	return append(binary.NativeEndian.AppendUint32(nil, uint32(len(s))), s...)
}

func (r rig) wait(t *testing.T) error {
	t.Helper()
	select {
	case err := <-r.done:
		select {
		case <-r.connClosed:
		default:
			t.Error("the connection stayed open")
		}
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("the host did not end")
		return nil
	}
}

func message(size int) string {
	const head, tail = `{"type":"pong","x":"`, `"}`
	return head + strings.Repeat("a", size-len(head)-len(tail)) + tail
}

func TestLargestMessageBothWays(t *testing.T) {
	r := start(t)
	big := message(proto.MaxMessage)
	go r.toHost.Write(frame(big))
	if l, err := r.daemonIn.ReadString('\n'); err != nil || l != big+"\n" {
		t.Fatalf("daemon got %d bytes, %v", len(l), err)
	}
	go io.WriteString(r.daemonOut, big+"\n")
	got := make([]byte, 4+len(big))
	if _, err := io.ReadFull(r.fromHost, got); err != nil || !bytes.Equal(got, frame(big)) {
		t.Fatalf("browser got something else: %v", err)
	}
}

func TestTooLargeIsRefused(t *testing.T) {
	r := start(t)
	go r.toHost.Write(frame(message(proto.MaxMessage + 1)))
	if err := r.wait(t); !errors.Is(err, errTooLong) {
		t.Error(err)
	}
	r = start(t)
	go io.WriteString(r.daemonOut, message(proto.MaxMessage+1)+"\n")
	if err := r.wait(t); !errors.Is(err, proto.ErrMalformed) {
		t.Error(err)
	}
}

func TestOneMessageStaysOneLine(t *testing.T) {
	r := start(t)
	go r.toHost.Write(frame("{\n \"type\" : \"pong\",\r\n \"x\":\"\u2028 é\"}"))
	if l, _ := r.daemonIn.ReadString('\n'); l != "{\"type\":\"pong\",\"x\":\"\u2028 é\"}\n" {
		t.Errorf("%q", l)
	}
	go r.toHost.Write(frame("{}\n{\"type\":\"stop\"}")) // two in one
	if err := r.wait(t); err == nil {
		t.Error("accepted")
	}
}

func TestEndsWithEitherSide(t *testing.T) {
	r := start(t)
	r.toHost.Close()
	if err := r.wait(t); err != nil {
		t.Error(err)
	}
	r = start(t)
	r.daemonOut.Close()
	if err := r.wait(t); err != nil {
		t.Error(err)
	}
}

func TestDaemonMissing(t *testing.T) {
	var out bytes.Buffer
	err := Run(context.Background(), strings.NewReader(""), &out, func(context.Context) (io.ReadWriteCloser, error) {
		return nil, errors.New("no")
	})
	want := `{"type":"error","code":"daemon_unavailable","message":"Yggdrasil could not start."}`
	if err == nil || out.String() != string(frame(want)) {
		t.Errorf("%v %q", err, out.String())
	}
}

func TestStarted(t *testing.T) {
	for _, c := range []struct {
		args string
		want bool
	}{
		{"chrome-extension://migkhmnfcekklbgbjejiagpjiafcpdbh/", true},
		{"chrome-extension://migkhmnfcekklbgbjejiagpjiafcpdbh/ --parent-window=123", true},
		{"/home/me/.mozilla/native-messaging-hosts/yggdrasil_host.json agent-sign-in@yggdrasil", true},
		{"/x/yggdrasil_host.json other@example", false},
		{"/x/yggdrasil_host.json", false},
		{"/x/yggdrasil_host.json agent-sign-in@yggdrasil more", false},
		{"status", false},
		{"mcp --agent chrome-extension://x", false},
	} {
		if got := Started(strings.Fields(c.args)); got != c.want {
			t.Errorf("%s: %v", c.args, got)
		}
	}
	if Started(nil) {
		t.Error("no arguments")
	}
}
