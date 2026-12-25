// Package history is the tiered history store behind the dashboard charts
// (DESIGN.md "History"): one raw point per regulation cycle for 2 h, 1-min
// means for 24 h, 5-min means for 7 d, persisted as JSON in the state
// directory and exported as CSV. The controller pushes one point per
// cycle; the web layer reads a tier by span.
package history

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/SirRenix/n5-fangov/internal/fsutil"
)

// Point is one history entry: the channel series by channel name and the
// watched dashboard sensors by id. control.HistoryPoint is an alias of it.
type Point struct {
	TS   int64              `json:"ts"`
	Temp map[string]float64 `json:"temp"` // degrees C by channel name
	Duty map[string]int     `json:"duty"`
	RPM  map[string]int     `json:"rpm"`
	// Extra holds the watched dashboard sensors ([dashboard].sensors) by
	// id, degrees C; absent ids could not be read that cycle.
	Extra map[string]float64 `json:"extra,omitempty"`
	// Assist holds the assist boost added to a channel's target by
	// channel name; a channel without a boost (0) is absent, and so is the
	// map when no channel carried one. A 0.6 file has none; 0.6 ignores it.
	Assist map[string]int `json:"assist,omitempty"`
}

// Tier spans and bucket widths.
const (
	RawSpan    = 2 * time.Hour
	Min1Span   = 24 * time.Hour
	Min1Bucket = time.Minute
	Min5Span   = 7 * 24 * time.Hour
	Min5Bucket = 5 * time.Minute

	// saveMode is the file mode of history.json (it names the operator's
	// sensors and hardware).
	saveMode = 0o600
	// format is the file format version.
	format = 1

	// ahead is how far a point may lie after the present and still count
	// as current (one 5-min bucket): Range hides later ones, and a point
	// this much before the newest one says the clock was set back.
	ahead = int64(Min5Bucket / time.Second)
)

// RawCapacity is the number of raw points kept for interval: RawSpan /
// interval, at least 1.
func RawCapacity(interval time.Duration) int {
	if interval <= 0 {
		return 1
	}
	n := int(RawSpan / interval)
	if n < 1 {
		n = 1
	}
	return n
}

// Store keeps the three tiers. All methods are safe for concurrent use.
type Store struct {
	// saveMu orders the saves (the loop's background one, Stop's last one):
	// the snapshot is taken under it, so the last save to run writes the
	// newest points. Never taken by Push or Range: a hanging disk holds a
	// Save, not the regulation loop.
	saveMu   sync.Mutex
	mu       sync.Mutex
	path     string // "" = memory only
	interval time.Duration
	now      func() time.Time
	logf     func(string, ...any)

	raw    []Point // oldest first
	rawCap int
	min1   tier
	min5   tier

	// from and to are the first and the newest timestamp this process
	// pushed (0: none yet), see dropAheadLocked.
	from, to int64

	// saveFailed: the unwritable state dir was logged once; later
	// failures stay silent (the store keeps running in memory).
	saveFailed bool
}

// New creates a store for a regulation interval and loads path (Load).
// An empty path keeps the store in memory. now and logf may be nil.
func New(path string, interval time.Duration, now func() time.Time, logf func(string, ...any)) *Store {
	if now == nil {
		now = time.Now
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	s := &Store{
		path:     path,
		interval: interval,
		now:      now,
		logf:     logf,
		rawCap:   RawCapacity(interval),
		min1:     tier{bucket: int64(Min1Bucket / time.Second), span: Min1Span, capacity: int(Min1Span / Min1Bucket)},
		min5:     tier{bucket: int64(Min5Bucket / time.Second), span: Min5Span, capacity: int(Min5Span / Min5Bucket)},
	}
	s.Load()
	return s
}

// SetInterval follows a reload that changed [daemon].interval: the raw
// capacity is recomputed and the raw tier trimmed.
func (s *Store) SetInterval(interval time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.interval = interval
	s.rawCap = RawCapacity(interval)
	s.raw = trimFar(s.raw, s.rawCap, s.now().Unix())
}

// RawCap returns the raw tier's capacity (tests).
func (s *Store) RawCap() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rawCap
}

