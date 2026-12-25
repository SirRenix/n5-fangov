package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/SirRenix/n5-fangov/internal/alert"
	"github.com/SirRenix/n5-fangov/internal/cfgver"
	"github.com/SirRenix/n5-fangov/internal/config"
	"github.com/SirRenix/n5-fangov/internal/control"
	"github.com/SirRenix/n5-fangov/internal/events"
	"github.com/SirRenix/n5-fangov/internal/hwmon"
	"github.com/SirRenix/n5-fangov/internal/hwstatus"
	"github.com/SirRenix/n5-fangov/internal/logfile"
	"github.com/SirRenix/n5-fangov/internal/n5driver"
	"github.com/SirRenix/n5-fangov/internal/profile"
	"github.com/SirRenix/n5-fangov/internal/schedule"
	"github.com/SirRenix/n5-fangov/internal/version"
)

func init() {
	register("serve", command{run: cmdServe})
}

// cmdServe runs the daemon: config → profile → sensors → controller → API
// (unix socket always, TCP when [web].listen is set) → READY=1 after the
// first cycle → wait for SIGTERM/SIGINT → SafeStop. The work is done by
// four stages that share a serveState: serveConfig, serveDevice, serveWeb,
// serveRun (DESIGN "Layout").
//
// Exit codes: 0 clean stop, 1 fatal setup or runtime error, 2 usage.
func cmdServe(args []string) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	cfgPath := fs.String("config", defaultConfigPath, "config file")
	dryRun := fs.Bool("dry-run", false, "read sensors and log decisions, never write pwm")
	rdir := fs.String("run-dir", runDir(), "runtime directory (socket, state.json, alert stamps)")
	listen := fs.String("listen", "", "override [web].listen (\"none\" disables the TCP listener)")
	sdir := fs.String("state-dir", stateDir(), "state directory (sessions.json, tokens.json, alerts.json); unwritable = no persistence")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "serve: unexpected arguments")
		return exitUsage
	}
	// the unit's start marker is meant for check only: hooks and other
	// children of serve do not inherit it
	_ = os.Unsetenv(unitStartEnv)
	// Relative paths would be taken from the working directory ("/" under
	// systemd, ProtectSystem=strict): make every directory flag absolute
	// once, here, like newTLSManager does for the config path.
	for _, p := range []*string{cfgPath, rdir, sdir} {
		if abs, err := filepath.Abs(*p); err == nil {
			*p = abs
		}
	}
	if *dryRun {
		given := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
		cleanup, err := dryRunDirs(rdir, sdir, given["run-dir"], given["state-dir"])
		if err != nil {
			fmt.Fprintf(os.Stderr, "serve: dry run: %v\n", err)
			return exitFail
		}
		defer cleanup()
	}
	st := &serveState{cfgPath: *cfgPath, dryRun: *dryRun, rdir: *rdir, listen: *listen, sdir: *sdir}
	defer cfgVersions.Store(nil)
	ok := serveConfig(st)
	if st.evq != nil {
		defer st.evq.Close(2 * time.Second) // also on a failed start: the alert markers reach the file
	}
	if !ok {
		return exitFail
	}
	if st.logFile != nil {
		defer func() {
			if st.logAsync.Close(2 * time.Second) {
				_ = st.logFile.Close()
			}
		}()
	}
	if !st.dryRun {
		release, ok := serveWriterLock(st)
		if !ok {
			return exitFail
		}
		defer release()
	}
	if !serveDevice(st) {
		return exitFail
	}
	serveWeb(st)
	return serveRun(st)
}

// dryRunDirs keeps a dry run out of the directories of the live daemon it
// may run next to: a run directory of its own, removed by cleanup, and no
// state directory (history, alerts, sessions, tokens and config versions
// in memory only). Only a directory named by its flag is used as given; the
// environment variables are not enough, they are how the CLI finds the live
// daemon.
func dryRunDirs(rdir, sdir *string, runGiven, stateGiven bool) (cleanup func(), err error) {
	if !stateGiven {
		*sdir = ""
	}
	if runGiven {
		return func() {}, nil
	}
	tmp, err := os.MkdirTemp("", "n5-fangov-dry-run-")
	if err != nil {
		return nil, err
	}
	*rdir = tmp
	return func() { _ = os.RemoveAll(tmp) }, nil
}

