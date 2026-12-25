package alert

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestRing(t *testing.T) {
	l := &recLogger{}
	path := filepath.Join(t.TempDir(), "alerts.json")
	inner := &recLogger{}
	r := NewRing(&Log{Logger: inner}, path, l)
	clock := time.Unix(1_789_500_000, 0)
	r.now = func() time.Time { clock = clock.Add(time.Second); return clock }
	if r.Name() != EffectiveLog || len(r.Recent(10)) != 0 {
		t.Errorf("fresh ring: %s %v", r.Name(), r.Recent(10))
	}
	r.Alert("stall", "one")
	if err := r.Send("test", "two"); err != nil {
		t.Errorf("send: %v", err)
	}
	got := r.Recent(10)
	if len(got) != 2 || got[0].Kind != "test" || got[1].Kind != "stall" || got[0].TS <= got[1].TS {
		t.Errorf("newest first: %+v", got)
	}
	if len(inner.lines) != 2 {
		t.Errorf("delivery through the wrapped sink: %v", inner.lines)
	}
	if last := r.Last(); last["test"] != got[0].TS || last["stall"] != got[1].TS {
		t.Errorf("Last: %v", last)
	}
	if n := len(r.Recent(1)); n != 1 {
		t.Errorf("Recent(1): %d", n)
	}
	// mirror file: 0600, reloaded by a new ring
	if runtime.GOOS != "windows" {
		if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("mirror: %v %v", err, st)
		}
	}
	r2 := NewRing(&Log{Logger: &recLogger{}}, path, l)
	if again := r2.Recent(0); len(again) != 2 || again[0].Msg != "two" {
		t.Errorf("reload: %+v", again)
	}
	// overflow keeps the newest RingSize
	for i := 0; i < RingSize+5; i++ {
		r.Alert("temp", "n")
	}
	if all := r.Recent(0); len(all) != RingSize || all[len(all)-1].Kind != "temp" {
		t.Errorf("overflow: %d oldest=%s", len(all), all[len(all)-1].Kind)
	}
	// delivery error passes through; the record is kept anyway
	r3 := NewRing(&brokenSink{}, "", nil)
	if err := r3.Send("test", "x"); err == nil || len(r3.Recent(0)) != 1 {
		t.Errorf("failing sink: %v %v", err, r3.Recent(0))
	}
	// unwritable mirror: logged once, memory continues
	if runtime.GOOS != "windows" {
		r4 := NewRing(&Log{Logger: &recLogger{}}, filepath.Join(t.TempDir(), "missing", "alerts.json"), l)
		r4.Alert("a", "1")
		r4.Alert("a", "2")
		n := 0
		for _, ln := range l.lines {
			if strings.Contains(ln, "history kept in memory only") {
				n++
			}
		}
		if n != 1 || len(r4.Recent(0)) != 2 {
			t.Errorf("unwritable mirror: warned %d times, %d records", n, len(r4.Recent(0)))
		}
	}
}

// failingSink is a Sender whose delivery always fails.
type failingSink struct{ n int }

func (s *failingSink) Name() string { return "failing" }

func (s *failingSink) Alert(kind, msg string) {
	_ = s.Send(kind, msg)
}

func (s *failingSink) Send(kind, msg string) error {
	s.n++
	return errors.New("mail: exit status 127")
}

// TestRingRecordsDeliveryError: a record of a failed delivery carries the
// error text; a delivered one has none; Alert logs the failure.
func TestRingRecordsDeliveryError(t *testing.T) {
	l := &recLogger{}
	sink := &failingSink{}
	r := NewRing(sink, "", l)
	r.now = func() time.Time { return time.Unix(1_789_500_000, 0) }
	r.Alert("stall", "fan stopped")
	if err := r.Send("temp", "hot"); err == nil {
		t.Fatal("Send returned nil for a failing sink")
	}
	recs := r.Recent(0)
	if len(recs) != 2 || sink.n != 2 {
		t.Fatalf("records = %d, deliveries = %d", len(recs), sink.n)
	}
	for _, rec := range recs {
		if rec.Error != "mail: exit status 127" || rec.TS != 1_789_500_000 {
			t.Errorf("record %+v lacks the delivery error", rec)
		}
	}
	if len(l.lines) != 1 || l.lines[0] != "alert: mail: exit status 127" {
		t.Errorf("Alert log = %v", l.lines)
	}
	ok := NewRing(&Log{Logger: &recLogger{}}, "", nil)
	ok.Alert("stall", "fan stopped")
	if rec := ok.Recent(1)[0]; rec.Error != "" || rec.Kind != "stall" {
		t.Errorf("delivered record = %+v", rec)
	}
	none := NewRing(nil, "", nil)
	if err := none.SendCtx(context.Background(), "test", "x"); err == nil || none.Recent(1)[0].Error == "" {
		t.Errorf("no sink: err=%v rec=%+v", err, none.Recent(1))
	}
}