// Push records one point (called by the controller once per cycle). The
// point's maps are copied. The tiers stay ordered by time when the clock
// is set back; the points this process recorded ahead of the corrected
// time are dropped, points from before its start are kept (Range hides
// them until their time comes, see dropAheadLocked).
func (s *Store) Push(p Point) {
	p = clonePoint(p)
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.to == 0:
		s.from, s.to = p.TS, p.TS
	case p.TS < s.to-ahead:
		s.dropAheadLocked(p.TS)
		s.from, s.to = min(s.from, p.TS), p.TS
	default:
		s.to = max(s.to, p.TS)
	}
	s.raw = trimFar(insert(s.raw, p), s.rawCap, p.TS)
	s.min1.push(p)
	s.min5.push(p)
}

// dropAheadLocked removes what this process recorded later than now: its
// clock ran ahead and was set back, so those timestamps are wrong. A point
// from before the start is not judged: at a boot with a dead clock battery
// the present is wrong and the stored history right.
func (s *Store) dropAheadLocked(now int64) {
	drop := func(from int64) func(Point) bool {
		lo, hi := max(from, now+1), s.to
		return func(p Point) bool { return p.TS >= lo && p.TS <= hi }
	}
	s.raw = slices.DeleteFunc(s.raw, drop(s.from))
	for _, t := range []*tier{&s.min1, &s.min5} {
		t.closeOpen(now)
		// a bucket carries its start, which lies before the first point
		t.pts = slices.DeleteFunc(t.pts, drop(t.bucketStart(s.from)))
	}
}

// insert puts p into pts at its place by time (after an equal one).
func insert(pts []Point, p Point) []Point {
	i := len(pts)
	for i > 0 && pts[i-1].TS > p.TS {
		i--
	}
	return slices.Insert(pts, i, p)
}

// trimFar cuts pts (oldest first) to capacity, dropping the points
// farthest from now: normally the oldest, after a clock step back the ones
// far ahead, so they never push the present out.
func trimFar(pts []Point, capacity int, now int64) []Point {
	lo, hi := 0, len(pts)
	for hi-lo > capacity {
		if now-pts[lo].TS >= pts[hi-1].TS-now {
			lo++
		} else {
			hi--
		}
	}
	return append(pts[:0], pts[lo:hi]...)
}

// Range returns the points of the last span (tier by span: ≤ RawSpan raw,
// ≤ Min1Span 1-min means, else 5-min means) with ts > since, oldest
// first, as copies. The open bucket of an averaged tier is included with
// its running mean; points ahead of the present (a clock set back) are not.
func (s *Store) Range(span time.Duration, since int64) []Point {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	cut := now.Add(-span).Unix()
	var src []Point
	switch {
	case span <= RawSpan:
		src = s.raw
	case span <= Min1Span:
		src = s.min1.all()
	default:
		src = s.min5.all()
	}
	out := make([]Point, 0, len(src))
	for _, p := range src {
		if p.TS >= cut && p.TS > since && p.TS <= now.Unix()+ahead {
			out = append(out, clonePoint(p))
		}
	}
	return out
}

// file is the on-disk layout of history.json.
type file struct {
	Format   int     `json:"format"`
	Interval string  `json:"interval"`
	Raw      []Point `json:"raw"`
	Min1     []Point `json:"min1"`
	Min5     []Point `json:"min5"`
}

// Save writes the store to its file (atomic, 0600). The open buckets are
// written with their running means; Load rebuilds them from the raw
// tier. A memory-only store returns nil. The first write failure is
// logged; the store keeps running in memory.
func (s *Store) Save() error {
	if s.path == "" {
		return nil
	}
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	s.mu.Lock()
	f := file{Format: format, Interval: s.interval.String(), Raw: s.raw, Min1: s.min1.all(), Min5: s.min5.all()}
	if f.Raw == nil {
		f.Raw = []Point{}
	}
	data, err := json.Marshal(f)
	s.mu.Unlock()
	if err == nil {
		err = fsutil.WriteAtomic(s.path, data, saveMode)
	}
	if err != nil {
		s.mu.Lock()
		first := !s.saveFailed
		s.saveFailed = true
		s.mu.Unlock()
		if first {
			s.logf("history: cannot write %s: %v (history kept in memory only)", s.path, err)
		}
		return err
	}
	return nil
}