// serveAcquireLock is acquireWriterLock; tests replace it.
var serveAcquireLock = acquireWriterLock

// serveWriterLock takes the pwm writer lock for the daemon. One pwm writer
// at a time: a running `validate` or `test` holds the lock, and the daemon
// does not start next to it (the failsafe of ExecStopPost leaves the
// channels to that writer as well): ok false. Any other lock error (run
// dir not writable, flock refused) does not stop the daemon: cooling goes
// before the lock (decision 7, audit I1). It starts without the lock,
// with a journal warning and a "start" alert, because a validate or test
// started now would not see it. release is never nil.
func serveWriterLock(st *serveState) (release func(), ok bool) {
	release, err := serveAcquireLock(st.rdir, "serve")
	switch {
	case errors.Is(err, errWriterBusy):
		log.Printf("%snot starting: %v", logError, err)
		return func() {}, false
	case err != nil:
		log.Printf("%sWARNING: writer lock: %v (regulating without it: a validate or test started now is not refused)", logWarning, err)
		startAlert(st.rdir, st.alerter, "start", fmt.Sprintf("n5-fangov runs without its pwm writer lock: %v\nRegulation is running. A `n5-fangov validate` or `test` started now is not refused and would fight the daemon; fix the run directory (%s) and restart the unit.", err, st.rdir))
		return func() {}, true
	}
	return release, true
}

// serveState is what the stages of cmdServe hand each other: the parsed
// flags, then what each stage produced for the next.
type serveState struct {
	// Flags (directory paths made absolute).
	cfgPath string
	dryRun  bool
	rdir    string // run dir (socket, state.json, alert stamps)
	listen  string // --listen override ("" = the file's [web].listen)
	sdir    string // state dir flag; "" = memory only (dry run)

	// serveConfig: config, alert chain, log file.
	cfg      config.Config
	dspec    daemonSpec
	chans    []chanSpec
	state    string // ensured state dir; "" = no persistence
	alertMgr *alertManager
	alerter  alert.Sink      // what serve and the controller deliver through
	store    logStore        // the log read side behind /api/log
	logFile  *logfile.Writer // nil without [log].file; closed by cmdServe
	logAsync *logfile.Async  // the queue in front of logFile

	// evlog is the event log (<state dir>/events.json); evq writes to it
	// for the controller and the alert ring without blocking them.
	evlog *events.Log
	evq   *events.Queue

	// serveDevice: hardware and controller.
	hw       *hwmon.FS
	dev      profile.Device
	hwStatus hwstatus.Result // hardware status of this box for the profile
	factory  sensorFactory
	ctrl     *control.Controller

	// serveWeb: listener decision, certificate manager, stores, web server.
	wspec  webSpec
	addr   string // TCP listen address; "" = no TCP listener
	useTLS bool
	tlsMgr *tlsManager
	hosts  []string
	ws     webServer
	sched  *scheduler // preset schedules; Run starts after READY
}

