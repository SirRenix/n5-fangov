package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// errWriterBusy: another process holds the writer lock (unix only).
var errWriterBusy = errors.New("another pwm writer holds the lock")

// writerBusyError is errWriterBusy with the holder as the lock file names
// it ("serve pid 42 since …"; "" when the file was empty).
type writerBusyError struct{ path, holder string }

func (e *writerBusyError) Error() string {
	h := e.holder
	if h == "" {
		h = "unknown process"
	}
	return fmt.Sprintf("%v: %s (%s)", errWriterBusy, e.path, h)
}

func (e *writerBusyError) Unwrap() error { return errWriterBusy }

// who is the holder's role and pid; "" and 0 when the text has another form.
func (e *writerBusyError) who() (role string, pid int) {
	f := strings.Fields(e.holder)
	if len(f) < 3 || f[1] != "pid" {
		return "", 0
	}
	pid, err := strconv.Atoi(f[2])
	if err != nil || pid <= 0 {
		return "", 0
	}
	return f[0], pid
}

// endedDaemonHoldsLock says whether the writer lock belongs to the daemon
// whose end the calling ExecStopPost follows (#68): a thread of it hangs in
// an uninterruptible disk or driver call, so the process outlives SIGKILL and
// keeps the lock, although it regulates nothing any more. systemd then gives
// up waiting and runs ExecStopPost with the main process not reaped: $MAINPID
// still names it and $EXIT_CODE is missing. A validate or test run, and a
// daemon that runs beside the unit (its end has an $EXIT_CODE), never match.
func endedDaemonHoldsLock(err error, getenv func(string) string) bool {
	var busy *writerBusyError
	if !errors.As(err, &busy) {
		return false
	}
	role, pid := busy.who()
	result := getenv("SERVICE_RESULT")
	if role != "serve" || result == "" {
		return false
	}
	if getenv("MAINPID") == strconv.Itoa(pid) {
		return true
	}
	return getenv("EXIT_CODE") == "" && (result == "timeout" || result == "watchdog")
}