// Load replaces the store's content with the file's. A missing or corrupt
// file leaves the store empty with one log line; points older than their
// tier are dropped; an open bucket is rebuilt from the raw points that
// fall into it.
func (s *Store) Load() {
	if s.path == "" {
		return
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.logf("history: no %s yet, starting empty", s.path)
		} else {
			s.logf("history: cannot read %s: %v, starting empty", s.path, err)
		}
		return
	}
	var f file
	if err := json.Unmarshal(data, &f); err != nil || f.Format != format {
		if err == nil {
			err = fmt.Errorf("format %d, want %d", f.Format, format)
		}
		s.logf("history: %s unusable (%v), starting empty", s.path, err)
		return
	}
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.raw = trimFar(keepSince(f.Raw, now.Add(-RawSpan).Unix()), s.rawCap, now.Unix())
	s.min1.load(f.Min1, now, s.raw)
	s.min5.load(f.Min5, now, s.raw)
	s.logf("history: loaded %s (%d raw, %d 1-min, %d 5-min points kept)", s.path, len(s.raw), len(s.min1.pts), len(s.min5.pts))
}

// keepSince returns the points with ts >= cut, oldest first (a file of an
// older version may be out of order after a clock step).
func keepSince(pts []Point, cut int64) []Point {
	out := make([]Point, 0, len(pts))
	for _, p := range pts {
		if p.TS >= cut {
			out = append(out, normalise(p))
		}
	}
	slices.SortStableFunc(out, func(a, b Point) int { return cmp.Compare(a.TS, b.TS) })
	return out
}

// normalise gives a decoded point non-nil channel maps (the encoder
// writes {} for them, a hand-edited file may not).
func normalise(p Point) Point {
	if p.Temp == nil {
		p.Temp = map[string]float64{}
	}
	if p.Duty == nil {
		p.Duty = map[string]int{}
	}
	if p.RPM == nil {
		p.RPM = map[string]int{}
	}
	return p
}

func clonePoint(p Point) Point {
	out := Point{TS: p.TS, Temp: make(map[string]float64, len(p.Temp)), Duty: make(map[string]int, len(p.Duty)), RPM: make(map[string]int, len(p.RPM))}
	for k, v := range p.Temp {
		out.Temp[k] = v
	}
	for k, v := range p.Duty {
		out.Duty[k] = v
	}
	for k, v := range p.RPM {
		out.RPM[k] = v
	}
	if len(p.Extra) > 0 {
		out.Extra = make(map[string]float64, len(p.Extra))
		for k, v := range p.Extra {
			out.Extra[k] = v
		}
	}
	if len(p.Assist) > 0 {
		out.Assist = make(map[string]int, len(p.Assist))
		for k, v := range p.Assist {
			out.Assist[k] = v
		}
	}
	return out
}

// ---- averaged tiers ---------------------------------------------------------

// tier is one averaged tier: closed buckets (oldest first, at most
// capacity) plus the open bucket that collects the current raw points.
type tier struct {
	bucket   int64 // seconds
	span     time.Duration
	capacity int
	pts      []Point
	open     *acc
}

// acc accumulates the raw points of one bucket. assist sums the boosts by
// channel; a point without a channel's boost counts as 0 there, so the
// bucket value is the mean boost over all n points.
type acc struct {
	start  int64
	n      int
	temp   map[string]sum
	duty   map[string]sum
	rpm    map[string]sum
	extra  map[string]sum
	assist map[string]float64
}

type sum struct {
	total float64
	n     int
}

func newAcc(start int64) *acc {
	return &acc{start: start, temp: map[string]sum{}, duty: map[string]sum{}, rpm: map[string]sum{}, extra: map[string]sum{}, assist: map[string]float64{}}
}

