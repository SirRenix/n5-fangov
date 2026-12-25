package alert

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// TestQueueWritable: a missing queue is no finding, a writable one is fine
// and stays empty; a read-only mount (what the unit's sandbox makes of a
// queue created after the start) is one.
func TestQueueWritable(t *testing.T) {
	dir := t.TempDir()
	if err := QueueWritable(filepath.Join(dir, "absent")); err != nil {
		t.Errorf("missing queue: %v", err)
	}
	if err := QueueWritable(dir); err != nil {
		t.Errorf("writable queue: %v", err)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 0 {
		t.Errorf("the probe left %v", ents)
	}
	const rdonly = 0x1 // ST_RDONLY; a container has /sys mounted like this
	var fs syscall.Statfs_t
	if err := syscall.Statfs("/sys", &fs); err != nil || fs.Flags&rdonly == 0 {
		t.Skip("/sys is not a read-only mount here")
	}
	if err := QueueWritable("/sys"); !errors.Is(err, syscall.EROFS) && !errors.Is(err, syscall.EACCES) {
		t.Errorf("read-only mount: %v, want EROFS (EACCES without root)", err)
	}
}