// serveConfig sets up the logger, creates the run dir, loads the config
// (rule 8: problems are warnings, defaults stay in effect), builds the
// alert chain and opens the log file. false = fatal (run dir).
func serveConfig(st *serveState) bool {
	// journald adds timestamps; keep the lines bare.
	log.SetFlags(0)
	log.SetOutput(os.Stdout)
	log.Printf("n5-fangov %s starting (config %s, run-dir %s, state-dir %s, dry-run %v)", version.Version, st.cfgPath, st.rdir, orMemory(st.sdir), st.dryRun)

	// The run dir first: the start-up alerts below keep their cooldown
	// stamps there (a restart loop must not send one notification per try).
	if err := os.MkdirAll(st.rdir, 0o755); err != nil {
		log.Printf("run-dir %s: %v", st.rdir, err)
		return false
	}

	cfg, warns, err := loadConfig(st.cfgPath)
	for _, w := range warns {
		log.Printf("config: %s", w)
	}

	// State dir (sessions, alert history) and the alert chain: the
	// configured transport behind a swappable sink (the panel and every
	// config reload re-apply [alert]), wrapped in the ring the panel reads.
	st.state = ensureStateDir(st.sdir)
	// config versions: a hand edit since the last write is stored now
	if dir := configVersionsPath(st.state); dir != "" {
		v := cfgver.Open(dir, log.Printf)
		v.Start(st.cfgPath)
		cfgVersions.Store(v)
	}
	st.evlog = serveEventLog(st.state, st.dryRun)
	st.evq = events.NewQueue(st.evlog, log.Default())
	st.alertMgr = newAlertManager(st.cfgPath, alertsPath(st.state), cfg.Alert, nil)
	st.alertMgr.ring.SetOnRecord(alertMarker(st.evq, events.ByDaemon))
	st.alerter = st.alertMgr.sink()
	log.Printf("alerts: transport %s (%s)%s, history %s", cfg.Alert.Transport, st.alertMgr.effective, transportNote(cfg.Alert), orMemory(alertsPath(st.state)))
	if len(warns) > 0 {
		// Asynchronous like the controller's alerts: a PVE::Notify delivery
		// may take 30 s and must not delay the first cycle and READY=1.
		startAlert(st.rdir, st.alerter, "config", fmt.Sprintf("%d config problem(s), built-in defaults in effect:\n%s",
			len(warns), strings.Join(warns, "\n")))
	}
	if err != nil {
		// Read or syntax error: defaults are in cfg, keep going (rule 8).
		log.Printf("config: continuing with built-in defaults: %v", err)
	}

	// Log file ([log].file): the standard logger writes to stdout (journald)
	// and, time-stamped, to the rotating file. A file that cannot be opened
	// is a warning, not a stop: the journal stays.
	st.store = journalLogStore{}
	if lspec := logOf(cfg); lspec.File != "" && st.dryRun {
		log.Printf("log file: dry run, %s left to the daemon", lspec.File)
	} else if lspec.File != "" {
		if lf, err := newLogFile(lspec); err != nil {
			log.Printf("log file: %v (journal only)", err)
		} else {
			// through a queue: the regulation cycle logs, and a hanging
			// disk must not hold it (#69)
			st.logAsync = logfile.NewAsync(lf, 0)
			teeLog(st.logAsync)
			st.logFile = lf
			st.store = lf
			log.Printf("n5-fangov %s: log file %s (rotate above %d MiB, keep %d)", version.Version, lspec.File, lspec.MaxSizeMB, lspec.MaxFiles)
		}
	}
	st.cfg = cfg
	st.dspec = daemonOf(cfg)
	st.chans = channelSpecs(cfg)
	if len(st.chans) == 0 {
		log.Printf("config: no [[channel]] tables; nothing to regulate (monitoring only, N5 Pro: built-in channels)")
	}
	return true
}

