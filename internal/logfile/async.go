package logfile

import (
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"
)

// AsyncDepth is how many lines Async keeps while the file does not take
// them: hours of a normal log.
const AsyncDepth = 1024

// Async hands every Write to w on its own goroutine, in order. The daemon
// logs from inside the regulation cycle, and a file write blocks when the
// disk hangs; the journal copy of the line does not go through here. When
// the queue is full, further lines are dropped and counted; the file says
// how many as soon as it takes lines again.
type Async struct {
	w       io.Writer
	ch      chan []byte
	done    chan struct{}
	dropped atomic.Int64

	mu     sync.RWMutex // closed vs. a send on ch
	closed bool
}

// NewAsync starts the writer goroutine for w. depth < 1 means AsyncDepth.
func NewAsync(w io.Writer, depth int) *Async {
	if depth < 1 {
		depth = AsyncDepth
	}
	a := &Async{w: w, ch: make(chan []byte, depth), done: make(chan struct{})}
	go a.run()
	return a
}

func (a *Async) run() {
	defer close(a.done)
	for p := range a.ch {
		_, _ = a.w.Write(p) // the Writer reports its own failures (stderr)
		if len(a.ch) > 0 {
			continue // the dropped lines came after the queued ones
		}
		if n := a.dropped.Swap(0); n > 0 {
			_, _ = Timestamped(a.w).Write([]byte(fmt.Sprintf("log file: %d line(s) dropped while the file did not take them (they are in the journal)\n", n)))
		}
	}
}

// Write queues a copy of p and never blocks. It always reports success: a
// dropped line is counted, and after Close lines go nowhere.
func (a *Async) Write(p []byte) (int, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.closed {
		return len(p), nil
	}
	select {
	case a.ch <- append([]byte(nil), p...):
	default:
		a.dropped.Add(1)
	}
	return len(p), nil
}

// Close stops taking lines and waits up to wait for the queued ones. false:
// the file still does not take them; w must not be closed then (that would
// block as well).
func (a *Async) Close(wait time.Duration) bool {
	a.mu.Lock()
	if !a.closed {
		a.closed = true
		close(a.ch)
	}
	a.mu.Unlock()
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-a.done:
		return true
	case <-t.C:
		return false
	}
}
