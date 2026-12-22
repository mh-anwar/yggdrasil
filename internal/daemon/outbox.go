package daemon

import (
	"io"
	"sync"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/ipc"
)

const maxWaiting = 1000 // messages for a peer that does not read

// outbox writes messages in order without ever making the sender wait, so
// that one stuck peer cannot hold up another.
type outbox struct {
	rw   io.WriteCloser
	wake chan struct{}
	done chan struct{}

	mu        sync.Mutex
	lines     [][]byte
	finishing bool
	deadline  *time.Timer
}

func newOutbox(rw io.WriteCloser) *outbox {
	o := &outbox{rw: rw, wake: make(chan struct{}, 1), done: make(chan struct{})}
	go o.run()
	return o
}

// put takes ownership of line.
func (o *outbox) put(line []byte) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.finishing {
		return
	}
	if len(o.lines) >= maxWaiting {
		o.finishing, o.lines = true, nil
		o.rw.Close()
	} else {
		o.lines = append(o.lines, line)
	}
	o.poke()
}

// finish closes the connection once everything is written, or soon.
func (o *outbox) finish() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.finishing {
		o.finishing = true
		o.deadline = time.AfterFunc(flushTime, func() { o.rw.Close() })
	}
	o.poke()
}

func (o *outbox) poke() {
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

func (o *outbox) run() {
	defer close(o.done)
	defer o.rw.Close()
	for {
		o.mu.Lock()
		lines, last := o.lines, o.finishing
		o.lines = nil
		o.mu.Unlock()
		for _, l := range lines {
			err := ipc.WriteLine(o.rw, l)
			clear(l) // it may have held a secret
			if err != nil {
				o.rw.Close() // the reader notices and calls finish
			}
		}
		if last {
			o.mu.Lock()
			if o.deadline != nil {
				o.deadline.Stop()
			}
			o.mu.Unlock()
			return
		}
		if len(lines) == 0 {
			<-o.wake
		}
	}
}
