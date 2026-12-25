// alert_test.go covers the controller's alert path: raise with the stamp
// file cooldown, the sink guard and the priority prefix of the log lines.
package control

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SirRenix/n5-fangov/internal/logfile"
)

// TestRaiseFutureStampExpired: a cooldown stamp that lies in the future
// (wall clock stepped back after it was written) does not silence the
// kind; the alert goes out, the log line appears and the stamp is
// rewritten with the current time.
func TestRaiseFutureStampExpired(t *testing.T) {
	dir := t.TempDir()
	future := time.Unix(1_789_500_000, 0).Add(2 * time.Hour).Unix()
	if err := os.WriteFile(filepath.Join(dir, "alert.temp"), []byte(strconv.FormatInt(future, 10)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, n5cfg(), func(o *Options) { o.RunDir = dir })
	h.cycles(1)
	h.sensors.get("k10temp").set(95000) // above critical 88
	h.cycles(1)
	h.expectMode("cpu", ModeCritical)
	if h.alerts.count("temp") != 1 {
		t.Fatalf("temp alerts = %d, want 1 (stamp from the future must not suppress)", h.alerts.count("temp"))
	}
	if !h.log.contains("ALERT[temp]") {
		t.Fatal("no ALERT[temp] log line")
	}
	b, err := os.ReadFile(filepath.Join(dir, "alert.temp"))
	if err != nil {
		t.Fatal(err)
	}
	// the alert went out in the cycle before the clock advanced by one interval
	if want := h.clock.now().Add(-h.c.interval()).Unix(); want >= future {
		t.Fatalf("test clock %d is not before the stamp %d", want, future)
	} else if got, _ := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); got != want {
		t.Errorf("stamp = %d, want %d (rewritten)", got, want)
	}
	// the normal cooldown still holds afterwards
	h.cycles(3)
	if h.alerts.count("temp") != 1 {
		t.Errorf("temp alerts after cooldown period = %d", h.alerts.count("temp"))
	}
	h.clock.advance(31 * time.Minute)
	h.cycles(1)
	if h.alerts.count("temp") != 2 {
		t.Errorf("temp alerts after the cooldown = %d, want 2", h.alerts.count("temp"))
	}
}

// TestRaiseInMemoryCooldownIsTimeDifference: the in-memory cooldown is the
// difference of the Options.Now readings (monotonic with the real clock,
// so a wall clock step in production changes nothing); a fake clock that
// steps back reads as "expired", never as "silenced until the wall clock
// catches up" — the failure mode the stamp file had.
func TestRaiseInMemoryCooldownIsTimeDifference(t *testing.T) {
	h := newHarness(t, n5cfg(), nil)
	h.cycles(1)
	h.sensors.get("k10temp").set(95000)
	h.cycles(1)
	if h.alerts.count("temp") != 1 {
		t.Fatalf("temp alerts = %d", h.alerts.count("temp"))
	}
	h.cycles(3)
	if h.alerts.count("temp") != 1 {
		t.Errorf("alert repeated inside the cooldown: %d", h.alerts.count("temp"))
	}
	h.clock.advance(-3 * time.Hour) // a stepped-back fake clock: expired, not silenced
	h.cycles(1)
	if h.alerts.count("temp") != 2 {
		t.Errorf("alert silenced after a backwards step: %d", h.alerts.count("temp"))
	}
	h.cycles(2)
	if h.alerts.count("temp") != 2 {
		t.Errorf("alert repeated inside the new cooldown: %d", h.alerts.count("temp"))
	}
}

// TestAlertStampWriteErrorLoggedOnce: an unwritable stamp is logged once
// and the alert still goes out.
func TestAlertStampWriteErrorLoggedOnce(t *testing.T) {
	dir := t.TempDir()
	h := newHarness(t, n5cfg(), func(o *Options) { o.RunDir = dir })
	h.cycles(1)
	// the stamp path is a directory now: WriteFile fails
	if err := os.Mkdir(filepath.Join(dir, "alert.temp"), 0o755); err != nil {
		t.Fatal(err)
	}
	h.sensors.get("k10temp").set(95000)
	h.cycles(1)
	h.clock.advance(31 * time.Minute)
	h.cycles(1)
	if h.alerts.count("temp") != 2 {
		t.Fatalf("temp alerts = %d, want 2", h.alerts.count("temp"))
	}
	if n := h.log.count("alert stamp "); n != 1 {
		t.Errorf("stamp error lines = %d, want 1:\n%s", n, strings.Join(h.log.lines, "\n"))
	}
}

// failSink reports a delivery failure while fail is set.
type failSink struct {
	fakeAlerter
	fail bool
}

func (s *failSink) Send(kind, msg string) error {
	s.Alert(kind, msg)
	if s.fail {
		return errors.New("no route to mail server")
	}
	return nil
}

