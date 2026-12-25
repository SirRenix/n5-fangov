package logfile

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// gateWriter blocks every Write until open is closed (a hanging disk).
type gateWriter struct {
	open chan struct{}
	mu   sync.Mutex
	buf  bytes.Buffer
}

func (g *gateWriter) Write(p []byte) (int, error) {
	<-g.open
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.buf.Write(p)
}

func (g *gateWriter) String() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.buf.String()
}

// Lines arrive in order, all of them, before Close returns; the caller may
// reuse its buffer; a Write after Close is harmless.
func TestAsyncOrderAndClose(t *testing.T) {
	g := &gateWriter{open: make(chan struct{})}
	close(g.open)
	a := NewAsync(g, 0)
	var want strings.Builder
	buf := make([]byte, 0, 32)
	for i := 0; i < 200; i++ {
		buf = append(buf[:0], fmt.Sprintf("line %d\n", i)...)
		want.Write(buf)
		if n, err := a.Write(buf); n != len(buf) || err != nil {
			t.Fatalf("Write = %d, %v", n, err)
		}
	}
	if !a.Close(10 * time.Second) {
		t.Fatal("Close timed out")
	}
	if g.String() != want.String() {
		t.Errorf("content differs:\n%s", g.String())
	}
	if n, err := a.Write([]byte("late\n")); n != 5 || err != nil {
		t.Errorf("Write after Close = %d, %v", n, err)
	}
	if !a.Close(time.Second) {
		t.Error("second Close")
	}
}

// A file that does not take lines blocks neither Write nor Close; lines
// beyond the queue are counted and reported when it takes lines again.
func TestAsyncHangingFile(t *testing.T) {
	g := &gateWriter{open: make(chan struct{})}
	a := NewAsync(g, 4)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 50; i++ {
			_, _ = a.Write([]byte(fmt.Sprintf("line %d\n", i)))
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Write blocks on a hanging file")
	}
	if a.Close(20 * time.Millisecond) {
		t.Fatal("Close reports success while the file hangs")
	}
	close(g.open)
	if !a.Close(10 * time.Second) {
		t.Fatal("queue not drained")
	}
	out := g.String()
	if !strings.HasPrefix(out, "line 0\nline 1\n") || !strings.HasSuffix(out, "dropped while the file did not take them (they are in the journal)\n") {
		t.Errorf("output:\n%s", out)
	}
}