func TestRingIDsAndAck(t *testing.T) {
	path := filepath.Join(t.TempDir(), "alerts.json")
	r := NewRing(&Log{Logger: &recLogger{}}, path, nil)
	clock := time.Unix(1_789_500_000, 0)
	r.now = func() time.Time { clock = clock.Add(time.Second); return clock }
	r.Alert("stall", "a")
	r.Alert("temp", "b")
	r.Alert("stall", "c")
	got := r.Recent(0)
	if got[0].ID != 3 || got[1].ID != 2 || got[2].ID != 1 {
		t.Fatalf("ids in arrival order: %+v", got)
	}
	if r.Open() != 3 {
		t.Errorf("open: %d", r.Open())
	}
	if n, unknown := r.Ack([]uint64{1, 99}, "user:admin"); n != 0 || len(unknown) != 1 || unknown[0] != 99 {
		t.Errorf("unknown id acknowledges nothing: %d %v", n, unknown)
	}
	if r.Open() != 3 {
		t.Errorf("open after a rejected ack: %d", r.Open())
	}
	if n, unknown := r.Ack([]uint64{1}, "user:admin"); n != 1 || unknown != nil {
		t.Errorf("ack 1: %d %v", n, unknown)
	}
	first := r.Recent(0)[2]
	if first.AckTS == 0 || first.AckBy != "user:admin" {
		t.Errorf("ack fields: %+v", first)
	}
	// a second acknowledgement keeps the first one
	if n, _ := r.Ack([]uint64{1}, "cli"); n != 0 || r.Recent(0)[2].AckBy != "user:admin" {
		t.Errorf("re-ack: %d %+v", n, r.Recent(0)[2])
	}
	// a new alert of an acknowledged kind is open
	r.Alert("stall", "d")
	if r.Recent(1)[0].AckTS != 0 || r.Recent(1)[0].ID != 4 {
		t.Errorf("new alert: %+v", r.Recent(1)[0])
	}
	// all up to the id the caller saw: the newer alert stays open
	if n := r.AckUpTo(3, "token:ha"); n != 2 {
		t.Errorf("AckUpTo(3): %d", n)
	}
	if r.Open() != 1 || r.Recent(1)[0].AckTS != 0 {
		t.Errorf("after AckUpTo: open %d, newest %+v", r.Open(), r.Recent(1)[0])
	}
	// state and ids survive a restart; numbering continues
	r2 := NewRing(&Log{Logger: &recLogger{}}, path, nil)
	if r2.Open() != 1 || r2.Recent(0)[3].AckBy != "user:admin" {
		t.Errorf("reload: open %d %+v", r2.Open(), r2.Recent(0))
	}
	r2.Alert("temp", "e")
	if id := r2.Recent(1)[0].ID; id != 5 {
		t.Errorf("id after reload: %d", id)
	}
}

func TestRingLoadsFileWithoutIDs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "alerts.json")
	old := `[{"ts":1789500001,"kind":"restart","msg":"a"},{"ts":1789500002,"kind":"driver","msg":"b","error":"x"}]`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	r := NewRing(&Log{Logger: &recLogger{}}, path, nil)
	got := r.Recent(0)
	if len(got) != 2 || got[0].ID != 2 || got[0].Kind != "driver" || got[1].ID != 1 || r.Open() != 2 {
		t.Fatalf("legacy file numbered in file order, all open: %+v", got)
	}
	r.Alert("stall", "c")
	if id := r.Recent(1)[0].ID; id != 3 {
		t.Errorf("next id: %d", id)
	}
}