// TestFailedAlertRetried (#72): an alert that was not delivered blocks its
// kind for alertRetry, not for the whole cooldown, also across a restart
// (stamp file), and does not count as the last delivered one; a delivered
// alert starts the full cooldown.
func TestFailedAlertRetried(t *testing.T) {
	dir := t.TempDir()
	sink := &failSink{fail: true}
	h := newHarness(t, n5cfg(), func(o *Options) { o.RunDir = dir })
	h.c.alert = sink
	h.cycles(1)
	h.sensors.get("k10temp").set(95000)
	h.cycles(1)
	if n := sink.count("temp"); n != 1 {
		t.Fatalf("attempts = %d, want 1", n)
	}
	if !h.log.contains("alert: no route to mail server") {
		t.Error("failure not logged")
	}
	h.cycles(6) // one minute: a broken transport is not started every cycle
	if n := sink.count("temp"); n != 1 {
		t.Errorf("attempts inside alertRetry = %d, want 1", n)
	}
	if ts, ok := h.c.Snapshot().Alerts["temp"]; ok {
		t.Errorf("snapshot names a lost alert as delivered (%d)", ts)
	}
	// a daemon restarted now takes the shortened stamp over
	h2 := newHarness(t, n5cfg(), func(o *Options) { o.RunDir = dir })
	h2.clock.t = h.clock.now().Add(alertRetry)
	h2.sensors.get("k10temp").set(95000)
	h2.cycles(1)
	if n := h2.alerts.count("temp"); n != 1 {
		t.Errorf("after a restart: %d alerts, want 1", n)
	}
	sink.fail = false
	h.clock.advance(alertRetry)
	h.cycles(1)
	if n := sink.count("temp"); n != 2 {
		t.Fatalf("attempts after alertRetry = %d, want 2", n)
	}
	h.clock.advance(20 * time.Minute)
	h.cycles(1)
	if n := sink.count("temp"); n != 2 {
		t.Errorf("a delivered alert was repeated inside the cooldown: %d", n)
	}
}

// panicSink panics on delivery (a sink that breaks the "never panic" rule).
type panicSink struct{ n int }

func (p *panicSink) Alert(string, string) {
	p.n++
	panic("sink exploded")
}

// TestAlertSinkPanicRecovered: a panicking sink costs the alert, not the
// loop (asynchronous delivery path).
func TestAlertSinkPanicRecovered(t *testing.T) {
	sink := &panicSink{}
	h := newHarness(t, n5cfg(), func(o *Options) { o.SyncAlerts = false })
	h.c.alert = sink
	h.cycles(1)
	h.sensors.get("k10temp").set(95000)
	h.cycles(1)
	deadline := time.Now().Add(5 * time.Second)
	for !h.log.contains("alert sink panicked") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !h.log.contains("alert sink panicked delivering temp") {
		t.Fatalf("panic not recovered/logged:\n%s", strings.Join(h.log.lines, "\n"))
	}
	h.cycles(1) // the loop is still alive
	h.expectMode("cpu", ModeCritical)
}

// TestAlertLinesCarryPriorityPrefix: ALERT lines start with the journald
// error prefix; the file writer strips it.
func TestAlertLinesCarryPriorityPrefix(t *testing.T) {
	h := newHarness(t, n5cfg(), nil)
	h.cycles(1)
	h.sensors.get("k10temp").set(95000)
	h.cycles(1)
	found := false
	for _, l := range h.log.lines {
		if strings.HasPrefix(l, logfile.PrefixErr+"ALERT[temp]") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no prefixed ALERT line:\n%s", strings.Join(h.log.lines, "\n"))
	}
	if got := string(logfile.StripPrefix([]byte("<3>ALERT[x]: y"))); got != "ALERT[x]: y" {
		t.Errorf("StripPrefix = %q", got)
	}
	if got := string(logfile.StripPrefix([]byte("<x>not a prefix"))); got != "<x>not a prefix" {
		t.Errorf("StripPrefix altered %q", got)
	}
}

// TestTempAlertNamesCriticalChannel: the text names the critical channels
// before the temperatures of all, so the alerts of two channels differ.
func TestTempAlertNamesCriticalChannel(t *testing.T) {
	h := newHarness(t, n5cfg(), nil)
	h.cycles(1)
	h.sensors.get("k10temp").set(95000)
	h.cycles(1)
	h.sensors.get("k10temp").set(40000)
	h.sensors.get("nvme:max").set(80000)
	h.clock.advance(31 * time.Minute) // past the cooldown
	h.cycles(1)
	h.alerts.mu.Lock()
	defer h.alerts.mu.Unlock()
	var got []string
	for i, k := range h.alerts.kinds {
		if k == "temp" {
			got = append(got, h.alerts.msgs[i])
		}
	}
	if len(got) != 2 {
		t.Fatalf("temp alerts = %q, want 2", got)
	}
	for i, want := range []string{"reached on cpu: ", "reached on ssd: "} {
		if !strings.Contains(got[i], want) {
			t.Errorf("alert %d = %q, want %q in it", i, got[i], want)
		}
	}
}