// serveDevice detects the fan controller for the configured profile and
// builds the controller. false = fatal (no device, controller set-up),
// with the alert already sent.
func serveDevice(st *serveState) bool {
	st.hw = hwmon.New()
	dev, err := detectDevice(st.hw, st.dspec.Profile)
	if err != nil {
		log.Printf("profile %q: %v", st.dspec.Profile, err)
		if errors.Is(err, profile.ErrWriteDisabled) || errors.Is(err, profile.ErrDriverMissing) {
			// gate (a): never a silent fallback to monitoring. Under the
			// unit, ExecStartPre (check) stops before this and sends the
			// same alert itself.
			sendAlertCooled(st.rdir, st.alerter, "driver", fmt.Sprintf("fan driver read-only or missing (profile %q): %v\nNo regulation is running; fans stay in BIOS/EC control.", st.dspec.Profile, err))
			return false
		}
		sendAlertCooled(st.rdir, st.alerter, "profile", fmt.Sprintf("fan controller not detected (profile %q): %v\nNo regulation is running; fans stay in BIOS/EC control.", st.dspec.Profile, err))
		return false
	}
	st.dev = dev
	p := dev.Profile()
	st.hwStatus = hardwareStatus(st.hw, p.Name())
	log.Printf("profile %s (%s) at %s, %d channel(s), hardware status %s", p.Name(), p.Title(), dev.HwmonPath(), len(dev.Channels()), st.hwStatus.Describe())
	logHWStatusChange(st.state, p.Name(), st.hwStatus)
	if p.Name() == "n5pro" {
		drv := n5driver.Read(st.hw.Root)
		log.Printf("driver %s %s (srcversion %s), %s", n5driver.ModuleName, orDash(drv.Version), orDash(drv.SrcVersion), drv.Mode())
		for _, f := range drv.Findings() {
			log.Printf("%sWARNING: driver: %s", logWarning, f)
		}
	}
	for _, c := range st.chans {
		if !hasChannel(dev, c.PWM) {
			log.Printf("config: channel %q uses pwm%d which profile %s does not expose", c.Name, c.PWM, p.Name())
		}
	}

	st.factory = newSensorFactory(st.hw, dev)
	ctrl, err := newController(st.cfg, dev, st.factory, st.alerter, controlOpts{DryRun: st.dryRun, RunDir: st.rdir, HistoryFile: historyPath(st.state), DiskKind: diskKindResolver(st.hw), HWStatus: string(st.hwStatus.Status), Events: st.evq, PanicRefusal: panicRefusal(st.hw, dev)})
	if err != nil {
		log.Printf("controller: %v", err)
		sendAlertCooled(st.rdir, st.alerter, "start", "n5-fangov could not start the controller: "+err.Error())
		return false
	}
	st.ctrl = ctrl
	return true
}