func TestRingAckEvictedID(t *testing.T) {
	r := NewRing(&Log{Logger: &recLogger{}}, "", nil)
	for i := 0; i < RingSize+1; i++ {
		r.Alert("temp", "n")
	}
	if _, unknown := r.Ack([]uint64{1}, "cli"); len(unknown) != 1 {
		t.Errorf("evicted id must be unknown: %v", unknown)
	}
}

// SetOnRecord sees every new record with its ID, after it is stored.
func TestRingOnRecord(t *testing.T) {
	r := NewRing(&Log{Logger: &recLogger{}}, "", nil)
	var seen []Record
	r.SetOnRecord(func(rec Record) {
		seen = append(seen, rec)
		if len(r.Recent(0)) != len(seen) { // stored before the hook, lock released
			t.Errorf("hook ran before the store")
		}
	})
	r.Alert("stall", "a")
	_ = r.Send("test", "b")
	if len(seen) != 2 || seen[0].ID != 1 || seen[1].Kind != "test" || seen[1].ID != 2 {
		t.Fatalf("hook saw %+v", seen)
	}
}

// brokenSink fails every delivery until ok is set.
type brokenSink struct{ ok bool }

func (f *brokenSink) Name() string         { return "fail" }
func (f *brokenSink) Alert(kind, m string) { _ = f.Send(kind, m) }
func (f *brokenSink) Send(string, string) error {
	if f.ok {
		return nil
	}
	return errors.New("read-only file system")
}

// TestRingContinuesFailedAlert: the tries of an alert that cannot be
// delivered are one record with a count, so they do not push the older
// records out and mark the event log once. Another text, a test alert, a
// delivery, an acknowledgement and a long pause start a new record.
func TestRingContinuesFailedAlert(t *testing.T) {
	sink := &brokenSink{}
	r := NewRing(sink, "", nil)
	now := time.Unix(1_790_000_000, 0)
	r.now = func() time.Time { return now }
	marks := 0
	r.SetOnRecord(func(Record) { marks++ })
	r.Alert("stall", "hdd stalled")
	for i := 0; i < 200; i++ {
		now = now.Add(2 * time.Minute)
		r.Alert("temp", fmt.Sprintf("cpu (pwm1) at %d.5 C, critical 88", 90+i%5))
	}
	recs := r.Recent(0)
	if len(recs) != 2 || recs[1].Kind != "stall" || marks != 2 {
		t.Fatalf("%d records, %d marks: %+v", len(recs), marks, recs)
	}
	m := recs[0]
	if m.ID != 2 || m.Attempts != 200 || m.LastTS != now.Unix() || m.TS != now.Add(-199*2*time.Minute).Unix() || m.Msg != "cpu (pwm1) at 90.5 C, critical 88" || m.Error == "" {
		t.Errorf("continued record: %+v", m)
	}
	if got := r.Last()["temp"]; got != now.Unix() {
		t.Errorf("Last: %d, want the latest try %d", got, now.Unix())
	}
	n := 2
	fresh := func(what, kind, msg string) {
		t.Helper()
		r.Alert(kind, msg)
		if n++; len(r.Recent(0)) != n {
			t.Fatalf("%s: %d records, want %d", what, len(r.Recent(0)), n)
		}
	}
	fresh("another channel", "temp", "ssd (pwm2) at 90.5 C, critical 88")
	fresh("test alert", "test", "x")
	fresh("second test alert", "test", "x")
	now = now.Add(retryWindow + time.Second)
	fresh("after a long pause", "temp", "cpu (pwm1) at 91.5 C, critical 88")
	r.AckUpTo(1<<62, "cli")
	fresh("after an acknowledgement", "temp", "cpu (pwm1) at 91.5 C, critical 88")
	sink.ok = true
	fresh("delivered", "temp", "cpu (pwm1) at 91.5 C, critical 88")
	sink.ok = false
	fresh("failed after a delivery", "temp", "cpu (pwm1) at 91.5 C, critical 88")
}
