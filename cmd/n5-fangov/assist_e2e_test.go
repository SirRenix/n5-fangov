//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/SirRenix/n5-fangov/internal/config"
	"github.com/SirRenix/n5-fangov/internal/hwmon/hwmontest"
)

// e2eDaemon is the real daemon (dry-run, N5 Pro fake sysfs, the N5 Pro
// channels in the file) for the end-to-end tests: the socket API, the
// captured log, and a wait helper that fails on an early exit.
type e2eDaemon struct {
	t       *testing.T
	cfgPath string
	state   string
	api     *api
	exit    chan int
	logged  func() string
	stopped bool
	stopFn  func()
}

func startE2E(t *testing.T) *e2eDaemon {
	t.Helper()
	base := t.TempDir()
	rdir, sdir := filepath.Join(base, "run"), filepath.Join(base, "state")
	d := startE2EWith(t, nil, "--run-dir", rdir, "--state-dir", sdir)
	d.state, d.api = sdir, newAPI(rdir)
	return d
}

// startE2EWith starts `serve --dry-run` with args on the config edit changed;
// state and api are the caller's to set.
func startE2EWith(t *testing.T, edit func(*config.Config), args ...string) *e2eDaemon {
	t.Helper()
	root := hwmontest.Copy(t, hwmontest.N5Pro(t))
	t.Setenv("N5FANGOV_SYSFS", root)
	t.Setenv("NOTIFY_SOCKET", "")
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	cfg := config.Default()
	cfg.Daemon.Profile = "n5pro"
	cfg.Daemon.Interval = 2 * time.Second
	cfg.Channels = config.N5ProChannels()
	cfg.Web = config.Web{Listen: "127.0.0.1:0", Auth: "none", TLS: "off"}
	cfg.Alert.Transport = "log"
	cfg.Log.File = ""
	if edit != nil {
		edit(&cfg)
	}
	if err := os.WriteFile(cfgPath, config.Marshal(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldStdout := os.Stdout
	os.Stdout = pw
	var out bytes.Buffer
	var outMu sync.Mutex
	copied := make(chan struct{})
	go func() {
		defer close(copied)
		buf := make([]byte, 4096)
		for {
			n, err := pr.Read(buf)
			if n > 0 {
				outMu.Lock()
				out.Write(buf[:n])
				outMu.Unlock()
			}
			if err != nil {
				return
			}
		}
	}()
	d := &e2eDaemon{t: t, cfgPath: cfgPath, exit: make(chan int, 1)}
	d.logged = func() string {
		outMu.Lock()
		defer outMu.Unlock()
		return out.String()
	}
	t.Cleanup(func() {
		d.stop()
		os.Stdout = oldStdout
		log.SetOutput(os.Stderr)
		log.SetFlags(log.LstdFlags)
	})
	d.stopFn = func() {
		if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
			t.Error(err)
		}
		select {
		case <-d.exit:
		case <-time.After(30 * time.Second):
			t.Errorf("serve did not stop; log:\n%s", d.logged())
		}
		pw.Close()
		<-copied
	}
	go func() {
		d.exit <- cmdServe(append([]string{"--config", cfgPath, "--dry-run"}, args...))
	}()
	if !d.wait("READY", func() bool { return strings.Contains(d.logged(), "first cycle done, READY") }) {
		t.FailNow()
	}
	return d
}

func (d *e2eDaemon) stop() {
	if !d.stopped {
		d.stopped = true
		d.stopFn()
	}
}

func (d *e2eDaemon) wait(what string, cond func() bool) bool {
	d.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); {
		if cond() {
			return true
		}
		select {
		case code := <-d.exit:
			d.stopped = true
			d.t.Fatalf("serve exited early with %d; log:\n%s", code, d.logged())
		case <-time.After(100 * time.Millisecond):
		}
	}
	d.t.Errorf("%s: timed out; log:\n%s", what, d.logged())
	return false
}