// serveWeb decides the TCP listener address and TLS mode, sets up the
// certificate manager, the stores behind the dashboard APIs and the web
// server. Nothing here is fatal: a TLS failure disables the web UI, the
// CLI socket keeps working.
func serveWeb(st *serveState) {
	cfgPath, rdir, alerter, ctrl := st.cfgPath, st.rdir, st.alerter, st.ctrl

	// TCP listener address and TLS mode. --listen overrides the file; the
	// rule "non-loopback is never plain HTTP" is re-applied to the override.
	wspec := webOf(st.cfg)
	addr := wspec.Listen
	modeOverridden := false // the effective tls mode differs from the file's (the manager must not pin it)
	if st.listen != "" {
		addr = st.listen
		wspec.Listen = addr
		if addr != "none" && !isLoopbackListen(addr) && wspec.TLS == "off" {
			log.Printf("web: --listen %s is not loopback, tls \"off\" replaced by \"auto\"", addr)
			wspec.TLS = "auto"
			modeOverridden = true
		}
	}
	if addr == "none" {
		addr = ""
	}
	// Certificate manager: loads or creates the pair for the configured
	// mode, serves it through a hot-swappable store and backs /api/tls
	// (dashboard certificate panel, `n5-fangov cert` via the socket).
	hosts := tlsHosts(wspec)
	tlsMgr := newTLSManager(cfgPath, wspec, hosts)
	if st.dryRun {
		// its own certificate: another --listen would replace the live one
		tlsMgr.autoDir = filepath.Join(rdir, setupTLSDir)
	}
	useTLS := false
	if addr == "" {
		tlsMgr.mode = "off" // no TCP listener: nothing to certify, /api/tls says so
		modeOverridden = modeOverridden || wspec.TLS != "off"
	} else {
		certPath, fellBack, err := tlsMgr.loadForServe()
		switch {
		case err != nil:
			// No plain-HTTP fallback: a LAN listener without TLS would carry
			// basic auth in clear text.
			log.Printf("web: TLS (%s): %v — web UI disabled, the CLI socket still works", wspec.TLS, err)
			startAlert(rdir, alerter, "web", fmt.Sprintf("web UI disabled: TLS (%s) could not be set up on %s: %v", wspec.TLS, addr, err))
			addr = ""
		case fellBack != nil:
			// The configured pair is unreadable or unusable; the listener
			// stays up on the automatic certificate so the panel (or `cert
			// reset`/`cert upload`) can repair it. The config keeps tls = "file".
			log.Printf("web: TLS file pair %s / %s unusable: %v — FALLBACK to the automatic certificate %s (mode %q); fix with the certificate panel, `n5-fangov cert upload` or `cert reset`",
				wspec.CertFile, wspec.KeyFile, fellBack, certPath, modeFallback)
			startAlert(rdir, alerter, "tls", fmt.Sprintf("custom certificate unreadable, serving the automatic certificate\n%s / %s: %v\nThe dashboard on %s stays up with the self-signed certificate %s; a browser that does not trust that one refuses the LAN name under HSTS - reach the dashboard by IP or import the certificate (n5-fangov cert export). Repair: certificate panel, `n5-fangov cert upload CERT KEY` or `n5-fangov cert reset`.",
				wspec.CertFile, wspec.KeyFile, fellBack, addr, certPath))
			useTLS = true
		case wspec.TLS == "auto":
			log.Printf("web: TLS auto, certificate %s (download and trust it from the dashboard or: n5-fangov cert export)", certPath)
			useTLS = true
		case wspec.TLS == "file":
			log.Printf("web: TLS from %s / %s", wspec.CertFile, wspec.KeyFile)
			if merr := tlsCheckKeyMode(wspec.KeyFile); merr != nil {
				log.Printf("%sWARNING: %v", logWarning, merr)
			}
			useTLS = true
		}
	}
	if modeOverridden {
		tlsMgr.ownsConfig = false
	}

	// The stores behind the dashboard APIs. Every config write of theirs
	// goes through the tls pin like the others; svc wraps Reload so a PUT
	// /api/config, an import or a preset apply re-applies [alert]
	// ([dashboard] is the controller's).
	st.alertMgr.pin = tlsMgr.pinConfig
	st.alertMgr.cooldown = func() time.Duration { return controllerConfig(ctrl).Daemon.AlertCooldown }
	// The scheduler applies [[schedule]] presets through the same preset
	// store the API uses; every successful Reload hands it the new list
	// (hookedService), so Set below sees the start-up config and later
	// ones. Run starts in serveRun after READY.
	sched := newScheduler(nil, func(msg string) { sendAlertCooled(rdir, alerter, "schedule", msg) }, log.Printf, time.Now)
	sched.events = st.evlog
	svc := hookedService{Service: ctrl, alerts: st.alertMgr, sched: sched, cfgPath: cfgPath}
	// the scheduler's (and the preview's) store: a scheduled switch stores no config version
	presets := dirPresetStore{dir: defaultPresetDir, cfgPath: cfgPath, svc: svc, pin: tlsMgr.pinConfig, profile: st.dev.Profile().Name(), noVersion: true}
	sched.apply = presets.Apply
	sched.Set(schedule.FromConfig(st.cfg.Schedules))
	accounts := newAccountStore(cfgPath, wspec, tlsMgr.pinConfig)
	dashboard := newDashboardStore(cfgPath, ctrl, st.factory, tlsMgr.pinConfig)

	st.ws = newWebServer(webDeps{
		Service:     svc,
		ConfigPath:  cfgPath,
		PresetDir:   defaultPresetDir,
		Device:      st.dev,
		Sysfs:       st.hw,
		Web:         wspec,
		Log:         st.store,
		Bundle:      fileBundle{cfgPath: cfgPath, presetDir: defaultPresetDir, reload: svc.Reload, pin: tlsMgr.pinConfig, logf: log.Printf},
		TLS:         useTLS,
		TLSMgr:      tlsMgr,
		TLSHosts:    hosts,
		ConfigPin:   tlsMgr.pinConfig,
		SessionFile: sessionsPath(st.state),
		TokenFile:   tokensPath(st.state),
		Account:     accounts,
		Alerts:      st.alertMgr,
		Dashboard:   dashboard,
		Assist:      newAssistStore(cfgPath, ctrl, tlsMgr.pinConfig),
		Preview:     &previewer{ctrl: ctrl, presets: presets},
		System:      newSystemCollector(st.hw, st.dev),
		Schedules:   sched,
		Channels:    ctrl.Channels,
		Health:      newHealthView(cfgPath, rdir, st.hw, st.dev, svc, st.alertMgr),
		Interval:    controllerInterval(ctrl),
		Events:      st.evlog,
		Panic:       ctrl,
		Versions:    versionsOf(cfgPath, tlsMgr.pinConfig, svc.Reload),
	})
	st.sched = sched
	log.Printf("web: sessions %s, tokens %s", orMemory(sessionsPath(st.state)), orMemory(tokensPath(st.state)))
	st.wspec, st.addr, st.useTLS, st.tlsMgr, st.hosts = wspec, addr, useTLS, tlsMgr, hosts
}

