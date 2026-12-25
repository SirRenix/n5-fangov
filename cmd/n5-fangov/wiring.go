// wiring.go holds the core adapters between cmd and the internal packages:
// the local config views (chanSpec, daemonSpec, webSpec, logSpec), the
// sensor factory, the controller and sd_notify calls, the web server and
// the log store. The stores behind the dashboard APIs live in the other
// wiring_*.go files (presets, alerts, account, dashboard, tls, sysinfo).
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/SirRenix/n5-fangov/internal/alert"
	"github.com/SirRenix/n5-fangov/internal/config"
	"github.com/SirRenix/n5-fangov/internal/control"
	"github.com/SirRenix/n5-fangov/internal/events"
	"github.com/SirRenix/n5-fangov/internal/hwmon"
	"github.com/SirRenix/n5-fangov/internal/hwstatus"
	"github.com/SirRenix/n5-fangov/internal/ipc"
	"github.com/SirRenix/n5-fangov/internal/logfile"
	"github.com/SirRenix/n5-fangov/internal/profile"
	"github.com/SirRenix/n5-fangov/internal/sdnotify"
	"github.com/SirRenix/n5-fangov/internal/sensor"
	"github.com/SirRenix/n5-fangov/internal/version"
	"github.com/SirRenix/n5-fangov/internal/web"
)

// ---------------------------------------------------------------------------
// Local views on the config (so the CLI never touches config.Config fields
// directly).

// chanSpec is one [[channel]] table.
type chanSpec struct {
	Name     string
	PWM      int
	Sensor   string
	Curve    [][2]int // [temp_c, duty], ascending
	Critical int
	Stop     string // "auto" or fixed duty "0".."255"
	// Hysteresis (degrees C) and MinOn are the curve post-processing keys;
	// zero = off.
	Hysteresis int
	MinOn      time.Duration
	// Ceiling is the configured [[channel]] ceiling (0 = built-in).
	Ceiling int
}

// assistSpec is one [[assist]] table as check shows it.
type assistSpec struct {
	Channel string
	Enabled bool
	Sources []string // sensor ids
}

func assistSpecs(cfg config.Config) []assistSpec {
	out := make([]assistSpec, 0, len(cfg.Assists))
	for _, a := range cfg.Assists {
		s := assistSpec{Channel: a.Channel, Enabled: a.Enabled}
		for _, src := range a.Sources {
			s.Sources = append(s.Sources, src.Sensor)
		}
		out = append(out, s)
	}
	return out
}

// daemonSpec is the subset of [daemon] the commands need.
type daemonSpec struct {
	Interval  time.Duration
	Profile   string // auto | n5pro | nct67xx | it87xx | monitor
	Emergency bool   // the emergency hook is enabled
}

// webSpec is the subset of [web] the commands need.
type webSpec struct {
	Listen       string
	Auth         string // none | basic
	User         string
	PasswordHash string
	AllowedHosts []string // extra Host header values; "*" disables the check
	TLS          string   // auto | off | file
	CertFile     string
	KeyFile      string
	// BehindTLSProxy marks the session cookie Secure on a plain listener
	// that sits behind a TLS reverse proxy ([web] behind_tls_proxy).
	BehindTLSProxy bool
}

// logSpec is the [log] section.
type logSpec struct {
	File      string // "" = journal only
	MaxSizeMB int
	MaxFiles  int
}

func logOf(cfg config.Config) logSpec {
	return logSpec{File: cfg.Log.File, MaxSizeMB: cfg.Log.MaxSizeMB, MaxFiles: cfg.Log.MaxFiles}
}

// passwordHash computes the [web].password_hash value for user/password:
// salted PBKDF2-HMAC-SHA256 (`pbkdf2$<iter>$<salt>$<key>`). The legacy
// sha256("user:password") hex form stays accepted by the daemon.
func passwordHash(user, password string) string { return web.PasswordHash(user, password) }

// verifyPassword checks a password against a stored hash of either form.
func verifyPassword(user, password, stored string) bool {
	return web.VerifyPassword(user, password, stored)
}

// User name and password rules of the account API (config: one rule for
// the parser, the API and the CLI).
var userNameRe = config.UserRe

const (
	passwordMinLen = config.MinPasswordLen
	passwordMaxLen = config.MaxPasswordLen
)

// isLegacyHash reports whether a stored password hash is the unsalted
// sha256("user:password") form (the daemon re-hashes it after the next
// successful login; `check` points at `passwd`).
func isLegacyHash(stored string) bool {
	ph, err := config.ParsePasswordHash(stored)
	return err == nil && ph.Legacy != nil
}

// redactedHash is the placeholder the API and bundles use for the stored
// password hash.
const redactedHash = web.RedactedHash

// redactConfigText replaces the password hash in config text the same way
// GET /api/config does (line forms by regex, the parsed value as a bare
// substring only when it is long enough not to hit other text).
func redactConfigText(raw string) string { return web.RedactRaw(raw) }

// restoreHash puts hash back where a password_hash assignment carries the
// placeholder — the assignment lines only, not comments or other values
// (the same rewrite PUT /api/config uses).
func restoreHash(raw, hash string) string { return web.RestoreHash(raw, hash) }

// setConfigKey edits one key of a top-level table in raw TOML text without
// touching comments or other keys (passwd, setup on an existing file).
func setConfigKey(raw []byte, section, key, value string) []byte {
	return config.SetKey(raw, section, key, value)
}