// TestAssistHandEditedEndToEnd (BACKLOG #63) runs the real daemon with a
// config file without [[assist]], appends a table to the file by hand and
// switches it through the socket: the real store writes the line, the real
// controller takes the file's tables and the next snapshot carries the
// table with its thresholds. 0.7.0-rc1 answered 500 "config written, not
// applied" here until a restart.
func TestAssistHandEditedEndToEnd(t *testing.T) {
	d := startE2E(t)
	type state struct {
		Channels []struct {
			Name   string `json:"name"`
			Assist *struct {
				Enabled bool `json:"enabled"`
				Sources []struct {
					Sensor string `json:"sensor"`
					Start  int    `json:"start"`
					Full   int    `json:"full"`
				} `json:"sources"`
			} `json:"assist"`
		} `json:"channels"`
	}
	hddAssist := func() (enabled, has bool, start, full int) {
		var st state
		if err := d.api.get("/api/state", &st); err != nil {
			return
		}
		for _, c := range st.Channels {
			if c.Name == "hdd" && c.Assist != nil && len(c.Assist.Sources) == 1 {
				return c.Assist.Enabled, true, c.Assist.Sources[0].Start, c.Assist.Sources[0].Full
			}
		}
		return
	}
	if _, has, _, _ := hddAssist(); has {
		t.Fatal("assist state before the table exists")
	}
	// the hand edit: a new table, switched off
	f, err := os.OpenFile(d.cfgPath, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("\n[[assist]]\nchannel = \"hdd\"\nenabled = false\n\n[[assist.source]]\nsensor = \"k10temp\"\nstart = 50\nfull = 58\nboost = 45\n")
	_ = f.Close()
	var ans map[string]any
	if err := d.api.do(http.MethodPut, "/api/assist/hdd", map[string]any{"enabled": true}, &ans); err != nil {
		t.Errorf("switch after a hand edit: %v (0.7.0-rc1: HTTP 500)", err)
	} else if ans["ok"] != true || ans["enabled"] != true {
		t.Errorf("answer %v", ans)
	}
	d.wait("the table in the snapshot", func() bool { on, has, s, fl := hddAssist(); return has && on && s == 50 && fl == 58 })
	if file, _, err := config.Load(d.cfgPath); err != nil || file.Assist("hdd") == nil || !file.Assist("hdd").Enabled {
		t.Errorf("file: %v", err)
	}
	// the daemon's text the hand edit replaced is a version (external edit),
	// the hand edit itself one named after the switch that replaced it
	var vs []versionLine
	if err := d.api.get("/api/config/versions", &vs); err != nil || len(vs) != 2 || vs[0].Reason != "assist hdd on" || vs[0].By != "cli" || vs[1].Reason != "external edit" {
		t.Errorf("versions %+v %v", vs, err)
	}
}

// TestConfigVersionsEndToEnd: an editor save through the socket stores the
// text before as a version (by cli, reason editor); during full cooling a
// restore is accepted, writes the old text back, stores the text before it
// ("restore 1") and records the restore event.
func TestConfigVersionsEndToEnd(t *testing.T) {
	d := startE2E(t)
	orig, _ := os.ReadFile(d.cfgPath)
	edited := strings.Replace(string(orig), "critical = 56", "critical = 57", 1)
	if edited == string(orig) {
		edited = string(orig) + "# edited\n"
	}
	req, _ := http.NewRequest(http.MethodPut, d.api.base+"/api/config", strings.NewReader(edited))
	res, err := d.api.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var put struct {
		Version int    `json:"version"`
		SHA     string `json:"config_sha256"`
	}
	_ = json.NewDecoder(res.Body).Decode(&put)
	res.Body.Close()
	if res.StatusCode != 200 || put.Version != 1 || put.SHA == "" {
		t.Fatalf("PUT /api/config: %d %+v", res.StatusCode, put)
	}
	var vs []versionLine
	if err := d.api.get("/api/config/versions", &vs); err != nil || len(vs) != 1 || vs[0].By != "cli" || vs[0].Reason != "editor" {
		t.Fatalf("versions %+v %v", vs, err)
	}
	var pn map[string]any
	if err := d.api.do(http.MethodPost, "/api/panic", map[string]any{"action": "start"}, &pn); err != nil || pn["active"] != true {
		t.Fatalf("panic: %v %v", pn, err)
	}
	var rs map[string]any
	if err := d.api.do(http.MethodPost, "/api/config/versions/1/restore", map[string]any{"if_current": put.SHA}, &rs); err != nil || rs["ok"] != true || rs["version"] != float64(2) {
		t.Fatalf("restore during full cooling: %v %v", rs, err)
	}
	if now, _ := os.ReadFile(d.cfgPath); string(now) != string(orig) {
		t.Errorf("file after restore:\n%s", now)
	}
	if err := d.api.get("/api/config/versions", &vs); err != nil || len(vs) != 2 || vs[0].Reason != "restore 1" || vs[0].By != "cli" {
		t.Errorf("versions after restore %+v %v", vs, err)
	}
	var evs []struct {
		Kind string `json:"kind"`
		Text string `json:"text"`
	}
	if err := d.api.get("/api/events?minutes=10", &evs); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range evs {
		found = found || e.Kind == "restore" && strings.Contains(e.Text, "version 1")
	}
	if !found {
		t.Errorf("no restore event: %+v", evs)
	}
	// an Undo of the editor save after the restore changed the file: 409, nothing written
	before, _ := os.ReadFile(d.cfgPath)
	if err := d.api.do(http.MethodPost, "/api/config/versions/1/restore", map[string]any{"if_current": put.SHA}, nil); err == nil || !strings.Contains(err.Error(), "409") {
		t.Errorf("stale undo: %v", err)
	}
	if after, _ := os.ReadFile(d.cfgPath); string(after) != string(before) {
		t.Error("a stale undo wrote the file")
	}
	_ = d.api.do(http.MethodPost, "/api/panic", map[string]any{"action": "stop"}, nil)
}

// TestDryRunLeavesLiveDaemonAlone (#62): a dry run without directory flags
// next to a running daemon touches neither its state directory (history,
// alerts, config versions), its run directory (socket, state, stamps) nor
// its log file, also when the environment names them, and removes its own
// run directory. The config file keeps a hand edit although a schedule entry
// is due, and the certificate for its listener does not go beside it.
func TestDryRunLeavesLiveDaemonAlone(t *testing.T) {
	live, tmp := t.TempDir(), t.TempDir()
	t.Setenv("N5FANGOV_RUN_DIR", filepath.Join(live, "run"))
	t.Setenv(stateDirEnv, filepath.Join(live, "state"))
	t.Setenv("TMPDIR", tmp)
	files := map[string]string{
		"run/" + stateFileName: "{}", "run/" + socketName: "the live socket", "run/alert.config": "1",
		"state/" + historyFileName: "[]", "state/" + alertsFileName: "[]", "state/" + eventsFileName: "[]",
		"state/config-versions/index.json": "{}", "daemon.log": "live\n",
	}
	for n, body := range files {
		p := filepath.Join(live, n)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var before []byte
	d := startE2EWith(t, func(c *config.Config) {
		c.Log.File = filepath.Join(live, "daemon.log")
		c.Web.TLS = "auto"
		c.Schedules = []config.Schedule{{Preset: "n5pro-quiet"}}
		c.Channels[0].Critical-- // the hand edit the preset would replace
		before = config.Marshal(*c)
	})
	d.wait("listener", func() bool { return strings.Contains(d.logged(), "web: listening on https://") })
	own, _ := filepath.Glob(filepath.Join(tmp, "n5-fangov-dry-run-*"))
	if len(own) != 1 {
		t.Fatalf("own run directory: %v", own)
	}
	var st struct {
		DryRun bool `json:"dry_run"`
	}
	if err := newAPI(own[0]).get("/api/state", &st); err != nil || !st.DryRun {
		t.Errorf("state over the private socket: %+v, %v", st, err)
	}
	time.Sleep(300 * time.Millisecond) // a scheduler would have switched right after READY
	d.stop()
	if after, err := os.ReadFile(d.cfgPath); err != nil || !bytes.Equal(before, after) {
		t.Errorf("config file changed (%v); log:\n%s", err, d.logged())
	}
	if _, err := os.Stat(tlsDir(d.cfgPath)); !os.IsNotExist(err) {
		t.Errorf("tls directory beside the config: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(tmp, "n5-fangov-dry-run-*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	seen := 0
	err := filepath.WalkDir(live, func(p string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		seen++
		rel, _ := filepath.Rel(live, p)
		if b, _ := os.ReadFile(p); string(b) != files[filepath.ToSlash(rel)] {
			t.Errorf("%s changed: %q", rel, b)
		}
		return nil
	})
	if err != nil || seen != len(files) {
		t.Errorf("%d files in the live directories, want %d (%v)", seen, len(files), err)
	}
}