// serveRun starts the goroutines (unix socket, TCP listener, regulation
// loop, watchdog ticker, READY=1), waits for a signal or a fatal error and
// stops the controller. Returns the exit code.
func serveRun(st *serveState) int {
	rdir, alerter, ctrl := st.rdir, st.alerter, st.ctrl
	ws, addr, useTLS, tlsMgr := st.ws, st.addr, st.useTLS, st.tlsMgr

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()

	errc := make(chan error, 3)

	// Unix socket (CLI, no auth/CSRF).
	sock := socketPath(rdir)
	go func() { errc <- wrapErr("ipc", serveIPC(ctx, sock, ws.Socket)) }()

	// TCP (web UI), optional.
	if addr != "" {
		serveWeb := func(ln net.Listener) {
			if useTLS {
				log.Printf("web: listening on https://%s", ln.Addr())
				errc <- wrapErr("web", ws.ServeTLS(ctx, ln, tlsMgr))
			} else {
				log.Printf("web: listening on http://%s", ln.Addr())
				errc <- wrapErr("web", ws.ServeTCP(ctx, ln))
			}
		}
		// The first attempt is synchronous. A failed one is repeated in the
		// background: at boot the daemon may run before the address of
		// [web] listen is up, and the regulation must not wait for it.
		ln, err := listenTCP(addr)
		if err != nil {
			log.Printf("web: listen %s: %v (retrying; regulation and the CLI socket are not affected)", addr, err)
			go func() {
				ln := retryListen(ctx, addr, webRetry, func(err error) {
					startAlert(rdir, alerter, "web", "web UI listener failed on "+addr+": "+err.Error()+" (still retrying)")
				})
				if ln != nil {
					serveWeb(ln)
				}
			}()
		} else {
			go serveWeb(ln)
		}
	}

	// Event log: the previous process's open spans end before this one's
	// start event (an override restored from its run file stays open).
	_, _, panicOn := ctrl.PanicState()
	endStaleSpans(st.evlog, st.evq, ctrl.Overrides(), panicOn)

	go st.alertMgr.watchQueue(ctx, queueCheckEvery)

	// Regulation loop. Run performs the SafeStop itself when it returns.
	ctrlDone := make(chan error, 1)
	go func() {
		err := wrapErr("controller", runController(ctx, ctrl))
		ctrlDone <- err
		errc <- err
	}()

	// Watchdog pings independent of the cycle: the loop sends WATCHDOG=1
	// once per cycle, but the interval may be up to 30 s against
	// WatchdogSec=60, so a single slow sensor read would already cost a
	// restart. The ticker pings every watchdogPing while the loop is alive
	// (last cycle finished within watchdogSlack × interval) and falls
	// silent when it is stuck, so the watchdog still fires then.
	go func() {
		t := time.NewTicker(watchdogPing)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-t.C:
				if watchdogAlive(controllerLastCycle(ctrl), controllerInterval(ctrl), now) {
					notifyWatchdog()
				}
			}
		}
	}()

	// READY=1 once the first cycle produced a snapshot (or after a grace
	// period, so a stuck first read still lets systemd's watchdog take over
	// instead of TimeoutStartSec killing a half-started daemon).
	go func() {
		grace := 2*st.dspec.Interval + 5*time.Second
		if waitFirstCycle(ctx, ctrl, grace) {
			log.Printf("first cycle done, READY")
		} else if ctx.Err() == nil {
			log.Printf("first cycle not finished after %s, signalling READY anyway", grace)
		}
		if ctx.Err() == nil {
			notifyReady()
			// Preset schedules: one evaluation now (applies the active
			// entry), then every schedulerTick.
			if st.sched != nil && !st.dryRun { // it writes the live config file
				st.sched.Run(ctx)
			}
		}
	}()

	exit := exitOK
	select {
	case <-ctx.Done():
		log.Printf("signal received, stopping")
	case err := <-errc:
		if err != nil && ctx.Err() == nil {
			log.Printf("%sfatal: %v", logError, err)
			exit = exitFail
		}
		cancel()
	}
	notifyStopping()

	// Wait for the loop to leave its cycle and run its own SafeStop; if it
	// does not come back in time, stop from here (idempotent).
	select {
	case <-ctrlDone:
	case <-time.After(15 * time.Second):
		log.Printf("controller did not stop within 15s, forcing safe stop")
	}
	stopController(ctrl)
	log.Printf("stopped (exit %d)", exit)
	return exit
}