// tomlString quotes s as a TOML basic string. strconv.Quote is not the
// same grammar: it renders control characters as \x01, which TOML does
// not know (only \b \t \n \f \r \" \\ and \uXXXX are escapes).
func tomlString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		case '\f':
			b.WriteString(`\f`)
		case '\r':
			b.WriteString(`\r`)
		case utf8.RuneError:
			b.WriteString(`\uFFFD`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u%04X`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// saveConfig writes raw atomically.
func saveConfig(path string, raw []byte) error { return config.Save(path, raw) }

// configFileMu serialises every read-modify-write of the config file
// inside the daemon: the account, alert and dashboard stores, the
// editor's Save, a preset apply and a bundle import each rewrite the whole
// file from what they read, so two of them interleaving would drop one
// change. Lock order: actorMu, then the certificate manager's mu (its
// writeMode), then configFileMu, then any store/controller mutex and the
// manager's pinMu (pinConfig).
var configFileMu sync.Mutex

// n5proChannels is the verified N5 Pro channel set.
func n5proChannels() []chanSpec { return channelSpecs(config.Config{Channels: config.N5ProChannels()}) }

// renderConfig builds a fresh config (built-in defaults, the given profile,
// channels and [web] settings) and renders it as TOML (setup).
func renderConfig(profileName string, chans []chanSpec, w webSpec) []byte {
	cfg := config.Default()
	cfg.Daemon.Profile = profileName
	for _, c := range chans {
		cfg.Channels = append(cfg.Channels, config.Channel{
			Name: c.Name, PWM: c.PWM, Sensor: c.Sensor,
			Curve: append([][2]int(nil), c.Curve...), Critical: c.Critical, Stop: c.Stop,
			Hysteresis: c.Hysteresis, MinOn: c.MinOn, Ceiling: c.Ceiling,
		})
	}
	cfg.Web = config.Web{
		Listen: w.Listen, Auth: w.Auth, User: w.User, PasswordHash: w.PasswordHash,
		AllowedHosts: append([]string(nil), w.AllowedHosts...),
		TLS:          w.TLS, CertFile: w.CertFile, KeyFile: w.KeyFile,
		BehindTLSProxy: w.BehindTLSProxy,
	}
	return config.Marshal(cfg)
}

// renderConfigKeep is renderConfig over an existing config (prior, raw
// TOML that parses): setup decides the profile, the profile's channel set
// and [web] listen/auth/user/password_hash/tls; everything else comes from
// prior — [daemon] (but profile), [log], [alert], [dashboard],
// [[schedule]], [[assist]], [web] allowed_hosts/behind_tls_proxy/cert_file/key_file,
// tls = "file" on a non-loopback listener, and per channel (same name and
// pwm) hysteresis and min_on, the ceiling when the sensor is the same.
// Channels on a pwm outside the new set stay when the profile is the same.
// kept names what differs from the built-in defaults, one line each.
type keepResult struct {
	Kept    []string // carried over, differs from the defaults
	Dropped []string // fields of the old file that were invalid: the parser's default is written (names only, no values)
	// AssistDropped names the channels whose [[assist]] table does not fit
	// the new channel set (no such channel, or a source is its own sensor):
	// not written.
	AssistDropped []string
	TLS           string // the [web] tls written
}

func renderConfigKeep(prior []byte, profileName string, chans []chanSpec, w webSpec) ([]byte, keepResult) {
	old, warns, _ := config.Parse(prior)
	var dropped []string
	for _, wn := range warns {
		if !slices.Contains(dropped, wn.Field) {
			dropped = append(dropped, wn.Field)
		}
	}
	var kept []string
	def := config.Default()
	cfg := old.Clone()
	cfg.Daemon.Profile = profileName
	if d := diffKeys(def.Daemon, old.Daemon, "profile"); len(d) > 0 {
		kept = append(kept, "[daemon] "+strings.Join(d, ", "))
	}
	for _, s := range []struct {
		name     string
		def, old any
	}{{"log", def.Log, old.Log}, {"alert", def.Alert, old.Alert}, {"dashboard", def.Dashboard, old.Dashboard}} {
		if d := diffKeys(s.def, s.old); len(d) > 0 {
			kept = append(kept, "["+s.name+"] "+strings.Join(d, ", "))
		}
	}
	if n := len(old.Schedules); n > 0 {
		kept = append(kept, fmt.Sprintf("[[schedule]] %d entries", n))
	}

	cfg.Web.Listen, cfg.Web.Auth, cfg.Web.User, cfg.Web.PasswordHash, cfg.Web.TLS = w.Listen, w.Auth, w.User, w.PasswordHash, w.TLS
	if old.Web.TLS == "file" && !isLoopbackListen(w.Listen) {
		cfg.Web.TLS = "file"
		kept = append(kept, "[web] tls = \"file\" with cert_file/key_file")
	}
	if d := diffKeys(config.Web{}, config.Web{AllowedHosts: old.Web.AllowedHosts, BehindTLSProxy: old.Web.BehindTLSProxy}); len(d) > 0 {
		kept = append(kept, "[web] "+strings.Join(d, ", "))
	}

	cfg.Channels = nil
	used := map[int]bool{}
	for _, c := range chans {
		ch := config.Channel{
			Name: c.Name, PWM: c.PWM, Sensor: c.Sensor,
			Curve: append([][2]int(nil), c.Curve...), Critical: c.Critical, Stop: c.Stop,
			Hysteresis: c.Hysteresis, MinOn: c.MinOn, Ceiling: c.Ceiling,
		}
		used[c.PWM] = true
		if o := old.Channel(c.Name); o != nil && o.PWM == c.PWM {
			var parts []string
			if o.Hysteresis != 0 {
				ch.Hysteresis = o.Hysteresis
				parts = append(parts, fmt.Sprintf("hysteresis %d", o.Hysteresis))
			}
			if o.MinOn != 0 {
				ch.MinOn = o.MinOn
				parts = append(parts, "min_on "+o.MinOn.String())
			}
			if o.Ceiling != 0 && o.Sensor == c.Sensor {
				ch.Ceiling = o.Ceiling
				parts = append(parts, fmt.Sprintf("ceiling %d", o.Ceiling))
			}
			if len(parts) > 0 {
				kept = append(kept, "channel "+c.Name+": "+strings.Join(parts, ", "))
			}
		}
		cfg.Channels = append(cfg.Channels, ch)
	}
	if old.Daemon.Profile == profileName || old.Daemon.Profile == "auto" {
		for _, o := range old.Channels {
			if !used[o.PWM] && (&config.Config{Channels: cfg.Channels}).Channel(o.Name) == nil {
				cfg.Channels = append(cfg.Channels, o)
				kept = append(kept, fmt.Sprintf("channel %s (pwm%d)", o.Name, o.PWM))
			}
		}
	}
	// [[assist]] tables survive only when they still fit the new channel set
	// (the channel exists, no source is that channel's own sensor): what the
	// parser would drop at the next start is not written and named as dropped
	var assistDropped []string
	if len(old.Assists) > 0 {
		back, _, perr := config.Parse(config.Marshal(cfg))
		var keptA []string
		valid := []config.Assist{}
		for _, a := range old.Assists {
			if perr == nil && back.Assist(a.Channel) != nil {
				keptA = append(keptA, a.Channel)
				valid = append(valid, *back.Assist(a.Channel))
				continue
			}
			assistDropped = append(assistDropped, a.Channel)
		}
		cfg.Assists = config.CloneAssists(valid)
		if len(keptA) > 0 {
			kept = append(kept, "[[assist]] "+strings.Join(keptA, ", "))
		}
	}
	return config.Marshal(cfg), keepResult{Kept: kept, Dropped: dropped, AssistDropped: assistDropped, TLS: cfg.Web.TLS}
}

// diffKeys lists the TOML keys (struct tag names) of two values of the
// same struct type whose fields differ; empty slices count as equal to
// nil. skip names keys to leave out.
func diffKeys(a, b any, skip ...string) []string {
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	var out []string
	for i := 0; i < va.NumField(); i++ {
		name, _, _ := strings.Cut(va.Type().Field(i).Tag.Get("toml"), ",")
		if name == "" || name == "-" || slices.Contains(skip, name) {
			continue
		}
		fa, fb := va.Field(i), vb.Field(i)
		if fa.Kind() == reflect.Slice && fa.Len() == 0 && fb.Len() == 0 {
			continue
		}
		if !reflect.DeepEqual(fa.Interface(), fb.Interface()) {
			out = append(out, name)
		}
	}
	return out
}

func warningStrings(warns []config.Warning) []string {
	msgs := make([]string, 0, len(warns))
	for _, w := range warns {
		msgs = append(msgs, w.String())
	}
	return msgs
}

// loadConfig reads the config file. Per DESIGN rule 8 a broken file never
// prevents start: the returned Config is always usable (defaults filled in),
// warnings describe what was replaced. A missing file yields the defaults
// plus one warning and no error; err is only set for read errors and TOML
// syntax errors (defaults are in cfg in both cases).
func loadConfig(path string) (config.Config, []string, error) {
	cfg, warns, err := config.Load(path)
	return cfg, warningStrings(warns), err
}

// parseConfig validates raw TOML text without touching the file system. A
// syntax error is reported as a warning and yields the defaults.
func parseConfig(raw []byte) (config.Config, []string) {
	cfg, warns, _ := config.Parse(raw)
	return cfg, warningStrings(warns)
}

// parseConfigErr is parseConfig with the syntax error exposed (bundle
// import refuses on it).
func parseConfigErr(raw []byte) (config.Config, []string, error) {
	cfg, warns, err := config.Parse(raw)
	return cfg, warningStrings(warns), err
}

func channelSpecs(cfg config.Config) []chanSpec {
	out := make([]chanSpec, 0, len(cfg.Channels))
	for _, c := range cfg.Channels {
		out = append(out, chanSpec{
			Name:       c.Name,
			PWM:        c.PWM,
			Sensor:     c.Sensor,
			Curve:      append([][2]int(nil), c.Curve...),
			Critical:   c.Critical,
			Stop:       c.Stop,
			Hysteresis: c.Hysteresis,
			MinOn:      c.MinOn,
			Ceiling:    c.Ceiling,
		})
	}
	return out
}

// sanitizeChannelSpecs applies control.SanitizeChannels to a channel list:
// on the n5pro profile pwm1..3 missing from the config are added with the
// built-in defaults and pwm3 never keeps stop="auto" (after the hand-back the
// EC regulates it to a target speed from an EC table keyed on EC 0x06,
// derived from firmware; whether that follows disk
// temperature is open). Other profiles come back unchanged. notes
// carries one line per correction (what serve logs and alerts).
func sanitizeChannelSpecs(profileName string, chans []chanSpec) (out []chanSpec, notes []string) {
	in := make([]config.Channel, 0, len(chans))
	for _, c := range chans {
		in = append(in, config.Channel{
			Name:       c.Name,
			PWM:        c.PWM,
			Sensor:     c.Sensor,
			Curve:      append([][2]int(nil), c.Curve...),
			Critical:   c.Critical,
			Stop:       c.Stop,
			Hysteresis: c.Hysteresis,
			MinOn:      c.MinOn,
			Ceiling:    c.Ceiling,
		})
	}
	fixed, notes := control.SanitizeChannels(profileName, in)
	return channelSpecs(config.Config{Channels: fixed}), notes
}

// safeDutyOf is the duty a channel holds while its sensor is unusable
// (control.safeDuty): the fixed stop duty when configured, else 255.
func safeDutyOf(c chanSpec) string {
	if d, fixed := (config.Channel{Stop: c.Stop}).StopDuty(); fixed {
		return strconv.Itoa(d) + " (configured stop duty)"
	}
	return "255"
}

// configUnreadable reports whether a loadConfig error means the file exists
// but cannot be read (as opposed to a TOML syntax error, which serve
// survives on the built-in defaults).
func configUnreadable(err error) bool { return errors.Is(err, config.ErrUnreadable) }

// isLoopbackListen reports whether a [web].listen value binds loopback only.
func isLoopbackListen(listen string) bool { return config.IsLoopbackListen(listen) }

func daemonOf(cfg config.Config) daemonSpec {
	return daemonSpec{
		Interval:  cfg.Daemon.Interval,
		Profile:   cfg.Daemon.Profile,
		Emergency: cfg.Daemon.Emergency,
	}
}

func webOf(cfg config.Config) webSpec {
	return webSpec{
		Listen:         cfg.Web.Listen,
		Auth:           cfg.Web.Auth,
		User:           cfg.Web.User,
		PasswordHash:   cfg.Web.PasswordHash,
		AllowedHosts:   append([]string(nil), cfg.Web.AllowedHosts...),
		TLS:            cfg.Web.TLS,
		CertFile:       cfg.Web.CertFile,
		KeyFile:        cfg.Web.KeyFile,
		BehindTLSProxy: cfg.Web.BehindTLSProxy,
	}
}

// ---------------------------------------------------------------------------
// Profiles and sensors.

func allProfiles() []profile.Profile { return profile.All() }

// detectDevice resolves want ("auto" or a profile name) to a Device.
func detectDevice(fs *hwmon.FS, want string) (profile.Device, error) {
	return profile.Detect(fs, want)
}

// listHwmon returns every hwmon device directory (read-only).
func listHwmon(fs *hwmon.FS) ([]hwmon.Device, error) { return fs.List() }

// readIntPath reads an integer sysfs attribute by absolute path.
func readIntPath(fs *hwmon.FS, path string) (int, error) { return fs.ReadInt(path) }

// sensorFactory creates a sensor.Source from its id ("k10temp", "nvme:max", ...).
type sensorFactory func(id string) (sensor.Source, error)

func newSensorFactory(fs *hwmon.FS, dev profile.Device) sensorFactory {
	return func(id string) (sensor.Source, error) { return sensor.Parse(id, fs, dev) }
}

// diskKindResolver classifies disk:<dev> ids for the built-in ceilings
// (sensor.BuiltinCeiling): "ssd", "hdd" or "".
func diskKindResolver(fs *hwmon.FS) func(dev string) string {
	return func(dev string) string { return sensor.DiskKind(fs, dev) }
}

// builtinCeiling is the built-in ceiling of a channel sensor on this host
// (composite: the lowest part), before any [[channel]] ceiling lowers it.
func builtinCeiling(fs *hwmon.FS, id string) int {
	return sensor.BuiltinCeiling(id, diskKindResolver(fs))
}

// effectiveCeiling is builtinCeiling lowered by a configured [[channel]]
// ceiling (> 0) — the value the daemon runs with (its lowest part).
func effectiveCeiling(fs *hwmon.FS, id string, configured int) int {
	return sensor.EffectiveCeiling(id, configured, diskKindResolver(fs))
}

// controlFactory adapts sensorFactory to the controller's interface type.
// A nil sensor.Source must not become a non-nil SensorReader, hence the
// explicit error branch.
func (f sensorFactory) controlFactory() control.SensorFactory {
	return func(id string) (control.SensorReader, error) {
		s, err := f(id)
		if err != nil {
			return nil, err
		}
		return s, nil
	}
}

// readTempC reads a source and returns degrees Celsius.
func readTempC(src sensor.Source) (float64, error) {
	mc, err := src.Read()
	if err != nil {
		return 0, err
	}
	return float64(mc) / 1000, nil
}

// sensorInfo is one selectable sensor id with a description. Kind is
// "ssd" or "hdd" for disk:<dev> ids, else empty.
type sensorInfo struct {
	ID          string
	Description string
	Kind        string
}

// knownSensors lists the sensor ids that resolve on this machine plus the
// generic patterns (hwmon:<name>:tempN, ec:<label>) at the end.
func knownSensors(fs *hwmon.FS, dev profile.Device) []sensorInfo {
	infos := sensor.Known(fs, dev)
	out := make([]sensorInfo, 0, len(infos))
	for _, i := range infos {
		out = append(out, sensorInfo{ID: i.ID, Description: i.Description, Kind: i.Kind})
	}
	return out
}

// ---------------------------------------------------------------------------
// Alerts, controller, sd_notify.

// newAlerter builds the sink for the [alert] section of the default
// config file (offline paths: the onfailure `alert` command, the apt
// hook's `check --after-update`), so "off" or "log" are honoured there
// too. An unreadable config means transport "auto". The delivery is
// also recorded in the state directory's history when that file exists,
// and marked in the event log (cliEventLog).
func newAlerter() alert.Sink {
	cfg, _, _ := config.Load(defaultConfigPath)
	sink, _ := alert.NewForConfig(alertConfig(cfg.Alert), log.Default())
	path := alertsPath(stateDir())
	if _, err := os.Stat(path); err != nil {
		path = ""
	}
	r := alert.NewRing(sink, path, log.Default())
	r.SetOnRecord(alertMarker(cliEventLog(), events.ByCLI))
	return r
}

// sendAlert delivers one alert immediately (no cooldown). Used by the
// hidden `alert` subcommand (onfailure unit); serve uses sendAlertCooled.
// The error is the delivery failure, logged here; a sink that cannot report
// one counts as delivered.
func sendAlert(a alert.Sink, kind, msg string) error {
	s, ok := a.(alert.Sender)
	if !ok {
		a.Alert(kind, msg)
		return nil
	}
	err := s.Send(kind, msg)
	if err != nil {
		log.Printf("alert: %v", err)
	}
	return err
}

// startAlertCooldown is the minimum gap between two start-up alerts of the
// same kind. A daemon caught in a restart loop (Restart=always, RestartSec=5)
// would otherwise send one PVE notification per attempt.
const startAlertCooldown = 30 * time.Minute

// startAlertRetry is what is left of startAlertCooldown after a failed
// delivery (control.alertRetry for the start-up alerts).
const startAlertRetry = 2 * time.Minute

// sendAlertCooled delivers an alert unless one of the same kind went out
// within startAlertCooldown (see stampAlert). An unusable run dir means no
// cooldown (alert always sent).
func sendAlertCooled(runDir string, a alert.Sink, kind, msg string) {
	if !stampAlert(runDir, kind, msg) {
		return
	}
	if sendAlert(a, kind, msg) != nil {
		cutStamp(runDir, kind)
	}
}

// cutStamp shortens the cooldown of a start-up alert that was not
// delivered to startAlertRetry, so the next one of the kind is not
// suppressed for a delivery that never happened.
func cutStamp(runDir, kind string) {
	if runDir == "" {
		return
	}
	ts := time.Now().Add(startAlertRetry - startAlertCooldown).Unix()
	stamp := filepath.Join(runDir, "alert."+kind)
	if err := os.WriteFile(stamp, []byte(strconv.FormatInt(ts, 10)+"\n"), 0o644); err != nil {
		log.Printf("alert stamp %s: %v", stamp, err)
	}
}

// stampAlert is the cooldown half of a start-up alert: false when one of
// the same kind went out within startAlertCooldown (logged as suppressed),
// else the stamp is written and true says "deliver". The stamp lives in
// <runDir>/alert.<kind> in the same format the controller uses (unix
// seconds), so the two cooldowns are one: a "config" alert from serve also
// silences the controller's "config" alert for the period and vice versa.
// Without a run dir there is no cooldown (always true).
func stampAlert(runDir, kind, msg string) bool {
	if runDir == "" {
		return true
	}
	stamp := filepath.Join(runDir, "alert."+kind)
	now := time.Now().Unix()
	if b, err := os.ReadFile(stamp); err == nil {
		if last, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil && now-last >= 0 && now-last < int64(startAlertCooldown.Seconds()) {
			log.Printf("ALERT[%s] suppressed (last one %s ago, cooldown %s): %s", kind,
				(time.Duration(now-last) * time.Second).String(), startAlertCooldown, firstLine(msg))
			return false
		}
	}
	if err := os.WriteFile(stamp, []byte(strconv.FormatInt(now, 10)+"\n"), 0o644); err != nil {
		log.Printf("alert stamp %s: %v", stamp, err)
	}
	return true
}

// startAlert delivers a start-up alert on its own goroutine for the alerts
// serve raises before the loop runs. The cooldown stamp is checked and
// written here, synchronously, before the goroutine starts: a restart loop
// (or an early exit of serve right after this call) must still see
// it. The delivery — up to Timeout plus WaitDelay of perl or mail — does
// not hold up the first cycle and READY=1. A sink panic costs the alert,
// not the daemon.
func startAlert(runDir string, a alert.Sink, kind, msg string) {
	if !stampAlert(runDir, kind, msg) {
		return
	}
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("%salert sink panicked delivering %s: %v", logError, kind, r)
				cutStamp(runDir, kind)
			}
		}()
		if sendAlert(a, kind, msg) != nil {
			cutStamp(runDir, kind)
		}
	}()
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// failsafeDevice puts every channel into its safe state without a
// controller (ExecStopPost). The channel list is completed and corrected
// the same way the daemon does it (N5 Pro: pwm1..3 always, pwm3 never
// "auto"); one log line per channel goes to logger.
func failsafeDevice(dev profile.Device, cfg config.Config, logger *log.Logger) error {
	var l control.Logger
	if logger != nil {
		l = logger
	}
	return control.Failsafe(dev, cfg, l)
}

// controlOpts is what serve passes to the controller besides config/device.
type controlOpts struct {
	DryRun      bool
	RunDir      string                  // state.json, override.<name>, alert stamps
	HistoryFile string                  // <state dir>/history.json; "" = memory only
	DiskKind    func(dev string) string // disk:<dev> kinds for the built-in ceilings
	HWStatus    string                  // hardware status of this box (hwstatus), snapshot hw_status
	Events      events.Recorder         // the event queue; nil = no events

	// PanicRefusal: why a full cooling cannot work (read-only driver); nil = none
	PanicRefusal func() string
}

// The controller reads delivery failures from the sink serve hands it (#72).
var _ control.AlertSender = (*alert.Ring)(nil)

func newController(cfg config.Config, dev profile.Device, f sensorFactory, a alert.Sink, o controlOpts) (*control.Controller, error) {
	return control.New(cfg, dev, f.controlFactory(), a, control.Options{
		DryRun:      o.DryRun,
		RunDir:      o.RunDir,
		HistoryFile: o.HistoryFile,
		DiskKind:    o.DiskKind,
		HWStatus:    o.HWStatus,
		Events:      o.Events,
		Logger:      log.Default(),
		Notify:      func() { noteNotify("WATCHDOG=1", sdnotify.Watchdog()) },
		Status:      func(s string) { noteNotify("STATUS", sdnotify.Status(s)) },

		PanicRefusal: o.PanicRefusal,
	})
}

// notifyMu guards notifyErr: the last sd_notify error text, logged when it
// changes and cleared (with a line) when a send works again. A broken
// NOTIFY_SOCKET otherwise ends in a silent watchdog kill with only
// systemd's side of the story in the journal.
var (
	notifyMu  sync.Mutex
	notifyErr string
)

func noteNotify(what string, err error) {
	notifyMu.Lock()
	defer notifyMu.Unlock()
	if err == nil {
		if notifyErr != "" {
			log.Printf("sd_notify %s works again", what)
			notifyErr = ""
		}
		return
	}
	if msg := err.Error(); msg != notifyErr {
		notifyErr = msg
		log.Printf("%ssd_notify %s failed: %v (systemd may restart the daemon on the watchdog)", logWarning, what, err)
	}
}

// runController blocks until ctx is done or the loop fails fatally. The
// controller performs its own SafeStop when Run returns.
func runController(ctx context.Context, c *control.Controller) error { return c.Run(ctx) }

// stopController performs the profile-defined SafeStop on every channel.
// Idempotent; a no-op when Run already did it.
func stopController(c *control.Controller) { c.Stop() }

// controllerLastCycle is when the loop last finished a cycle (zero before
// the first); controllerInterval is the active cycle interval.
func controllerLastCycle(c *control.Controller) time.Time    { return c.LastCycle() }
func controllerInterval(c *control.Controller) time.Duration { return c.Interval() }

// controllerConfig is a copy of the configuration the controller runs with.
func controllerConfig(c *control.Controller) config.Config { return c.Config() }

func notifyReady()    { noteNotify("READY=1", sdnotify.Ready()) }
func notifyStopping() { noteNotify("STOPPING=1", sdnotify.Stopping()) }
func notifyWatchdog() { noteNotify("WATCHDOG=1", sdnotify.Watchdog()) }

// ---------------------------------------------------------------------------
// Web handler and IPC.

// webDeps is the local view of web.Deps.
type webDeps struct {
	Service    control.Service
	ConfigPath string
	PresetDir  string
	Device     profile.Device // detected device; its profile is "active"
	Sysfs      *hwmon.FS
	Web        webSpec
	Log        logStore    // file store when [log].file is set, else the journal
	Bundle     bundle      // settings export/import
	TLS        bool        // the TCP listener serves HTTPS (HSTS)
	TLSMgr     *tlsManager // certificate manager behind /api/tls (nil: 501)
	TLSHosts   []string    // SAN hosts reported by GET /api/tls
	// ConfigPin is applied to every config text written through the API
	// (PUT /api/config, preset apply; the bundle carries its own): the
	// certificate manager re-applies its [web] tls keys. nil: none.
	ConfigPin func(raw []byte) []byte

	// Stores behind the dashboard APIs (wiring_account.go, wiring_alerts.go,
	// wiring_dashboard.go).
	SessionFile string          // <state dir>/sessions.json; "" = memory only
	TokenFile   string          // <state dir>/tokens.json; "" = memory only
	Account     *accountStore   // /api/account (nil: 501)
	Alerts      *alertManager   // /api/alerts (nil: 501)
	Dashboard   *dashboardStore // /api/dashboard (nil: 501)
	Assist      *assistStore    // /api/assist (nil: 501)
	Preview     *previewer      // /api/preview (nil: 501)
	// System backs GET /api/system (hardware inventory; see wiring_sysinfo.go). nil: 501.
	System *systemCollector
	// Schedules backs GET /api/schedules (scheduler.go). nil: 501.
	Schedules *scheduler
	// Channels is the controller's channel order for the history CSV
	// columns; nil: the snapshot's order.
	Channels func() []string
	// Health backs GET /api/driver and GET /api/health (wiring_health.go);
	// nil: 501. Interval sets the /healthz grace (healthGraceCycles cycles).
	Health   *healthView
	Interval time.Duration
	// Events backs GET /api/events and records the operator's actions;
	// nil: 501.
	Events *events.Log
	// Panic backs POST /api/panic (the controller); nil: 501.
	Panic *control.Controller
	// Versions backs /api/config/versions (wiring_versions.go); nil: 501,
	// and no caller attribution.
	Versions *fileVersions
}

// logStore is the log read side (web.LogStore, DESIGN "Web and API"): implemented by
// *logfile.Writer for the file and by journalLogStore without one.
type logStore interface {
	Lines(n int) ([]string, error)
	Export(w io.Writer) error
	Clear() error
	Path() string
}

// bundle is the settings bundle (web.Bundle, DESIGN "Web and API").
type bundle interface {
	Export() ([]byte, error)
	Import(b []byte) (restartRequired bool, warnings []string, err error)
}

// webServer exposes the two handler flavours of internal/web: the TCP one
// enforces CSRF and optional basic auth, the socket one does not.
type webServer struct {
	TCP      http.Handler
	Socket   http.Handler
	serve    func(ctx context.Context, ln net.Listener) error
	serveTLS func(ctx context.Context, ln net.Listener, mgr *tlsManager) error
}

// ServeTCP serves the TCP handler on ln until ctx is done.
func (s webServer) ServeTCP(ctx context.Context, ln net.Listener) error { return s.serve(ctx, ln) }

// ServeTLS serves the TCP handler over TLS with the certificate the
// manager holds (hot-swappable) until ctx is done.
func (s webServer) ServeTLS(ctx context.Context, ln net.Listener, mgr *tlsManager) error {
	return s.serveTLS(ctx, ln, mgr)
}

func newWebServer(d webDeps) webServer {
	active := ""
	if d.Device != nil {
		active = d.Device.Profile().Name()
	}
	// the machine's key for the hardware status, read once (DMI is static)
	var id hwstatus.Identity
	if d.Sysfs != nil {
		id = hwstatus.ReadIdentity(d.Sysfs.Root)
	}
	profiles := func() []web.ProfileInfo {
		var out []web.ProfileInfo
		for _, p := range profile.All() {
			hs := hwstatus.ForProfile(p.Name(), id)
			out = append(out, web.ProfileInfo{
				Name: p.Name(), Title: p.Title(), Verified: hs.Status.Verified(), HWStatus: string(hs.Status), Notes: p.Notes(),
				Active: p.Name() == active,
			})
		}
		return out
	}
	// sensors lists the selectable ids; concrete ids (no "<...>" pattern)
	// carry a live reading so the curve editor can show it.
	sensors := func() []web.SensorInfo {
		var out []web.SensorInfo
		for _, i := range sensor.Known(d.Sysfs, d.Device) {
			info := web.SensorInfo{ID: i.ID, Description: i.Description, Kind: i.Kind}
			if !strings.Contains(i.ID, "<") {
				if src, err := sensor.Parse(i.ID, d.Sysfs, d.Device); err == nil {
					if t, err := readTempC(src); err == nil {
						info.Temp = &t
					}
				}
			}
			out = append(out, info)
		}
		return out
	}
	// Host header allow-list (DNS rebinding): the listen host itself plus
	// [web].allowed_hosts; IP literals and localhost always pass.
	allowed := append([]string(nil), d.Web.AllowedHosts...)
	if h, _, err := net.SplitHostPort(d.Web.Listen); err == nil && h != "" {
		allowed = append(allowed, h)
	}
	deps := web.Deps{
		Service: d.Service,
		Config:  fileConfigStore{path: d.ConfigPath, pin: d.ConfigPin},
		Validate: func(raw []byte) ([]string, error) {
			_, warns, err := config.Parse(raw)
			return warningStrings(warns), err
		},
		Presets:        dirPresetStore{dir: d.PresetDir, cfgPath: d.ConfigPath, svc: d.Service, pin: d.ConfigPin, profile: active},
		Profiles:       profiles,
		Version:        version.Version,
		Auth:           web.AuthConfig{Mode: d.Web.Auth, User: d.Web.User, PasswordHash: d.Web.PasswordHash},
		Sensors:        sensors,
		AllowedHosts:   allowed,
		Logf:           log.Printf,
		BehindTLSProxy: d.Web.BehindTLSProxy,
	}
	if d.Log == nil {
		d.Log = journalLogStore{}
	}
	applyTLSDeps(&deps, d)
	applyStoreDeps(&deps, d)
	applySystemDeps(&deps, d.System)
	if d.Schedules != nil {
		deps.Schedules = d.Schedules.Status
	}
	deps.Channels = d.Channels
	if d.Events != nil {
		deps.Events = d.Events
	}
	if d.Panic != nil {
		deps.Panic = d.Panic
	}
	if d.Versions != nil {
		deps.Versions = d.Versions
		deps.ConfigActor = withActor
	}
	applyHealthDeps(&deps, d.Health, d.Interval)
	s := web.New(deps)
	return webServer{TCP: s.Handler(), Socket: s.SocketHandler(), serve: s.Serve, serveTLS: serveTLSFunc(s)}
}

// applyStoreDeps sets SessionFile, TokenFile, Account, Alerts, Dashboard
// and About. A typed nil must not become a non-nil interface, hence the
// checks.
func applyStoreDeps(deps *web.Deps, d webDeps) {
	deps.SessionFile = d.SessionFile
	deps.TokenFile = d.TokenFile
	if d.Account != nil {
		deps.Account = d.Account
	}
	if d.Alerts != nil {
		deps.Alerts = d.Alerts
	}
	if d.Dashboard != nil {
		deps.Dashboard = d.Dashboard
	}
	if d.Assist != nil {
		deps.Assist = d.Assist
	}
	if d.Preview != nil {
		deps.Preview = d.Preview
	}
	deps.About = aboutInfo()
}

// journalLogStore is the logStore without a log file: Lines and Export
// come from journalctl, Clear is refused (the journal is never touched).
type journalLogStore struct{}

func (journalLogStore) Lines(n int) ([]string, error) {
	return journalLines(unitName, n, journalTimeout)
}

// Export streams the newest journalExportLines lines. journalctl over a
// large journal takes a while, hence the longer bound than for Lines.
func (journalLogStore) Export(w io.Writer) error {
	lines, err := journalLines(unitName, journalExportLines, journalExportTimeout)
	if err != nil {
		return err
	}
	for _, l := range lines {
		if _, err := io.WriteString(w, l+"\n"); err != nil {
			return err
		}
	}
	return nil
}

// Clear is refused with errors.ErrUnsupported so the API answers 501, not
// 500: there is nothing to clear, the journal is never touched.
func (journalLogStore) Clear() error {
	return fmt.Errorf("no log file configured ([log].file is empty); the journal is not cleared: %w", errors.ErrUnsupported)
}

func (journalLogStore) Path() string { return "" }

// newLogFile opens the rotating log file of [log].
func newLogFile(l logSpec) (*logfile.Writer, error) {
	return logfile.New(l.File, l.MaxSizeMB, l.MaxFiles)
}

// teeLog makes the standard logger write to stdout (journald) and, stamped
// with the local time and without the priority prefix, to w.
func teeLog(w io.Writer) { log.SetOutput(io.MultiWriter(os.Stdout, logfile.Timestamped(w))) }

// journald priority prefixes for lines that are more than information:
// journald files a stdout line starting with "<N>" at that priority, so
// `journalctl -p warning` shows alerts, fatal errors and warnings. The
// log file gets the line without the prefix (teeLog).
const (
	logError   = logfile.PrefixErr
	logWarning = logfile.PrefixWarning
)

// Read-side helpers for the CLI on a file the daemon owns.
func readLogLines(path string, n int) ([]string, error) { return logfile.ReadLines(path, n) }
func exportLogFile(path string, w io.Writer) error      { return logfile.ExportFile(path, w) }
func truncateLogFile(path string) error                 { return logfile.Truncate(path) }

// Restart sentinel of Service.Reload (channel set / profile changed).
func isRestartRequired(err error) bool { return errors.Is(err, control.ErrRestartRequired) }
func errRestartRequired() error        { return control.ErrRestartRequired }

// Config text helpers for bundles and setup.
func defaultConfigRaw() []byte { return config.Marshal(config.Default()) }

// fileConfigStore backs GET/PUT /api/config with the TOML file. pin
// is applied to the text before it is written: the certificate manager
// owns [web] tls/cert_file/key_file, a stale editor copy cannot revert them.
type fileConfigStore struct {
	path string
	pin  func([]byte) []byte
}

// Raw returns the current file content; a missing file reads as the
// built-in defaults so the editor has something to start from.
func (s fileConfigStore) Raw() ([]byte, error) {
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return config.Marshal(config.Default()), nil
	}
	return raw, err
}

// Save rejects TOML syntax errors and writes raw atomically. Per-field
// warnings do not block the write (rule 8); they are logged here and again
// by the controller's Reload.
func (s fileConfigStore) Save(raw []byte) error {
	_, warns, err := config.Parse(raw)
	if err != nil {
		return err
	}
	configFileMu.Lock()
	defer configFileMu.Unlock()
	if s.pin != nil {
		raw = s.pin(raw)
	}
	for _, w := range warns {
		log.Printf("config save: %s", w)
	}
	return saveConfigWhy(s.path, raw, "editor")
}

// Parsed makes GET /api/config also carry the validated config in TOML
// layout (lowercase keys, durations as strings) plus the parse warnings.
func (s fileConfigStore) Parsed() (any, error) {
	raw, err := s.Raw()
	if err != nil {
		return nil, err
	}
	cfg, warns, err := config.Parse(raw)
	if err != nil {
		return nil, err
	}
	return configJSON(cfg, warns), nil
}

// configJSON renders cfg the way the TOML file is laid out.
func configJSON(cfg config.Config, warns []config.Warning) map[string]any {
	d := cfg.Daemon
	chans := make([]map[string]any, 0, len(cfg.Channels))
	for _, c := range cfg.Channels {
		chans = append(chans, map[string]any{
			"name": c.Name, "pwm": c.PWM, "sensor": c.Sensor, "curve": c.Curve,
			"critical": c.Critical, "stop": c.Stop,
			"hysteresis": c.Hysteresis, "min_on": c.MinOn.String(), "ceiling": c.Ceiling,
		})
	}
	assists := make([]map[string]any, 0, len(cfg.Assists))
	for _, a := range cfg.Assists {
		srcs := make([]map[string]any, 0, len(a.Sources))
		for _, s := range a.Sources {
			srcs = append(srcs, map[string]any{"sensor": s.Sensor, "start": s.Start, "full": s.Full, "boost": s.Boost})
		}
		assists = append(assists, map[string]any{
			"channel": a.Channel, "enabled": a.Enabled, "hysteresis": a.Hysteresis, "min_on": a.MinOn.String(), "source": srcs,
		})
	}
	scheds := make([]map[string]any, 0, len(cfg.Schedules))
	for _, s := range cfg.Schedules {
		scheds = append(scheds, map[string]any{
			"preset": s.Preset, "from": s.From, "to": s.To, "days": nonNilStrings(s.Days),
		})
	}
	return map[string]any{
		"daemon": map[string]any{
			"interval": d.Interval.String(), "step_up": d.StepUp, "step_down": d.StepDown,
			"stall_min_duty": d.StallMinDuty, "stall_cycles": d.StallCycles, "stale_cycles": d.StaleCycles,
			"alert_cooldown": d.AlertCooldown.String(), "log_every": d.LogEvery, "profile": d.Profile,
			"emergency": d.Emergency, "emergency_cycles": d.EmergencyCycles,
		},
		"web": map[string]any{
			"listen": cfg.Web.Listen, "auth": cfg.Web.Auth, "user": cfg.Web.User,
			"password_hash": cfg.Web.PasswordHash, // redacted by the web layer before it leaves the daemon
			"allowed_hosts": nonNilStrings(cfg.Web.AllowedHosts),
			"tls":           cfg.Web.TLS, "cert_file": cfg.Web.CertFile, "key_file": cfg.Web.KeyFile,
			"behind_tls_proxy": cfg.Web.BehindTLSProxy,
		},
		"log": map[string]any{
			"file": cfg.Log.File, "max_size_mb": cfg.Log.MaxSizeMB, "max_files": cfg.Log.MaxFiles,
		},
		"alert": map[string]any{
			"transport": cfg.Alert.Transport, "mail_to": cfg.Alert.MailTo,
			"webhook_url": cfg.Alert.WebhookURL, "webhook_format": cfg.Alert.WebhookFormat,
		},
		"dashboard": map[string]any{
			"sensors": nonNilStrings(cfg.Dashboard.Sensors),
		},
		"channel":  chans,
		"schedule": scheds,
		"assist":   assists,
		"warnings": warningStrings(warns),
	}
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// serveIPC serves handler on the unix socket until ctx is done.
func serveIPC(ctx context.Context, sock string, h http.Handler) error {
	return ipc.Serve(ctx, sock, h)
}

// ipcClient returns an http.Client that dials the unix socket; any host in
// the URL is accepted.
func ipcClient(sock string) *http.Client { return ipc.Client(sock) }