// add folds a raw point into the bucket. A negative duty is the
// controller's "unknown after a failed write" marker (-1), not a value:
// it is skipped, so a mean is formed from the duties that were written
// (a -1 among them would pull the mean below every real duty).
func (a *acc) add(p Point) {
	for k, v := range p.Temp {
		a.temp[k] = a.temp[k].add(v)
	}
	for k, v := range p.Duty {
		if v < 0 {
			continue
		}
		a.duty[k] = a.duty[k].add(float64(v))
	}
	for k, v := range p.RPM {
		a.rpm[k] = a.rpm[k].add(float64(v))
	}
	for k, v := range p.Extra {
		a.extra[k] = a.extra[k].add(v)
	}
	for k, v := range p.Assist {
		a.assist[k] += float64(v)
	}
	a.n++
}

func (s sum) add(v float64) sum { return sum{total: s.total + v, n: s.n + 1} }
func (s sum) mean() float64     { return s.total / float64(s.n) }

// point is the bucket's arithmetic mean: temperatures to three decimals,
// duty and rpm rounded to int; a key absent in every raw point is absent.
func (a *acc) point() Point {
	p := Point{TS: a.start, Temp: make(map[string]float64, len(a.temp)), Duty: make(map[string]int, len(a.duty)), RPM: make(map[string]int, len(a.rpm))}
	for k, s := range a.temp {
		p.Temp[k] = math.Round(s.mean()*1000) / 1000
	}
	for k, s := range a.duty {
		p.Duty[k] = int(math.Round(s.mean()))
	}
	for k, s := range a.rpm {
		p.RPM[k] = int(math.Round(s.mean()))
	}
	if len(a.extra) > 0 {
		p.Extra = make(map[string]float64, len(a.extra))
		for k, s := range a.extra {
			p.Extra[k] = math.Round(s.mean()*1000) / 1000
		}
	}
	for k, total := range a.assist {
		if v := int(math.Round(total / float64(a.n))); v > 0 {
			if p.Assist == nil {
				p.Assist = map[string]int{}
			}
			p.Assist[k] = v
		}
	}
	return p
}

func (t *tier) bucketStart(ts int64) int64 {
	return ts - ((ts%t.bucket)+t.bucket)%t.bucket
}

// push folds p into the open bucket, closing it first when p starts
// another one. A point at most one bucket before the open one (a small
// clock correction) joins it. A point in the bucket of a closed point
// (restart within a bucket) reopens that point with the weight of one raw
// point.
func (t *tier) push(p Point) {
	start := t.bucketStart(p.TS)
	if t.open != nil {
		if start <= t.open.start && start >= t.open.start-t.bucket {
			t.open.add(p)
			return
		}
		t.closeOpen(p.TS)
	}
	t.open = newAcc(start)
	i, found := slices.BinarySearchFunc(t.pts, start, func(q Point, ts int64) int { return cmp.Compare(q.TS, ts) })
	if found {
		t.open.add(t.pts[i])
		t.pts = slices.Delete(t.pts, i, i+1)
	}
	t.open.add(p)
}

// closeOpen files the open bucket among the closed ones; now is the
// present for the capacity (trimFar).
func (t *tier) closeOpen(now int64) {
	if t.open == nil {
		return
	}
	t.pts = trimFar(insert(t.pts, t.open.point()), t.capacity, now)
	t.open = nil
}

// all returns the closed buckets plus the open one (running mean).
func (t *tier) all() []Point {
	if t.open == nil {
		return t.pts
	}
	return insert(slices.Clone(t.pts), t.open.point())
}

// load replaces the tier with the file's points (older than span dropped,
// capacity applied) and rebuilds the last bucket from the raw points that
// fall into it, so a restart inside a bucket continues its mean exactly.
func (t *tier) load(pts []Point, now time.Time, raw []Point) {
	t.open = nil
	t.pts = trimFar(keepSince(pts, now.Add(-t.span).Unix()), t.capacity, now.Unix())
	n := len(t.pts)
	if n == 0 {
		return
	}
	last := t.pts[n-1].TS
	var later []Point
	rebuild := false
	for _, p := range raw {
		if p.TS >= last {
			later = append(later, p)
			if t.bucketStart(p.TS) == last {
				rebuild = true
			}
		}
	}
	if rebuild {
		t.pts = t.pts[:n-1]
	}
	for _, p := range later {
		t.push(p)
	}
}