// listenTCP opens the web listener (replaced in tests).
var listenTCP = func(addr string) (net.Listener, error) { return net.Listen("tcp", addr) }

// listenRetry is the schedule of retryListen: the first pause, doubled up
// to max, and how long the listener may be missing before it is alerted.
type listenRetry struct{ first, max, alertAfter time.Duration }

// webRetry: an address that comes up during the boot is taken within
// seconds. The alert waits, because without a network it could not be
// delivered and its cooldown would swallow the next one.
var webRetry = listenRetry{first: time.Second, max: 15 * time.Second, alertAfter: 2 * time.Minute}

// retryListen repeats listenTCP until it succeeds or ctx ends (then nil).
// alert is called once, with the last error, when the listener has been
// missing for r.alertAfter.
func retryListen(ctx context.Context, addr string, r listenRetry, alert func(error)) net.Listener {
	start, pause, alerted := time.Now(), r.first, false
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(pause):
		}
		ln, err := listenTCP(addr)
		if err == nil {
			return ln
		}
		if !alerted && time.Since(start) >= r.alertAfter {
			alerted = true
			log.Printf("web: listen %s: %v (no web UI for %s, still retrying)", addr, err, time.Since(start).Round(time.Second))
			alert(err)
		}
		pause = min(2*pause, r.max)
	}
}

// watchdogPing is how often serve sends WATCHDOG=1 on its own while the
// loop is alive; watchdogSlack × interval is how long a cycle may be
// overdue before the loop counts as stuck.
const (
	watchdogPing  = 10 * time.Second
	watchdogSlack = 3
)

// watchdogAlive reports whether the loop finished a cycle recently enough
// (within watchdogSlack × interval before now) for serve to keep pinging
// the systemd watchdog on the loop's behalf. Zero lastCycle (no cycle yet)
// is not alive: before READY=1 the watchdog is not armed, after it a
// never-finishing first cycle must trip it.
func watchdogAlive(lastCycle time.Time, interval time.Duration, now time.Time) bool {
	if lastCycle.IsZero() || interval <= 0 {
		return false
	}
	return now.Sub(lastCycle) <= watchdogSlack*interval
}

// waitFirstCycle polls the snapshot until the first cycle replaced the
// initial "starting" snapshot (which already carries a timestamp).
func waitFirstCycle(ctx context.Context, s control.Service, max time.Duration) bool {
	deadline := time.Now().Add(max)
	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()
	for {
		if snap := s.Snapshot(); snap.TS > 0 && snap.Status != control.StatusStarting {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-t.C:
			if time.Now().After(deadline) {
				return false
			}
		}
	}
}

// hasChannel reports whether the device exposes pwm index idx.
func hasChannel(dev profile.Device, idx int) bool {
	for _, c := range dev.Channels() {
		if c.Index == idx {
			return true
		}
	}
	return false
}

func wrapErr(what string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", what, err)
}
