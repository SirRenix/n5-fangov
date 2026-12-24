package main

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

// swapListen replaces the web listener's opener for one test.
func swapListen(t *testing.T, fn func(string) (net.Listener, error)) {
	t.Helper()
	old := listenTCP
	listenTCP = fn
	t.Cleanup(func() { listenTCP = old })
}

// TestRetryListen: the address of [web] listen may come up after the
// daemon (boot). The listener is taken as soon as it can be opened; the
// alert goes out once and only after the grace period.
func TestRetryListen(t *testing.T) {
	noAddr := errors.New("bind: cannot assign requested address")
	var calls, alerts atomic.Int32
	failFor := func(n int32) func(string) (net.Listener, error) {
		return func(string) (net.Listener, error) {
			if calls.Add(1) <= n {
				return nil, noAddr
			}
			return net.Listen("tcp", "127.0.0.1:0")
		}
	}
	count := func(err error) {
		if !errors.Is(err, noAddr) {
			t.Errorf("alert with %v", err)
		}
		alerts.Add(1)
	}

	swapListen(t, failFor(3))
	r := listenRetry{first: time.Millisecond, max: 2 * time.Millisecond, alertAfter: time.Hour}
	ln := retryListen(context.Background(), "192.0.2.10:8010", r, count)
	if ln == nil {
		t.Fatal("no listener")
	}
	_ = ln.Close()
	if calls.Load() != 4 || alerts.Load() != 0 {
		t.Errorf("%d attempts, %d alerts; want 4 and none within the grace period", calls.Load(), alerts.Load())
	}

	calls.Store(0)
	r.alertAfter = 0
	if ln = retryListen(context.Background(), "192.0.2.10:8010", r, count); ln == nil {
		t.Fatal("no listener")
	}
	_ = ln.Close()
	if alerts.Load() != 1 {
		t.Errorf("%d alerts for one outage, want 1", alerts.Load())
	}

	// a stop during the pause ends the retry at once
	swapListen(t, func(string) (net.Listener, error) { return nil, noAddr })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan net.Listener, 1)
	go func() {
		done <- retryListen(ctx, "192.0.2.10:8010", listenRetry{first: time.Hour, max: time.Hour}, count)
	}()
	cancel()
	select {
	case ln := <-done:
		if ln != nil {
			t.Error("a listener after the stop")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("retry did not end with the context")
	}
}
