package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/SirRenix/n5-fangov/internal/config"
	"github.com/SirRenix/n5-fangov/internal/hwmon"
)

func init() {
	register("failsafe", command{run: cmdFailsafe})
	register("alert", command{run: cmdAlert, hidden: true})
}

// cmdFailsafe puts every configured channel into its safe state (DESIGN
// rule 7) without the daemon. It is the ExecStopPost of the unit and runs
// after every end of the daemon, including SIGKILL and watchdog kills where
// the daemon's own Stop never ran. It never fails loudly: exit is always 0,
// what happened is printed (journal).
func cmdFailsafe(args []string) int {
	fs := flag.NewFlagSet("failsafe", flag.ContinueOnError)
	cfgPath := fs.String("config", defaultConfigPath, "config file")
	if err := fs.Parse(args); err != nil {
		return exitOK
	}
	defer func() {
		if r := recover(); r != nil {
			fmt.Printf("failsafe: panic: %v (fans stay in whatever state the driver left them)\n", r)
		}
	}()

	result := os.Getenv("SERVICE_RESULT")
	if result != "" {
		fmt.Printf("failsafe: after daemon end (SERVICE_RESULT=%s EXIT_CODE=%s EXIT_STATUS=%s)\n",
			result, os.Getenv("EXIT_CODE"), os.Getenv("EXIT_STATUS"))
	}

	// A `validate` or `test` run holds the writer lock (the daemon refused
	// to start next to it): it restores the channels it touched itself, a
	// second writer here would interfere with its measurement.
	// Any other lock problem (run dir not writable) does not stop the
	// failsafe, and neither does the lock of the daemon that just ended but
	// whose process cannot die (endedDaemonHoldsLock).
	release, err := acquireWriterLock(runDir(), "failsafe")
	switch {
	case endedDaemonHoldsLock(err, os.Getenv):
		fmt.Printf("failsafe: %v; that is the ended daemon, its process cannot exit (hanging disk or driver call?): setting the safe state without the lock\n", err)
	case errors.Is(err, errWriterBusy):
		fmt.Printf("failsafe: %v; that writer restores its own channels, nothing written here\n", err)
		return exitOK
	case err != nil:
		fmt.Printf("failsafe: writer lock: %v (continuing without it)\n", err)
	default:
		defer release()
	}

	cfg, warns := failsafeConfig(*cfgPath, failsafeConfigWait)
	for _, w := range warns {
		fmt.Printf("failsafe: config: %s\n", w)
	}

	// Detect before looking at the channel list: on the N5 Pro the safe
	// state covers pwm1..3 even when the config has no or fewer channels
	// (the daemon manages them regardless, see control.SanitizeChannels).
	hw := hwmon.New()
	dev, err := detectDevice(hw, daemonOf(cfg).Profile)
	if err != nil {
		fmt.Printf("failsafe: no fan controller (%v): driver unloaded or absent, the EC/BIOS has control\n", err)
		return exitOK
	}
	if len(channelSpecs(cfg)) == 0 && dev.Profile().Name() != "n5pro" {
		fmt.Println("failsafe: no channels configured, nothing to do")
		return exitOK
	}

	logger := log.New(os.Stdout, "", 0)
	if err := failsafeDevice(dev, cfg, logger); err != nil {
		fmt.Printf("failsafe: safe state on %s INCOMPLETE: %v\n", dev.Profile().Name(), err)
	} else {
		fmt.Printf("failsafe: safe state set on %s\n", dev.Profile().Name())
	}
	// the chart marker: a failsafe span until the next daemon start
	markStopFailsafe(cliEventLog(), result)

	// The daemon's snapshot no longer describes reality.
	_ = os.Remove(statePath(runDir()))
	return exitOK
}

// failsafeConfigWait bounds reading the config: the safe state must not wait
// for a disk that hangs.
const failsafeConfigWait = 3 * time.Second

// failsafeConfig is loadConfig, given up after wait: the built-in defaults
// then decide (on the N5 Pro pwm1/2 auto, pwm3 at 140).
func failsafeConfig(path string, wait time.Duration) (config.Config, []string) {
	type result struct {
		cfg   config.Config
		warns []string
	}
	ch, load := make(chan result, 1), failsafeLoad
	go func() {
		cfg, warns, _ := load(path)
		ch <- result{cfg, warns}
	}()
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case r := <-ch:
		return r.cfg, r.warns
	case <-t.C:
		return config.Default(), []string{fmt.Sprintf("%s not readable within %s, built-in safe state", path, wait)}
	}
}

// failsafeLoad is loadConfig; alertSink builds cmdAlert's sink. Tests
// replace them.
var (
	failsafeLoad = loadConfig
	alertSink    = newAlerter
)

// cmdAlert is the hidden entry the onfailure unit uses:
//
//	n5-fangov alert <type> <message...>
//
// It delegates to internal/alert (PVE::Notify → mail → log). Exit 1 when the
// transport reports that the alert was not delivered: the unit's script
// then tries again and writes no cooldown stamp.
func cmdAlert(args []string) int {
	if len(args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: n5-fangov alert <type> <message>")
		return exitUsage
	}
	if sendAlert(alertSink(), args[0], strings.Join(args[1:], " ")) != nil {
		return exitFail
	}
	return exitOK
}
