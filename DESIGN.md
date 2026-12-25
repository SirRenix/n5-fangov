# n5-fangov — Design Contract

Guarded fan control for Proxmox VE and Debian. One static Go binary: daemon (regulation
loop + HTTP API + embedded dashboard), CLI over a unix socket, hardware profiles.
Built and run on the Minisforum N5 Pro (IT5571 EC via `minisforum_n5_it5571`); its hardware
status per board, BIOS and EC firmware comes from the driver repository's TESTSPEC results
(`internal/hwstatus`). The generic hwmon profiles (NCT67xx, IT87xx, monitoring-only) ship
as "from documentation, untested".

This file is the contract between packages as it stands for the current release
(`n5-fangov version`; history in [CHANGELOG.md](CHANGELOG.md)). Every builder follows it;
deviations are written here first, then implemented. Where the text and the code
disagree, the code is a bug or the text is — never a third state; fix one. Operator-facing
behaviour is described in [docs/](docs/README.md), the deploy file layout in
[docs/01-install.md](docs/01-install.md#file-layout).

## 1. Non-negotiable rules

1. **The daemon is the only thing that touches hardware.** Web UI and CLI only send
   requests; the daemon validates and decides. If the UI dies, fans do not change.
2. **Never write `pwmN` without `pwmN_enable` in manual mode first** (profile knows how).
3. **Every write is read back and verified.** Mismatch → write error path.
4. **Any failure that leaves a channel's state unknown → that channel goes to 255.**
5. **Critical temperature → 255 immediately, no slew, even in manual override.**
6. **Stall (RPM 0 at duty ≥ stall_min_duty for N cycles) → 255, alert, auto-recovery.**
7. **On stop: profile-defined safe state** (N5 Pro: CPU/SSD → EC auto, HDD → fixed stop duty,
   because after the hand-back the EC regulates the HDD channel to a target speed from an
   EC table keyed on EC 0x06 (stepping measured 17.10.2026, table derived from firmware 0.14), but whether it
   follows the disk temperature is open).
8. **Config errors never prevent start**: invalid values → built-in defaults + warning + alert.
9. Go toolchain as pinned in `go.mod`, `CGO_ENABLED=0`, dependencies:
   `github.com/BurntSushi/toml` only. No cgo, no systemd library (sd_notify is a 20-line
   unix datagram write).
10. `/sys` root is overridable via `N5FANGOV_SYSFS` (tests use a fake tree under `testdata/`).
11. All user-facing strings English. Comments English. Logs to stdout (journald).

## 2. Layout

```
cmd/n5-fangov/
  main.go            dispatch only: subcommand registry, usage, exit codes 0/1/2
  serve.go           the daemon, split by stage: serveConfig (config, log file, alerts),
                     serveDevice (profile, controller), serveWeb (TLS, listeners, stores),
                     serveRun (goroutines, watchdog ticker, READY, wait, stop); cmdServe glues them
  scheduler.go       preset schedules ([[schedule]]): ticker, transition → preset apply, `schedule` alert
  setup.go           setup, passwd (interactive prompts, password from file/stdin)
  cli.go             status, set, auto, curve, log (socket client, state.json fallback)
  check.go           check [--quiet] [--after-update] [--unit-start]   (ExecStartPre, apt hook)
  detect.go          detect
  testrun.go         test <ch> [--force]
  failsafe.go        failsafe (ExecStopPost)
  cert.go/cert_cli.go, tlsmgr.go   certificate manager (TLSMgr) and `cert` CLI
  alerts_cli.go      alerts status|test|template
  events_cli.go      events [--since] [--kind]... [--json] (socket, else events.json read-only)
  token_cli.go       token create|list|revoke (socket; the daemon owns tokens.json)
  system_cli.go      system [--json]
  bundle.go          export, import (settings bundle)
  wiring.go          core adapters: config specs, sensor factory, controller, web server, log store
  wiring_presets.go  dirPresetStore (list, apply = merge by pwm, save, delete, detail, rename)
  wiring_alerts.go   alertManager (transport swap, ring, template probe, test)
  wiring_account.go  accountStore, editConfig helper, state dir paths
  wiring_dashboard.go dashboardStore, hookedService (reload re-applies [alert] and the schedules)
  wiring_events.go   event log glue: alert marker hook, stale spans ended at start, stop failsafe marker, CLI log
  wiring_panic.go    full cooling: read-only driver refusal, health line, `panic [stop|status]` CLI (socket only)
  wiring_tls.go      TLS deps, serveTLS adapter
  wiring_sysinfo.go  system collector
  about.go           aboutInfo (GET /api/about: name, version, licence, credits)
  common.go, prompt.go   socket client, helpers, no-echo prompts
internal/config/     TOML config: Parse (defaults on error), Load, Save, SetKey (in-place edit), presets, built-in presets
internal/hwmon/      sysfs discovery + read/write helpers (root from N5FANGOV_SYSFS); block-device helpers
                     (BlockDevices, DiskHwmon, DiskTemp, VirtualBlock) shared by sensor and sysinfo; hwmontest fixtures
internal/profile/    Profile/Device interfaces; n5pro, nct67xx, it87xx, monitor; Detect()
internal/sensor/     sensor sources: k10temp, coretemp, nvme:max, drivetemp:max, disk:<dev>, ec:*,
                     hwmon:<name>:tempN, composite "a,b" (maximum)
internal/control/    controller loop: curve, curve post-processing (hysteresis, min_on), assist, slew, override,
                     critical, stall, plausibility, failsafe, watched sensors, snapshot, alert stamps;
                     cycle split into readSensors / computeTargets / checkStall / writeAndFinish
internal/history/    tiered history store (raw 2 h, 1-min 24 h, 5-min 7 d), JSON persistence, CSV
internal/schedule/   [[schedule]] evaluation: active entry for a time, next switch
internal/alert/      alert sinks (PVE::Notify, mail, webhook, log, off), Swappable, Ring (history), PVE templates
internal/events/     event log behind the chart markers: Log (ring in events.json), Queue (non-blocking writer)
internal/ringfile/   the shared-file mechanism of alerts.json and events.json: flock, read, merge, write, refresh by file identity/mtime/size
internal/ipc/        unix socket listener/client for the CLI (same mux as web, no auth)
internal/logfile/    rotating log file (O_NOFOLLOW, size rotation, Lines/Export/Clear)
internal/tlscert/    certificates: EnsureAuto, Store (hot swap), ValidatePair, ServerConfig, Info
internal/web/        HTTP API, guard (Host → auth → CSRF → scope), sessions, API tokens, rate limiter,
                     TLS listener, OpenAPI from the route table; embeds static/
internal/web/static/ index.html, app.js, app.css, mock.js — no build step, vanilla JS, canvas charts;
                     the mock is loaded only with ?mock=1 and is not part of the production bundle
internal/sysinfo/    hardware inventory from /sys, /proc, SMBIOS table, lspci; live disk temperatures
internal/fsutil/     WriteAtomic(path, data, perm): temp file in the target dir, sync, chmod, rename, clean-up
internal/sdnotify/   READY=1, WATCHDOG=1
internal/version/    Version (the only version literal), Prerelease()
deploy/              systemd units, onfailure script, install/uninstall, apt hook, config example, emergency hook example, debian/, PVE templates
tools/remote-go.ps1  build/test in a Docker container on a Linux host over ssh (pwsh)
testdata/sysfs/n5pro fake /sys tree mirroring the reference host (generic names)
docs/                operator pages 01–11, AUDIT.md, DESIGN-AUDIT.md, RELEASE-GATE.md, REVIEW-TAGS.md,
                     openapi/ (HA recipe), screenshots/
```

Files are named by topic, never by version or review round (`wiring_v3.go`, `v4_test.go`,
`*_fix_test.go` are gone); a test file carries the name of the file it tests
(`session_test.go`, `token_test.go`) or of its topic (`api_bounds_test.go`).

Subcommands (25, `main.go` `order`): `setup serve status set auto panic assist curve preview log
check detect identify system test validate failsafe passwd cert alerts token events export
import version`; hidden: `help`, `alert
<kind> <msg>` (used by the onfailure unit). Exit codes: 0 ok, 1 failure, 2 usage.
`token create NAME [--scope read|control|admin] [--ttl DAYS]` prints the secret once
(stdout, nothing else on stdout so it can be captured), `token list` (table: id, name,
scope, created, expires, last used, last address) and `token revoke ID` talk to the
daemon over the socket (the daemon owns `tokens.json`; without a running daemon: exit 1
with the hint). `alerts status` shows `webhook_url` (redacted, section 7) and format.
Environment: `N5FANGOV_RUN_DIR` (default `/run/n5-fangov`), `N5FANGOV_STATE_DIR` (default
`$STATE_DIRECTORY`, else `/var/lib/n5-fangov`), `N5FANGOV_SYSFS` (default `/sys`);
`N5FANGOV_LOG_ROOT` moves the `[log].file` root for tests only.

## 3. Config (internal/config)

File: `/etc/n5-fangov/config.toml`. Presets: `/etc/n5-fangov/presets/<name>.toml` with
only `[[channel]]` tables. Built-in presets: `internal/config/presets/*.toml`, embedded.

`Parse(raw) (Config, []Warning, error)`: only a TOML syntax/structure error returns
`err` (with `Default()`); every invalid value is replaced by its default and reported as
`Warning{Field, Msg}`; unknown sections and keys are warnings. `Load(path)`: missing file →
defaults + warning + `err == nil`; unreadable → defaults + warning + `err` wrapping
`ErrUnreadable`. `SetKey(raw, section, key, value)` edits one key in place (comments kept;
`[web]` header and dotted `web.key = …` layouts handled; an inline table `web = {…}` is
refused). `Default()` has **no channels**; `N5ProChannels()` is the built-in preset `n5pro-balanced`
(the recommended set, parsed from the embedded TOML — one source), written by `setup` and
added by `control.SanitizeChannels` on the N5 Pro when the file lacks them (until 0.3.1
a separate literal set that matched no preset; release-gate finding 5b).

**Setup over an existing file** (0.4.2, `renderConfigKeep`): the file is backed up
(`config.toml.bak-<timestamp>`); when it parses, setup owns only `[daemon] profile`, the
profile's channel set (name, pwm, sensor, curve, critical, stop) and `[web]` listen /
auth / user / password_hash / tls. Everything else is carried over from the parsed old
file: the other `[daemon]` keys, `[log]`, `[alert]`, `[dashboard]`, `[[schedule]]`,
`[web]` allowed_hosts / behind_tls_proxy / cert_file / key_file, `tls = "file"` on a
non-loopback listener; per channel with the same name and pwm `hysteresis` and
`min_on`, `ceiling` when the sensor is unchanged; channels on a pwm outside the new set
(and with a name not in it) when the profile is the same or was `auto`. Printed before
the confirmation: one `kept:` line per carried-over item that differs from `Default()`,
one `not carried over:` line per warning field of the old file (its default is what gets
written; field names only, never values). `--fresh` or a TOML syntax error in
the old file: nothing carried over (0.4.0 gate: setup dropped the HDD hysteresis). The
generated text must parse without warnings, else nothing is written.

| Key | Range / values | Default | Applies |
|---|---|---|---|
| `[daemon] interval` | `2s`..`30s`; below → default, above → clamped to 30 s (WatchdogSec=60 needs two cycles) | `10s` | reload |
| `step_up`, `step_down` | 1..255 duty per cycle | 40, 15 | reload |
| `stall_min_duty` | 1..255 | 60 | reload |
| `stall_cycles` | 1..20 | 2 | reload |
| `stale_cycles` | 6..600 (checked on `k10temp` only) | 18 | reload |
| `alert_cooldown` | `60s`..`24h` | `30m` | reload |
| `log_every` | 0..1000000 cycles (0 = never) | 30 | reload |
| `emergency` | `true`/`false`: run the emergency hook `/etc/n5-fangov/emergency.sh` when a channel stays at its ceiling (section 6 "Ceilings and emergency"); the path is fixed, no key names a command | `false` | reload |
| `emergency_cycles` | 1..60 consecutive cycles at the ceiling before the emergency action | 6 | reload |
| `profile` | `auto` \| `n5pro` \| `nct67xx` \| `it87xx` \| `monitor` | `auto` | restart |
| `[web] listen` | `host:port`; forced to `127.0.0.1:8010` when auth is misconfigured (`H2`) | `127.0.0.1:8010` | restart |
| `auth` | `none` \| `basic`; `basic` needs `user` + parsable `password_hash`, else `none` + loopback | `none` | restart |
| `user` | string (API rule for changes: `^[A-Za-z0-9_.-]{1,32}$`) | `""` | restart (live via account API) |
| `password_hash` | `pbkdf2$<iter>$<salt hex>$<key hex>` (iter 1000..10000000, salt ≥ 8 B, key 32 B) or legacy 64-hex sha256(`user:password`) | `""` | restart (live via account API) |
| `allowed_hosts` | array of Host values; `"*"` disables the check | `[]` | restart |
| `tls` | `auto` \| `off` \| `file`; default by listener; non-loopback + `off` → `auto`; `file` needs both paths | `off` loopback / `auto` else | restart (live via certificate API) |
| `cert_file`, `key_file` | PEM paths (tls = file) | `""` | restart (live via certificate API) |
| `behind_tls_proxy` | bool: set the cookie `Secure` flag although the listener is plain HTTP (TLS terminated by a reverse proxy) | `false` | restart |
| `[log] file` | absolute clean path under `/var/log/`, `""` = journal only; not a symlink/device/directory | `/var/log/n5-fangov/n5-fangov.log` | restart |
| `max_size_mb` | 1..100 | 5 | restart |
| `max_files` | 1..20 | 5 | restart |
| `[alert] transport` | `auto` \| `pve` \| `mail` \| `webhook` \| `log` \| `off` (lower-cased) | `auto` | reload |
| `mail_to` | `^[A-Za-z0-9_][A-Za-z0-9._%+-]*(@[A-Za-z0-9.-]+)?$`, ≤ 254 (never starts with `-`) | `root` | reload |
| `webhook_url` | absolute `http`/`https` URL with a host, no userinfo, ≤ 2048; required for `transport = "webhook"` (missing/invalid → transport `auto` + warning) | `""` | reload |
| `webhook_format` | `json` \| `text` (section 7) | `json` | reload |
| `[dashboard] sensors` | 0..8 distinct sensor ids (shape only; resolution is the controller's business) | `[]` | reload |
| `[[channel]] name` | `^[a-z0-9_]{1,32}$`, unique; else the channel is dropped | — | restart when the set changes |
| `pwm` | 1..8, unique | — | restart when the set changes |
| `sensor` | one sensor id (section 5) as a string, **or an array of 1..4 ids** (each non-empty, no `,`, distinct) — stored as the composite id `a,b` (comma-joined, no spaces); a string with commas is accepted in the same form | — | reload |
| `curve` | 2..8 points `[temp, duty]`, temp −20..120 strictly ascending, duty 0..255 non-decreasing; else `[[45,85],[80,255]]` | — | reload |
| `critical` | last curve temp + 1 .. 150; missing → last + 10 (≤ 150) | last + 10 | reload |
| `stop` | `"auto"` or fixed duty; below 60 raised to 60; invalid → `DefaultStop(sensor)` (`140` for `drivetemp:max` and for every composite that contains it, else `auto`) | by sensor | reload |
| `hysteresis` | 0..10 °C (integer); 0 = off (section 6 "Curve post-processing") | 0 | reload |
| `min_on` | `0s`..`1h` duration; `0s` = off | `0s` | reload |
| `ceiling` | 30 .. the built-in ceiling of the sensor (section 6 "Ceilings and emergency"); may only **lower** it — above the built-in value → warning + built-in value (strict: 400), like every other invalid channel key; missing / an explicit 0 = built-in, no warning. `disk:<dev>` ids validate against 100 (the parser has no sysfs; the daemon applies `min(configured, built-in)` anyway); for a composite the value lowers every part | 0 (built-in) | reload |
| `[[schedule]] preset` | preset name `^[a-z0-9_-]{1,64}$` (existence is checked when the switch happens, not at parse) | — | reload |
| `from`, `to` | `HH:MM` strings (24 h, local time of the host; a one-digit hour is accepted and stored as `HH:MM`), both or neither (empty strings count as absent; a value that is not a string — a bare TOML time literal `22:00:00`, an integer — drops the entry with a warning, it never reads as absent); `from == to` → entry dropped; `to < from` = the window crosses midnight | — | reload |
| `days` | subset of `mon tue wed thu fri sat sun` (lower-cased, distinct); the day of the window is the day `from` falls in; missing = every day; on the fallback the key is ignored with a warning (`days ignored on the fallback`) and cleared | all | reload |

`[[assist]]` (0.7.0, section 6 "Assist"): a top-level array of tables **beside**
`[[channel]]`, never inside it — presets, the curve editor's *Apply to daemon* and
`ReplaceChannels` rewrite the `[[channel]]` tables and leave `[[assist]]` byte-identical
(a `[[assist]]`/`[[assist.source]]` header closes a channel block). Keys: `channel` (an
existing `[[channel]]` name), `enabled` (bool, default `false`), `hysteresis` (0..10 °C,
default 2), `min_on` (`0s`..`30m`, default `2m`), and 1..4 `[[assist.source]]` tables of
`sensor` (one sensor id, `config.ValidSensorID`: no `,`, no `<…>`, no quotes, backslashes
or control characters; not the channel's own sensor nor a part of it; each once),
`start` < `full` (°C, −20..120) and `boost` (1..100). An identity problem (channel
missing or unknown, a second table for the same channel, sources missing, more than 4,
or any source rule broken) **drops the table** with a warning; `enabled`, `hysteresis`
and `min_on` fall back to their defaults with a warning (rule 8). The parser cannot see
sysfs: whether a source resolves is the controller's and `check`'s business.
`config.SetAssistEnabled(raw, channel, on)` rewrites only the `enabled` line of that
table (indentation and trailing comment kept; inserted after the `channel` line when
absent); the table's own keys are the lines between its `[[assist]]` header and the next
header. `Marshal` writes the tables (setup keeps them); config JSON carries `assist[]`.

Schedule rules: at most 16 entries; an entry without `from`/`to` is the **fallback** that
applies whenever no window matches — at most one, a second one is dropped with a warning;
an invalid entry is dropped with a warning (rule 8), the others stay. An entry with an
unknown key is a warning. Config JSON (`GET /api/config`) carries `schedule[]` with
`{preset, from, to, days[]}` (`from`/`to` empty for the fallback).

"reload" = applied by `PUT /api/config`, preset apply and import without a restart;
"restart" = read once at start (the account and certificate APIs edit the file and apply
their keys live). A changed channel set or profile makes `Service.Reload` return
`ErrRestartRequired` (HTTP 202); the controller then applies nothing, but `[alert]` and
`[[schedule]]` are still taken from the written file (the reload hook in cmd hands them to
the alert manager and the scheduler on success and on 202 alike — the file is the truth
for the two sections that need no restart). `[[schedule]]` tables are read by the
scheduler (cmd) from every reload. Ordering (0.7.0): the reload hook takes `configFileMu`
and reloads the file **as it is now**, not the text the writer wrote before releasing
the lock (preset apply — also from the scheduler —, `PUT /api/config`, import); the
single-key stores (assist switch, dashboard sensors, alert transport) hand their value
to the daemon inside the same critical section as their write (`editConfigThen`). Every
reload and every store apply is thus ordered by its file write, and the daemon ends on
the file's state (a stale reload can no longer switch assist back).

Presets: name `^[a-z0-9_-]{1,64}$`. A preset file holds `[[channel]]` tables with every
channel key; `hysteresis` and `min_on` are written only when set (`Marshal` omits them at
their defaults, like the dashboard does), so a preset written before 0.3.1 simply reads as
the defaults. A user preset is written either from the running tables (`PUT /api/presets/{name}`
with an empty body, `config.SavePreset` of the file's channels) or from a composed channel list
(the same call with a JSON body — the dashboard's preset editor; `dirPresetStore.SaveChannels`
after the web layer validated the list with the config rules, see section 9). User preset
files carry no description. The parser flags a channel table that carries either key
(`Channel.PostSet`, `toml:"-"`; `Clone` copies it, `Marshal` ignores it). **Apply merges
by pwm:** a channel of the preset replaces the config channel with the same `pwm` (the
config channel's `name` is kept when the preset uses another name for that pwm; its
`hysteresis`/`min_on` are kept when the preset table sets neither key; its `ceiling` is
kept when the preset table sets none — a preset never carries one unless it was saved
from running tables that had it, the preset editor has no field for it), config channels
the preset does not name are kept unchanged — so an optional `pwm4` channel survives a
built-in preset and the apply never needs a restart for it. A preset channel whose pwm the
config lacks is added (that is the case that still returns 202); when its name collides
with a kept config channel it is added as `pwm<N>`, `pwm<N>_2`, … (the first unused) so
the file stays valid. The apply (API and scheduler) splices the merged tables into the
config **text** in place (`config.ReplaceChannels`: every `[[channel]]` block from its
header to its last key line is removed, `MarshalChannels` goes where the first one was or
at the end; comments, `[[schedule]]`, `[alert]`, `password_hash` and every other byte
stay) and falls back to a full `Marshal` only when the spliced text does not parse (an
inline `channel = [{…}]`). `Marshal` and `MarshalChannels` write a fixed `stop` as a TOML
integer (`stop = 140`, `numericStop` — the form of the built-in presets, the example
config and the dashboard); only `"auto"` stays quoted; the parser accepts a quoted number
too (`TestMarshalStopNumeric`). Built-in N5 Pro sets (listed for the `n5pro` profile
only; `PUT` on a built-in name → 409, apply on another profile → 404; a user file with a
built-in name is shadowed and logged):

| Preset | cpu (`k10temp`, crit 88) | ssd (`nvme:max`, crit 72) | hdd (`drivetemp:max`, stop 140) |
|---|---|---|---|
| `n5pro-quiet` — lowest noise, HDDs around 45 °C | `[[30,25],[61,163],[85,255]]` | `[[35,55],[65,255]]` | `[[26,63],[55,92],[56,255]]`, crit 66 |
| `n5pro-balanced` — **recommended**: HDDs near 40 °C | `[[35,60],[60,150],[80,255]]` | `[[35,74],[55,160],[68,255]]` | `[[30,87],[42,140],[50,200],[55,255]]`, crit 60 |
| `n5pro-cool` — drives first | `[[30,85],[55,170],[75,255]]` | `[[30,90],[50,180],[65,255]]` | `[[28,105],[38,150],[45,210],[50,255]]`, crit 58 |

## 4. Profiles (internal/profile)

```go
type Channel struct { Index int; Label string; HasTach bool }
type Profile interface {
    Name() string                      // "n5pro"
    Title() string                     // "Minisforum N5 Pro (IT5571 EC)"
    Notes() string
    Detect(fs *hwmon.FS) (Device, error)
}
type Device interface {
    Profile() Profile
    HwmonPath() string
    Channels() []Channel
    ReadRPM(ch int) (int, error)
    ReadDuty(ch int) (int, error)
    EnterManual(ch int) error           // pwmN_enable=1 (n5pro: the driver sets 255 internally)
    WriteDuty(ch int, duty int) error   // write + read back
    SafeStop(ch int, stop string) error // "auto" → profile default (n5pro: enable=2), else fixed duty
    ExtraTemps() map[string]string      // ec:<label> → path (n5pro exposes temp1..4)
}
```

Detection: `n5pro` = hwmon name `minisforum_n5_it5571` (DMI check log only); `nct67xx` =
`^nct67\d\d$`, auto mode value 5 (SmartFan IV), the original `pwmN_enable` captured at
start is restored; `it87xx` = `^it8[67]\d\d$`, restore original; `monitor` = no pwm.
`hwmon.FS.FindByName` returns `[]Device` (may be empty). On the N5 Pro pwm3 is never
`auto` (after the hand-back the EC regulates it to a target speed from an EC table keyed on EC 0x06,
derived from firmware; whether that follows
the disk temperature is open) — enforced in `control.SanitizeChannels`.

## 5. Sensors (internal/sensor)

Ids: `k10temp` (Tctl = temp1), `coretemp` (max of tempN), `nvme:max`, `drivetemp:max`,
`disk:<dev>` (one block device, see below), `hwmon:<name>:tempN` (first device of that
name), `ec:<label>` (profile `ExtraTemps`), and the **composite** `id1,id2[,…]` (2..4
parts, each one of the above, no nesting) = maximum of its parts.
Values in millidegrees; plausible range −20000..120000. `max` sources ignore devices that
vanished as long as one remains; zero devices → error. `Known()` returns
`[]Info{ID, Description}` with the live reading in the description, ending with the two
generic patterns that do not parse as ids. `Parse(id)` yields a `Source`; the controller's
`SensorReader` is satisfied by it (wiring adapts the func types).

- `disk:<dev>`: `<dev>` is `^[a-z0-9]{1,32}$` and a directory under `<root>/block/`;
  the temperature is `temp1_input` of the device's hwmon: `block/<dev>/device/hwmon/hwmon*/`
  (SATA/SAS, drivetemp) or `block/<dev>/device/hwmon*/` (NVMe controller). No hwmon →
  `ErrNoDevice`. `Known()` lists one `disk:<dev>` per block device that has one (sorted by
  name, virtual devices `dm-*`, `loop*`, `zd*`, `md*`, `sr*`, `ram*`, `zram*`, `nbd*`,
  `drbd*`, `rbd*`, `fd*` skipped — `hwmon.VirtualBlock`, the same rule sysinfo uses), description
  `"<model> (<dev>, <hwmon name>)"` with `model` from `block/<dev>/device/model`
  (trimmed; NVMe: same path) or `"disk"`, plus the live reading. `SensorInfo` gains
  `Kind` = `"ssd"` for NVMe / non-rotational, `"hdd"` for rotational (`queue/rotational`),
  `""` otherwise, so the dashboard groups without guessing from the id.
- Composite: `Parse` splits on `,`, trims, parses every part; a part that does not resolve
  now is skipped, at least one must resolve (else the error of the first part); `Read` is the
  maximum of the readable parts (`maximum` semantics). Because the controller re-resolves
  every channel sensor every 60 cycles, a part whose device appears later is picked up then.
  `ID()` is the canonical form (parts in the configured order, joined by `,`). The
  composite also implements `PartsReader` — `Parts() []Part{ID, Value}`, the readable
  parts of the last `Read` in configured order — so the controller can judge every part
  against its own ceiling (section 6); `PartCeilings(id, configured, diskKind)` is the
  matching per-part ceiling list (a single id is one part).

## 6. Controller (internal/control)

Per cycle: `sd_notify WATCHDOG=1` → read channel sensors (unresolved / unreadable /
implausible / frozen → **that channel** at its safe duty, mode `sensor-error`, alert
`sensor` on the transition only) → read assist sources (errors → that source adds 0) →
read watched sensors (errors → value absent) → targets from curve (linear interpolation)
→ **curve post-processing** (hysteresis, `min_on`) → **assist** (below) → overrides →
critical → **ceiling** (below) → **full cooling** (below) → stall check → slew (first
cycle, manual and panic direct) → write (unchanged duties rewritten every 6th cycle to undo external writes) →
verify → snapshot → history store (section 6a) → periodic log line (`log_every`). Sensors
are re-resolved every 60 cycles. In code the cycle is four steps — `readSensors`,
`computeTargets`, `checkStall`, `writeAndFinish` — called in that order by `cycle`; the
safety rules 4–6 live in `computeTargets`/`checkStall`/`writePhase` unchanged; the ceiling
rule and the emergency counter are the tail of `computeTargets` (`applyCeiling`).

**Full cooling** (0.7.0, `panic.go`; "panic button"). `Panic(by)` sets every channel to
255 for `PanicDuration` (10 min, fixed); a start during one sets the end to 10 min from
then (no adding up); starts within 5 s of the last counted one are one (one log line, one
event, the end still moves). `PanicStop(by)` ends it early; `PanicState()` reads it. By
hand only, never automatic. Refused (`ErrPanicRefused` + reason → 409) under profile
`monitor`, without channels, or when `Options.PanicRefusal` (serve: N5 Pro driver not
`write-enabled`) names a reason; the snapshot carries that as `panic_refused`.
- **Overlay**: `applyPanic` runs at the end of `computeTargets`, after critical and the
  ceiling: target 255; mode `panic` where it was `auto` or `manual` (critical, stall and
  sensor-error keep their mode; a sensor error's safe duty becomes 255). **No loop state
  is frozen or dropped**: `regulate` keeps running underneath, so the hysteresis-held
  reading, the `min_on` hold, assist with its hold, the override map, critical and the
  ceiling state follow the readings as without it. When it ends, each channel has the
  target it would have now, including an override, preset, schedule or assist change
  accepted meanwhile. Mode panic is not slewed (255 at once, no `step_up`); the way down
  is the normal one (`step_down` in auto, an override at once). The write-error failsafe
  (`writeAndFinish`) and the stall check come after it unchanged.
- **Immediate cycle**: a real start (not a repeat within 5 s, not an extension, not a
  stop) wakes the loop (`kick`, buffered 1), at most once per interval (`lastKick`); `Run`
  waits through `wait`, which cancels `Options.Wait` on a kick. A cycle that starts less
  than 0.9 interval after the previous one (`cycleState.early`) regulates and writes, but
  does not advance the counters that count cycles of one interval — stall (`stallCnt`,
  `recov`), stale (`sameRaw`), emergency (`ceilCycles`) — so repeated starts can neither
  raise a false stall alert on a fan spinning up nor hurry the emergency hook.
- **End**: `panicCycle` at the start of a cycle ends an expired one (log, event
  `panic-end` by `daemon`, run file removed). Snapshot: `panic {until, by}` (live in
  `Snapshot()`), channels in mode `panic`; status line `pwm1=255(panic)`.
- **Persistence**: `<run dir>/panic.until` (`<unix>\n<by>\n`, 0644) at every start; a
  restart continues it (`loadPanic`: the rest is measured from now on the loop clock and
  capped at 10 min, so a clock step after the restart cannot lengthen it); expired,
  unparsable or more than 11 min ahead → removed with a log line, no full cooling; a
  reboot clears /run. The file is written and removed under `c.mu` together with the
  state change: a start racing a stop or an expiry cannot leave a stale file nor remove a
  running one's. A dry run computes it and writes no file; after `Stop` a start is
  refused and nothing is written. `panicRefusal` (may read sysfs) runs once per cycle
  outside the lock (`panicRef`).
- **Snapshot**: every channel carries `override` (the set duty, or null), also under
  critical, stall and full cooling; the dashboard switch follows it, not the mode.
- **No alert** (operator action); log lines at start, extension and end; events
  `panic` / `panic-end` (span) and `panic-extend` (point), `by` the caller; serve's start
  cleanup keeps a continued span open. `/healthz` stays `ok`; `GET /api/health` carries
  `panic: "full cooling until 14:32 (admin)"` (live, outside the 15 s cache).

**Ceilings and emergency** (0.4.1). Every channel has a **ceiling** temperature that no
configuration can raise — the floor of the guard chain below `critical`:

- The built-in ceiling follows the sensor id (`sensor.BuiltinCeiling(id, diskKind)`):
  `cpu` 100 °C (`k10temp`, `coretemp`, `ec:cpu`, `hwmon:<name>:tempN` with `cpu` in the
  name), `ssd` 85 °C (`nvme:max`, `disk:<dev>` of kind `ssd`), `hdd` 65 °C
  (`drivetemp:max`, `disk:<dev>` of kind `hdd`), everything else 100 °C. `diskKind` is the
  resolver for `disk:<dev>` (`sensor.DiskKind` in cmd, `Options.DiskKind` in the
  controller; nil or `""` → 100). `[[channel]] ceiling = N` may only lower it: the
  effective ceiling is `min(built-in, N)` for `N > 0` (section 3 for the validation).
- **Composite sensors are judged per part.** `sensor.PartCeilings(id, N, diskKind)` yields
  one effective ceiling per part (a single id is one part); the composite source exposes
  the readings of its last `Read` as `sensor.PartsReader` (`Parts() []Part{ID, Value}`,
  readable parts only, configured order), and the controller checks **every part against
  its own kind's ceiling** — an NVMe part at 70 °C next to an HDD part is not an
  episode, the HDD part at 65 is. `ChannelState.Ceiling` reports the **lowest** part
  ceiling (informational: the value the curve editor draws and the tile colours by; for a
  single sensor it is the sensor's ceiling). A part that does not read this cycle is
  absent from the judgement.
- The effective values (`channel.ceiling`, `channel.partCeil`) are computed when the
  channel is built, on every config swap (outside the hardware lock — `DiskKind` reads
  sysfs) and **whenever the sensor is resolved again**: the per-cycle retry of an
  unresolved sensor and the 60-cycle re-resolve, so a `disk:<dev>` whose device was
  absent at start gets its kind (and its 65/85) as soon as the device is there, without
  a reload.
- Rule, in `computeTargets` after critical and before the stall check: any part at or
  above its ceiling → target 255 immediately, mode `critical`, whatever curve, override,
  hysteresis, `min_on` or `critical` say (no slew: mode `critical` is written directly).
  The channel is then **in the ceiling state** (`ChannelState.CeilingHit`, `ceiling_hit`)
  until **every part** is below **its ceiling − 3 °C** (hysteresis, so the fan does not
  flap at the line); while in the state the channel stays at 255 / `critical`. An unknown
  temperature (`sensor-error`) leaves the state as it is, does not count towards the
  emergency counter — and keeps **255** (mode `sensor-error`): the last reading was at
  the ceiling, the safe duty would give the drive less air than it had; the ordinary
  safe duty applies again only after a reading has ended the episode. Alert kind
  **`ceiling`** on the transition into the state, cooldown as every controller kind;
  message `<name>: <part> at <reading> reached the ceiling <ceiling>C (critical
  <critical>C) -> 255` (ASCII) where `<part>` is the sensor id for a single sensor and
  `<part id> of <composite id>` for a composite, `<reading>` and `<ceiling>` that part's.
  Leaving the state is one log line (`… below the ceiling again, regulation resumed`).
  A `critical` above the ceiling is accepted by the parser (it is meaningless): `check`
  prints the advisory line `channel hdd: critical 70 above the built-in ceiling 65 — the
  ceiling acts first` (`configured ceiling 50` when a `[[channel]] ceiling` is the one
  below critical) and still passes; the dashboard repeats it (section 11).
- **Emergency action** (`[daemon] emergency = true`, `emergency_cycles = N`, section 3):
  per channel the controller counts the consecutive cycles spent in the ceiling state
  (`ceilCycles`, reset when the state ends). When `ceilCycles ≥ N` **and** the channel's
  fan is **stalled** by the stall detection (`channel.stalled`: `stall_cycles` zero
  readings at a duty ≥ `stall_min_duty` after the daemon's own write — never a single
  0 RPM sample, so a fan that legally stood still when the episode began does not
  count), **or** when `ceilCycles ≥ 3 × N` regardless of RPM (cooling is ineffective),
  the daemon runs the **emergency hook once** per ceiling episode (`emergencyFired`,
  re-armed only when the channel leaves the ceiling state). The hook is the file at the
  **fixed path** `control.DefaultEmergencyHook` = `/etc/n5-fangov/emergency.sh`
  (`Options.EmergencyHook`, tests only): no config key and no API field names a command
  or a path. Before every run `control.HookStatus(path)` decides: the path must exist
  (else `absent`), be a regular file and not a symbolic link (`os.Lstat`), be owned by
  root, be neither group- nor world-writable and be executable by its owner (`0700`,
  `0750`, `0755`); anything else is `refused: <why>` (`world-writable (mode 0777)`,
  `group-writable (mode 0775)`, `not executable (mode 0640)`, `not owned by root (uid
  N)`, `symbolic link`, `not a regular file`). A refused or absent hook is **one log line
  per episode** (`… hook /etc/n5-fangov/emergency.sh refused: …, nothing runs`), no run,
  no `emergency` alert — the `ceiling` alert already covers the episode. `check` prints
  the state as `emergency hook   /etc/n5-fangov/emergency.sh (ok|absent|refused: …)`, a
  `[warn]` only when `emergency = true` and the state is not `ok`. An accepted hook is
  executed directly (`exec.Command(path)`, no shell) with the daemon's environment plus
  `N5_CHANNEL`, `N5_SENSOR` (the channel's id), `N5_PART` (the part at its ceiling; equal
  to `N5_SENSOR` for a single sensor), `N5_TEMP` (that part's reading, °C, one decimal),
  `N5_CEILING` (that part's ceiling, °C), `N5_RPM` (`-1` without tach), `N5_CYCLES`;
  timeout `Options.EmergencyTimeout` (60 s in production) — the hook runs in its **own
  process group** (`Setpgid`) and the timeout kills the group (`kill(-pid, SIGKILL)`), so
  a child the script left behind dies with it; pipes are given 2 s more (`WaitDelay`).
  Combined output is **capped at 4 KiB** (`HookOutputMax`; the rest is discarded, the log
  gets `… output truncated at 4 KiB`) and goes to the log one line per output line, prefix
  `emergency[<name>]:`. The hook runs on its own goroutine (a hung script must not starve
  the watchdog; `SyncAlerts` runs it inline for tests); `Options.Exec` is the injection
  point (`func(ctx, path string, env []string) (output []byte, err error)`, nil = the real
  exec), `Options.HookCheck` the verdict's (nil = `HookStatus`). When the hook has
  finished the alert kind **`emergency`** is raised (cooldown as every kind):
  `<name>: emergency action after <n> cycles at the ceiling (<reason>): hook exited <status>`
  with `reason` = `fan reports 0 RPM` or `cooling ineffective`, `status` = `0`, the exit
  code, `timeout after 1m0s` (`time.Duration.String()`) or the exec error. A hook that
  powers the box off ends the daemon (SIGTERM) before that alert can leave — the log
  line `… running /etc/n5-fangov/emergency.sh` and whatever the hook wrote to the journal
  are the lasting evidence. With `emergency = false` nothing runs and no `emergency` alert
  is raised. The hook runs inside the unit's sandbox (section 12: what is known about
  `systemctl poweroff` and `logger` there, and why no API can create the file).

**Curve post-processing** (0.3.1; only the curve output is touched — override, critical,
stall, failsafe, slew and the safe duty are exactly as before):

- *Hysteresis* (`hysteresis = N`, °C): the curve is evaluated at a **held temperature**
  per channel, not at the raw reading. The held value follows the reading only when the
  reading differs from it by ≥ N °C (`|raw − held| ≥ N·1000` m°C); N = 0 → held = raw
  every cycle. The held value is initialised with the first good reading, reset on a
  sensor error (`tempOK` false → next good reading is taken as is) and on a sensor id
  change. Critical is judged on the **raw** reading. The snapshot's `temp` is the raw
  reading; `ChannelState.HeldTemp` (`held_temp`, omitted when equal to `temp` or when
  hysteresis is 0) shows the held one.
- *Minimum on-time* (`min_on = D`): when the curve target (after hysteresis) rises above
  the previous cycle's curve target, that higher value is **held** for D: until
  `now < holdUntil` the curve target is `max(curve target, held target)`; a further rise
  **above the held value** replaces it and restarts the timer (a rise that stays below a
  running hold changes nothing — the fan already runs faster). The first curve value after
  start, a sensor error or a sensor change is never a rise. `Options.Now` is the clock
  (monotonic in production). The hold is cleared by a sensor error, a manual override (an
  override replaces the target anyway) and by `min_on = 0s`; `hold_until` is reported while
  the channel is in mode `auto`.
- Order: raw → held temperature → `Interpolate` → min_on → override → critical → stall.
  Both mechanisms are per channel and reload-safe: `Apply` swaps the values with the rest
  of the channel config; a reduced `hysteresis` takes effect on the next reading, a
  reduced `min_on` shortens a running hold (`holdUntil = max(holdStart + newD, now)`).

**Assist** (0.7.0, `internal/control/assist.go`; config section 3). A channel's target is
raised by the heat of other sources; no second regulator — the curve after hysteresis
and `min_on` stays the base:

- Per source a boost `0 → boost`, linear (rounded) between `start` and `full`
  (`sourceBoost`), at a **hysteresis-held reading of that source** (the channel rule,
  per source, with the table's `hysteresis`). The channel's raw boost is the **maximum**
  over its sources (not the sum); a rise of it is held for the table's `min_on` like
  `minOnHold` (a further rise restarts the timer; after an idle cycle, at start and after
  a switch-on the previous value counts as 0, so the first boost starts a hold).
- Target = `min(255, curve target + boost)` in mode `auto` only; assist never lowers.
  An override replaces the target and idles assist (hold dropped); critical, the
  ceiling, stall and failsafe set the target themselves; a sensor error of the
  channel's own sensor puts it at the safe duty without assist. The reported boost
  (`ChannelState.Assist.Boost`, the status line, the history) is 0 outside mode `auto`.
- Sources are read every cycle after the channel sensors, also while the table is off
  (the snapshot shows what each source would give). A source that is unresolved,
  unreadable or implausible adds 0: one log line when the episode starts and one when it
  ends, **no alert**; an unresolved one is retried every cycle, a read error re-resolves.
- `bindAssists` attaches the tables to the managed channels at `New` and in
  `applyPendingLocked` (reload, `ApplyAssists`): a source with an unchanged id keeps
  its reader and held reading; switching off idles at once (the slew takes the duty down
  by `step_down`); a changed `min_on` re-times a running hold like `retimeHolds`; a hold
  whose source was removed or whose source's `boost` is now below the held value is
  **dropped** (not clamped) — the next cycle starts from the live readings. Sources are
  re-resolved with the channel sensors every 60 cycles (`reresolve`), also while they
  read fine (a composite resolved before all its devices appeared). A table
  for a channel the device does not manage is logged once and ignored.
  `ApplyAssists(tables, want)` (the assist switch; 0.7.0-rc2, BACKLOG #63 — rc1's
  `SetAssistEnabled` flipped the running flag only and failed for a table added by hand)
  replaces only the `[[assist]]` tables of the running (or pending) config with the
  file's: a table added, changed or removed by hand takes effect with the switch, no
  restart (the daemon has no file watcher). The tables pass a `Marshal`/`Parse` round
  trip against the running channel set; another channel's table that does not fit is left
  out with a log line; when the switched channel's does not fit, nothing is applied
  (`ErrNoAssist`, the running tables and holds stay). The snapshot carries each source's
  `start`/`full` (config, read-only) beside `temp` and `boost`.
- Status line: `hdd=40.0C->pwm3=150(auto +45 amdgpu)` while a boost is added (the
  source's short label: the chip name of `hwmon:<name>:tempN`, else the id).
  `ChannelState.Assist` = `{enabled, boost, source, sources[{sensor, temp, boost}]}`
  (`temp` −999 when unreadable; absent for a channel without a table). History: per point
  `assist{channel: boost}` (absent at 0); the readings of the sources go into `extra`
  like watched sensors unless the id is already there or is a channel's sensor.

**Preview** (0.7.0, `internal/control/preview.go`). The target duty a draft config
would have set over the recorded history, computed by the loop's **own** functions —
no second copy of the rules:

- `regulate(ch, now, ovr, hasOvr)` is the pure target rule (curve at `heldTemp`,
  `minOnHold`, `applyAssist`, override, critical); `computeTargets` calls it per channel
  and adds the alert. `(*channel).ceilingStep()` is the pure ceiling state change (enter
  at the ceiling, leave 3 °C below, 255 / `critical`, hold dropped); `applyCeiling` adds
  the alert, the log line, the cycle counter and the emergency hook.
  `(*channel).forget()` is the unknown-temperature reset. For assist,
  `(*assistSrc).observe(milli, ok, hyst)` and `(*assistRT).maxOfSources()` are shared
  by `readAssist` and the preview; `newAssistRT` builds a table without readers.
- `ComputePreview(PreviewInput)` (pure) runs a fresh `channel` per draft channel over
  the history tier: per point the assist sources are observed, then `regulate` and
  `ceilingStep`. A running channel's sensor is read from `temp[<channel>]` (also when an
  assist source or another channel names it), any other id from `extra[<id>]`; a draft
  sensor in neither → `error: "sensor not in history"`. A point without a reading is
  `forget()` (like a sensor error), a gap of more than 1.5 steps starts a fresh channel
  (like a restart). The very first point starts at the hysteresis-held temperature the
  loop had there: `seedHeld` reads it back from the recorded duty through the **running**
  curve (whole degrees first, less than the hysteresis from the reading) and falls back to
  the reading when the duty does not say it — another sensor in the draft, a duty that
  does not stay the same for `min_on` and one step (a ramp, a hold that may be running), an
  assist boost, no match. Without it a channel that sits
  one degree above its held value for days is off by that step all the way (BACKLOG #65).
  The ceiling is judged on the recorded value against the lowest part
  ceiling (the history keeps no parts; no exact alternative without per-part history),
  so a mixed composite can show 255 where the loop would not — that channel gets a
  `notes[]` line, as does an enabled assist source missing from the history (adds 0;
  never recorded, or missing at N points with its first recorded time). Overrides,
  failsafe and the slew are not part of it; the recorded line carries them. The input
  is the tier, not the cycles: in production a 1-min point is the mean of six 10-s
  cycles, so hysteresis and `min_on` act on means and a short assist boost can be missing
  (the reference host, 24 h: 6 recorded assist minutes, 0 in the preview); the equality tests
  (`TestPreviewMatchesLoop`, `…ErrorsAndGap` with sensor errors and a restart,
  `TestPreviewDraftMatchesLoop` with a draft and a preset) run the loop at 60 s so a
  cycle is a point.
- `Controller.Preview(draft, span)` reads the running config and `hist.Range(span)` under
  their own locks and touches no loop state; `span` 24 h = 1-min tier, 7 d = 5-min tier.
  One at a time (`previewing`, `ErrPreviewBusy` → 429).
- Result per channel: `series[{ts, actual, preview, boost}]`, `summary{actual, preview}`
  of `mean`, `p95` (nearest rank), `max`, `min_ge_200`, `assist_min` (minutes; actual =
  the recorded boost), `error`, and `measured` (`PreviewMeasured`, the 16.11.2026
  measurement, labelled as measured) for a channel whose built-in ceiling is the HDD one
  with assist on. `TestPreviewMatchesLoop` pins preview = loop targets on the same
  per-minute data.
- cmd `previewer` builds the draft: a preset merged by pwm (`mergeChannelsByPWM`, only
  running channels), draft channels by name (running ceiling kept), assist switches
  (no table → 400).

`pwm4` on the N5 Pro (PCIe header, no tachometer) is an **optional** channel: the config
may carry `[[channel]] pwm = 4` (any name, any sensor; `stop = "auto"` writes
`pwm4_enable = 2` like pwm1/2 — observed idle state on the reference host 16.09.2026:
enable 2, duty 255, fan4 0 RPM. **Measured 17.09.2026:** the driver refuses a `pwm4`
write while `pwm4_enable = 2` (EBUSY, so the regulator's enable-first order is required);
after `enable = 1`, duty 100 and `enable = 2` again the EC left duty 100 in place for
90 s (unlike pwm3, which leaves the written value after the hand-back). `stop = "auto"` on
pwm4 therefore means "the last written duty stays"; an operator who wants a defined state
sets a fixed `stop`);
`SanitizeChannels` neither adds nor corrects it; a channel without tach has `rpm = -1`
and never enters the stall check. The built-in presets do not name pwm4; the merge rule
above keeps it across an apply.

### 6a. History (internal/history)

```go
type Point struct{…}                         // {ts, temp{}, duty{}, rpm{}, extra{}, assist{}}; control.HistoryPoint is an alias of it
                                             // (history must not import control: control holds the store)
type Store struct{…}
func New(path string, interval time.Duration, now func() time.Time, logf func(string, ...any)) *Store
func (s *Store) Push(p Point)                // called by the controller once per cycle (under its lock is fine: O(1))
func (s *Store) Range(span time.Duration, since int64) []Point   // tier by span: ≤ 2 h raw, ≤ 24 h 1-min, else 5-min; ts ≥ now−span and ts > since
func (s *Store) Save() error                 // atomic JSON, 0600; every 10 min on a goroutine beside the loop, from Stop bounded to 5 s; saves are ordered
func (s *Store) Load()                       // at New: file missing/corrupt → empty + one log line; points older than their tier are dropped
func (s *Store) SetInterval(d time.Duration) // reload changed [daemon].interval: raw capacity recomputed, tier trimmed
func RawCapacity(interval time.Duration) int // 2h / interval, at least 1
func CSV(w io.Writer, pts []Point, channels []string, extras []string) error
```

Tiers: **raw** = one point per cycle, 2 h (`historySpan`, capacity `2h / interval` as
before); **1-min** = 1440 buckets of 60 s, 24 h; **5-min** = 2016 buckets of 300 s, 7 d.
A bucket is the arithmetic mean of the raw points that fall into it (temp per channel and
extra id, duty and rpm rounded to int; a value absent in every raw point stays absent; a
negative duty — the controller's `-1` for "unknown after a failed write" — stays in the
raw point but is skipped by the means, so a channel unknown throughout a bucket has no
duty there); `ts` = bucket start; temperatures are rounded to three decimals. `assist`
(0.7.0: the boost per channel, absent at 0) is the mean over **all** raw points of the
bucket (a point without it counts 0), absent when that rounds to 0; the format number
stays 1 — a 0.6 file loads (no `assist` member) and 0.6 ignores the new member. Buckets
close when the
first point of the next bucket arrives; the open bucket is included in `Range` with its
running mean and is written to the file as a plain point — `Load` rebuilds it from the
raw points that fall into it, so a restart inside a bucket continues the mean.

Clock steps (#73): the tiers stay ordered by time. When a point arrives more than 300 s
before the newest one this process pushed, the clock was set back: the points this process
recorded later than that are dropped, their timestamps are wrong. A smaller step joins the
open bucket. Points loaded from the file are never judged — at a boot with a dead clock
battery the present is wrong and the file right — so `Range` hides points more than 300 s
ahead of the present and a full tier drops the points farthest from the present, not the
oldest. The dashboard reloads the whole span when a snapshot is more than 60 s older than
its newest point. `LastCycle()` (watchdog) keeps the monotonic reading.

File
`<state dir>/history.json` (`{format:1, interval, raw[], min1[], min5[]}`, `interval` as a
duration string), ~0.5 MB at 10 s; an unwritable state dir is logged once and the store
runs in memory. `Range` returns copies. The controller's `History(since)` stays (raw tier;
`since` capped at 2 h) and `HistoryRange(span, since)` is added to `Service`; the state
file `state.json` is unchanged.

- Safe duty of a channel = its fixed stop duty when configured (N5 Pro HDD: 140), else 255;
  overrides do not apply while the temperature is unknown. Status becomes `sensor-error`
  only when every channel is affected.
- Stall ends after 3 cycles with RPM > 0. Two consecutive cycles with a write error trigger
  the all-channel failsafe (255). Six consecutive cycles in which the failsafe could not
  write a single channel → `Run` returns `ErrDeviceLost` (`M2`), serve exits 1, systemd
  restarts with a fresh detection.
- `MinHDDOverride = 60`: a manual override below 60 is refused (400) on a channel with a
  fixed stop duty or pwm3 on the N5 Pro. A reload that gives a channel a fixed stop duty
  ends a lower override that is already set (`override-end`, journal line, run file
  removed; #74).
- `Run(ctx)` calls `Stop()` itself (also after a recovered panic, returned as an error);
  `Stop()` is idempotent, takes only the hardware mutex for the safe-state writes (never
  `c.mu`), makes a running cycle skip its writes and saves the history after the mutex is
  released. serve waits for `Run` (15 s cap). `Failsafe(cfg, dev)` = SafeStop of every
  channel without a controller (`n5-fangov failsafe`).
- `SanitizeChannels` (in `New`, `Apply`, `Failsafe`): drops channels whose pwm the device
  lacks, adds the missing N5 Pro channels, forces `stop = 140` on N5 Pro pwm3; notes go out
  as one `config-channels` alert (deliberately not `config`: serve stamps that kind for
  parse warnings a moment earlier).
- `Reload(rawTOML)` swaps curves, sensors, `[daemon]`, `[dashboard]` and `[[assist]]` values atomically;
  a changed channel set or profile returns `ErrRestartRequired` and applies nothing.
- Alert cooldown lives here: `raise(kind, msg)` checks the stamp `RunDir/alert.<kind>`
  (and its in-memory copy) against `alert_cooldown`; alerts are sent asynchronously. The stamp
  is written before the delivery; when the sink reports a failure (`AlertSender`) it is set back
  so that 2 min of the cooldown are left (`alertRetry`, `startAlertRetry` for start alerts).
  The initial snapshot has `status: "starting"`; READY=1 waits for a different status (or
  2 × interval + 5 s).

Snapshot (`GET /api/state`, `/run/n5-fangov/state.json`):

```json
{"ts":1789500000,"status":"ok","profile":"n5pro","verified":false,"hw_status":"experimental","hwmon_path":"/sys/class/hwmon/hwmon14",
 "dry_run":false,"uptime_s":435723,
 "channels":[{"name":"cpu","pwm":1,"sensor":"k10temp","temp":36.0,"duty":85,"target":85,"rpm":2000,"mode":"auto"}],
 "extra_temps":{"ec:system":32.0},"watched":{"hwmon:amdgpu:temp1":48.5},"alerts":{"stall":1789490000}}
```

`status`: `starting` | `ok` | `sensor-error` | `write-error` | `dry-run`. Channel `mode`
(`control.Mode`): `auto` | `manual` | `critical` | `stall` | `sensor-error` | `failsafe`.
`temp` is −999 when unknown, `duty` −1 while unknown (write failed), `rpm` −1 without tach;
`duty` is the hardware `pwmN` value, `target` the computed one before slew; `held_temp`
(optional) is the hysteresis-held temperature, `hold_until` (optional, unix ts) the end of
a running `min_on` hold; `ceiling` (°C, int, always present) is the channel's effective
ceiling — for a composite sensor the **lowest** part ceiling, informational: the rule
judges each part on its own — and `ceiling_hit` (bool, always present) whether the
channel is in the ceiling state (section 6 "Ceilings and emergency"; both signed-in
fields, the filtered anonymous view does not carry them). `assist` (optional, only for a
channel with an `[[assist]]` table) is `{enabled, boost, source, sources[{sensor, temp,
boost}]}`; the anonymous view carries `{enabled, boost}` only (the source ids name the
hardware like the extra sensors). History point: `{ts, temp{}, duty{}, rpm{}, extra{},
assist{}}` maps by channel name (`extra` by sensor id, omitted when empty; `assist` the
boost per channel, absent at 0, also for anonymous callers).

Alert kinds (one line each, listed by the Alerts page; cooldown = `alert_cooldown` unless
noted):

| Kind | Raised by | Trigger → reaction |
|---|---|---|
| `sensor` | controller | channel sensor unresolved/unreadable/implausible/frozen → channel at safe duty |
| `stall` | controller | 0 RPM at duty ≥ `stall_min_duty` for `stall_cycles` → channel 255 |
| `temp` | controller | critical temperature → 255 immediately |
| `ceiling` | controller | a part of the channel's sensor at/above its kind's ceiling (HDD 65 / SSD 85 / CPU 100 °C, or a lower configured one) → 255, mode `critical`, until every part is 3 °C below its ceiling; raised on the transition, names the part |
| `emergency` | controller | a channel stayed at its ceiling for `emergency_cycles` cycles with a stalled fan, or 3 × as long regardless → the emergency hook ran once; the message carries the reason and the exit status; never raised with `emergency = false` or a refused/absent hook |
| `write` | controller | repeated write/read-back errors → every channel 255 (failsafe) |
| `config` | serve (start) | parse warnings → built-in defaults in effect |
| `config-channels` | controller | channel set corrected (N5 Pro channel added, forced stop, pwm the device lacks) |
| `device` | controller | fan controller unreachable for 6 cycles → daemon exits, systemd restarts |
| `profile` | serve (start) | no fan controller detected → no regulation, fans stay with EC/BIOS |
| `start` | serve (start) | controller could not start |
| `web` | serve | TLS set-up failed → dashboard disabled; listener missing for 2 min → retried in the background (1 s doubling to 15 s, `retryListen`); regulation continues either way |
| `tls` | serve (start) | `tls = "file"` pair unreadable → automatic certificate served |
| `kernel` | `check --after-update` | DKMS module missing for a bootable kernel (own 30-min stamp) |
| `restart`, `failed` | onfailure unit | unit failed and came back / stayed down (own 30-min stamps) |
| `schedule` | scheduler (cmd) | a scheduled preset switch failed (preset missing, invalid, write or reload error); the previous curves stay (own 30-min stamp) |
| `test` | Alerts page / Settings → Alert transport, `alerts test` | no cooldown, single-flight, 20 s bound |

serve routes its start-up alerts through `sendAlertCooled` (same stamp files, 30 min), so
a restart loop cannot spam PVE.

### 6b. Schedules (internal/schedule, cmd scheduler.go)

```go
type Entry struct { Preset string; From, To string; Days []time.Weekday; Fallback bool }
func FromConfig(in []config.Schedule) []Entry                    // parsed [[schedule]] tables → entries
func Equal(a, b Entry) bool                                      // same preset, window and days (Days as a set: order and repeats do not count)
func Active(entries []Entry, now time.Time) (idx int, ok bool)   // first windowed entry that contains now, else the fallback, else ok=false
func Next(entries []Entry, now time.Time) (at time.Time, idx int, ok bool)   // next moment the active entry changes (≤ 8 days ahead);
                                                                              // idx = entry active from then (−1 none); ok=false when nothing changes
```

A window contains `now` when the wall clock of `now`'s location (the daemon passes
`time.Local`) is in `[from, to)` at minute granularity on a listed day; a window crossing
midnight (`to < from`) belongs to the day `from` falls in and also matches the early hours
of the following day. `Next` evaluates `Active` at every window boundary and every full
hour of the coming 8 days, so a boundary inside a DST gap or repeated hour is resolved at
the hour mark. The scheduler in cmd ticks every 30 s and evaluates once at start (after
READY): the first evaluation applies the active entry when there is one (a daemon start
inside a window is a transition — after a reboot the window's preset is in effect; a start
with no entries or outside every window is not, nothing is applied or logged); afterwards
it applies a preset only when the active entry (compared by value, `Equal`, or `ok`)
differs from the previous evaluation, through the same `dirPresetStore.Apply` the API uses
(merge by pwm, config text spliced, reload); a switch that leaves every window without a
fallback applies nothing and only logs. A scheduler wired without an apply function logs
the wiring error and applies nothing. Success: one log line `schedule: preset "night"
applied (22:00–07:00)` (`(fallback)` for the fallback). Failure (including
`ErrRestartRequired`): log with the full error + `schedule` alert (cooled 30 min,
`sendAlertCooled`), the previous curves stay, the scheduler retries at the next transition
(not every tick); the alert and `last.error` of the API carry only the failure **class**
— `preset missing`, `preset invalid`, `write failed`, `reload failed`, `restart required`
(else `apply failed`) — never a path or parser text. A manual preset apply or curve
edit during a window is respected — the scheduler acts on **transitions only**, never
re-applies within a window. `Reload` (config PUT, import, preset apply) hands the new
`[[schedule]]` list to the scheduler (`Set(entries)`), which re-evaluates at the next
tick; a changed list that changes the active entry counts as a transition, an unchanged
active entry does not. State for the API: `Status()` → `{entries[{preset, from, to,
days[], fallback, active}], active: idx|-1, next{ts, preset}|null (preset "" when no entry
is active after the switch; null when nothing changes within 8 days), last{ts, preset,
ok, error}|null, timezone}` with `timezone` = zone abbreviation and offset (`CEST +02:00`).

### 6c. Events (internal/events, internal/ringfile)

```go
type Event struct { ID uint64; TS int64; Kind, Ch, Text, By string; End bool }  // json id, ts, kind, ch?, text, by?, end?
type Recorder interface { Add(e Event) }
func New(path string, logger Logger) *Log        // loads; writes nothing before the first Add
func ReadFile(path string) (*Log, error)          // read-only (CLI offline): an unreadable file is an error, a missing one empty
func (l *Log) Add(e Event)                       // TS 0 = now, End from the kind, next ID; flock, read, merge, write
func (l *Log) Since(span time.Duration, since int64) []Event   // ts > since, within span (≤ 7 d), oldest first
func (l *Log) Recent(n int) []Event; Open() []Event; EndOpen(keep, text, by) int
func NewQueue(l *Log, logger Logger) *Queue      // Add never blocks (256 queued, a full queue drops, logged once); Flush, Close
```

The event log is the record behind the chart markers: `<state dir>/events.json` (0600),
**7 days and at most 2000 entries** (the cap by ID; the age trim runs on a write, relative
to the new event, and is skipped for a write whose event lies more than 7 d after or more
than 1 d before the newest stored one — a clock step corrected before the next event
drops nothing; merges never trim by age, reads filter by age against now). `since`
compares `ts`: after a clock step back an incremental reader can miss events, so the
dashboard reloads the whole span every tenth load. Kinds and sources:

| Kind | Span | Recorded by | Text (example) |
|---|---|---|---|
| `preset` | — | web `applyPreset` (caller), scheduler on a successful switch (`by` = `schedule`) | `preset n5pro-cool (schedule 13:00-18:00)` |
| `override` / `override-end` | per channel | web `putOverride` / `deleteOverride` (an end only when an override span is open or the service reports one) | `hdd manual 150 (admin)` |
| `assist` | — (has a channel) | web `putAssist` | `assist hdd on (admin)` |
| `alert` | — | the alert ring's record hook for every recorded alert (daemon and CLI rings; `(not delivered)` on a delivery error); controller `raise` for an alert the cooldown suppressed, **once per kind and cooldown window** (`suppMarked`, cleared by the next delivery) | `alert temp (suppressed by the cooldown)` |
| `critical` / `critical-end` | per channel | `computeTargets`: the edge of `regulate`'s result (`ch.critOn`); a failed read keeps the state; `Run` ends it when the loop leaves (`endSpansAtStop`) | `ssd critical 76.0C (limit 75C)` |
| `ceiling` / `ceiling-end` | per channel | `applyCeiling` on entered/left; `swapChannelConfig` ends it when a reload changes the sensor; `Run` ends it when the loop leaves | `hdd ceiling 65C (disk:sda 65.5C)` |
| `failsafe` / `failsafe-end` | global | `writeAndFinish`: the first write-error failsafe of an episode (`inFS`), the first successful write after it; `failsafe` (ExecStopPost) opens one unless one is open | `failsafe (write error, 2 cycles)` |
| `start` | — | `Run`, before the first cycle | `started 0.7.0` |
| `panic` / `panic-end`, `panic-extend` | global span, point | `Panic` (by the caller; a start within 5 s of the last is none), `PanicStop`, `panicCycle` on expiry (`daemon`); a start during a running one is `panic-extend` | `full cooling until 14:32 (admin)` |
| `reload` | — | web `putConfig` and `importConfig` on success without restart (a preset apply is `preset` only) | `config reloaded (admin)` |
| `restore` | — | web `restoreConfigVersion` on success (also with restart required) | `config restored to version 7 (admin)` |

`by` is `user:<name>`, `token:<name>` or `cli` (the web `ackSource` of the caller),
`schedule` or `daemon`. Texts name kind, channel, values and the user or token name —
never a path, an alert message or a secret. Every state change is one event on its edge,
never one per cycle. The controller records through the `Queue` (`Options.Events`), so
neither the file lock nor a slow disk reaches the loop; a failed write is logged once
(`ringfile`) and the event stays in memory. serve ends the previous process's open spans
before `Run` (read from the log, the end events through the queue so the start never
waits on the lock; text `ended (daemon started)`), keeping an override restored from
its run file; the queue is drained on every exit of `serve`. `serve --dry-run` holds no
writer lock and may run next to the live daemon: its log is memory only
(`serveEventLog`), and unless `--run-dir`/`--state-dir` name one it has a run directory of
its own (temporary, removed at the end) and no state directory (`dryRunDirs`, #62; the
environment variables do not count, the CLI finds the live daemon by them). It never opens
`[log] file`, runs no schedules (a switch writes the config file) and keeps its automatic
certificate in the run directory (`tlsManager.autoDir`). The config file is the shared part:
a change made on its dashboard reaches it. CLI runs without the daemon write
through the same file (onfailure `alert`, apt hook: the alert hook; `failsafe`: the stop
marker) and read it (`n5-fangov events`, `ReadFile`: a permission error is exit 1, a
missing file "no events"). Merge by ID like the alert ring: an unknown
ID is taken over, the same ID with the same ts/kind/ch/text is one event, another
content keeps memory's and renumbers the file's.

`internal/ringfile` is the file half of both rings (`File[T]`): `Lock()` (flock on
`<path>.lock`, 2 s, a failure logged once and the write goes ahead), `Read()` (stat and
read on one handle, stamp file identity/mtime/size, unparsable = logged and ignored; every failure is
"nothing read"), `ReadErr()` (the same, but an open, read or parse error is returned and
a missing file is `found = false`; for the read-only CLI), `Changed()`,
`Write()` (0600 temp + rename, failure logged once). The owner keeps its records, mutex
and merge rule.

### 6d. Config versions (internal/cfgver, cmd wiring_versions.go)

Operator decision 0.7.0 point 4 (Ideenliste 4.1 + 6.10): the last **10** texts of
`config.toml`, a diff against the current file and a restore — a local undo, not a
backup.

- **What:** the whole text of `config.toml` (comments included). Presets are not
  versioned (they are created and deleted, never overwritten). A version's `by` and
  `reason` name the write that **replaced** it.
- **When:** every write of the daemon goes through `saveVersioned` under
  `configFileMu` (editor `PUT /api/config`, preset apply, assist switch, account, alert
  transport, dashboard sensors, certificate manager — its `writeMode` too since rc2 —,
  import, restore). Before it writes it hands the text on disk to
  `Store.Before(path, by, reason, quiet)`, which returns the id it stored (0: none); a
  write that leaves the text as it is stores nothing, a text equal to the newest
  version neither (then `Before` returns that newest id: restoring it undoes the write
  all the same). `Store.Wrote` keeps a copy of what was written
  (`config-versions/current.toml`). The scheduler's preset switch is quiet
  (`saveConfigQuiet`, `by` = `schedule`): no version (it recurs daily and would fill the
  ring), unless it is about to overwrite a hand edit.
- **Hand edits:** a file that differs from `current.toml` was edited by hand. At start
  (`Store.Start`) and before the next write the daemon's last text is stored with the
  reason `external edit` (`by` empty: it was replaced by a hand edit); before a write
  the hand-edited text follows, named after that write (`by`, `reason`; also after a
  quiet one). Both can thus be restored. `Start` leaves the hash of a hand edit it found in
  the index (`hand_edit`) until a version holds that text, because `current.toml` equals the
  file from then on: a quiet write stores the text while the hash matches (#70). Known false positives (documented, not
  fixed): when `current.toml` could not be written (state dir full or read-only) the
  next write finds the file "changed" and stores an `external edit` of a text the daemon
  wrote itself (a missing `current.toml` counts as edited); a CLI that writes the file outside the daemon while it runs (`import`,
  `passwd`, `setup`) appears as `external edit` too — correct as to who wrote it, but no
  caller and no reason.
- **Who:** a request's handler wraps only its store call (not the body read) in
  `Deps.ConfigActor(by)` (`asCaller`; the legacy-hash upgrade at login as the daemon):
  cmd's `withActor` takes `actorMu` for that call (released deferred, also when the
  store call panics; PBKDF2 of the login upgrade runs before it; the certificate manager's
  `Regenerate` writes no config and runs outside) and publishes the caller
  (`user:<name>`, `token:<name>`, `cli`); the call reports back the version it stored
  and the hash of the text it wrote. Lock order `actorMu` → the certificate manager's
  `mu` → `configFileMu` → store mutexes and the manager's `pinMu` (`pinConfig` takes
  only `pinMu`, so `writeMode` may take `configFileMu`; `writeMode` sets the pin fields
  before it releases `configFileMu`, so a waiting writer pins the new mode). Writes outside a request name
  their author themselves (the scheduler `schedule`, the certificate manager at start
  none) and never read the actor.
- **Undo:** `PUT /api/config`, preset apply and the assist switch answer `version`
  (the id the write stored, 0: none) and `config_sha256` (the text written). The
  dashboard's Undo restores exactly that version with `if_current` = that hash; a file
  that changed meanwhile (another user, the scheduler) is 409 and nothing is undone.
- **Storage:** `<state dir>/config-versions/NNNN.toml`, `index.json` (ids rising,
  newest last) and `current.toml`; files 0600, directory 0700, written atomically. The
  11th version drops the oldest from the index; its file is removed only after the
  index is saved. An `index.json` that does not parse is moved aside
  (`index.json.corrupt-<unix>`, logged) and a fresh index continues after the highest
  file. Never in the settings bundle; removed with the state directory (uninstall,
  purge). Without a state dir there are no versions (501).
- **Failures** never block the config write: one log line per cause (operation and
  OS error, without the temp file names), the write goes on.
- **Restore** (`fileVersions.Restore(id, ifCurrent)`): refused with `ErrChanged` (409)
  when `if_current` no longer matches; validated like an import (a text that does not
  parse, or that carries the password placeholder `<unchanged>`, is refused, 400,
  nothing written), the tls keys pinned, written with reason `restore <id>` (the text
  before becomes a version, its id is the answer's `version` — 0 when none was stored),
  then the reload hook; `ErrRestartRequired` → 202. Keys that take effect at the next
  start only are written and reported (`restart_keys`: `web.listen`, `web.auth`,
  `web.user`, `web.password_hash`, `web.allowed_hosts`, `web.behind_tls_proxy`,
  `log.*`, `daemon.profile`; the tls keys are pinned). The running web credentials are
  not swapped by a restore: a restored password applies after a restart. The detail
  (`Impact`) lists the restart keys and warnings ahead of a restore: sign-in switched
  off, the listener leaving loopback, another user; the dashboard and `n5-fangov config
  restore` (y/N unless `--yes`; refused without `--yes` when standard input is not a
  terminal) show them with the password note. Both send the detail's `config_sha256` as
  `if_current`: a file changed after the summary was shown is 409, nothing restored. During full cooling a
  restore is accepted and applies after it like any change. Event `restore` (Operation
  group) with the version number.
- **Secret:** `password_hash` never leaves through the API or the CLI: version and
  current text are redacted (`"<redacted>"`; `"<redacted, changed>"` in a version whose
  hash differs from the current one, plus `password_changed`); every hash of the
  current file and of all stored versions is removed as a substring, anything shaped
  like a hash (`pbkdf2$…`, 64 hex) too, and a line naming `password_hash` that is not a
  plain assignment is blanked — so a version that does not parse (inline table,
  multi-line string) leaks nothing. Error texts likewise (`redactErr`). The diff runs on
  the redacted texts.
- **Diff:** `cfgver.Diff` cuts the common head and tail, then a plain LCS line diff
  (no library) on one flat int32 table; an empty side needs none, a middle whose
  (n+1)×(m+1) table is larger than `MaxCells` (4 Mi cells — a 256 KiB file can have
  130 000 lines) counts as replaced (all `-`, then all `+`), so a large config cannot
  exhaust the daemon's memory. `cfgver.Sections` names the sections whose non-comment
  lines differ (`[alert]`, `[[channel]] hdd`, `[[assist]] hdd` with its sources,
  `[[schedule]] quiet`). The list shows for each version the sections the next state
  (the next version or the current file) changed; the detail the diff current → version
  (what a restore changes), its `changes`, `restart_keys` and `warnings`.
- **CLI:** `config versions | diff ID | restore ID [--yes]` over the socket; without the
  daemon `versions` and `diff` read the directory and the config file, `restore` is
  refused.
## 7. Alerts (internal/alert)

```go
type Sink interface { Alert(kind, msg string); Name() string }      // fire-and-forget, never panics
type Sender interface { Send(kind, msg string) error }               // delivery error returned, still logged
type ContextSender interface { SendCtx(ctx, kind, msg string) error }
func NewFor(transport, mailTo string, logger Logger) (Sink, string)  // configured → effective sink + its name
func NewForConfig(c Config, logger Logger) (Sink, string)             // Config{Transport, MailTo, WebhookURL, WebhookFormat}; NewFor is the mail-only shorthand
func Available() (pve, mail bool)
type Swappable struct{…}   // Set(Sink)/Get(); the controller and serve hold the Swappable, Configure swaps the inner sink
type Ring struct{…}        // NewRing(inner, path, logger): records every alert that passed the cooldown (ring of 50,
                           // mirrored to <state dir>/alerts.json), Recent(n) newest first, Last() kind → ts;
                           // Record{ID, TS, Kind, Msg, Error, Attempts, LastTS, AckTS, AckBy}: a further failed
                           // try of an alert (same kind, text equal but for numbers, ≤ 10 min after the last
                           // try, not acknowledged, not a test) continues the record: Attempts, LastTS and Error
                           // move, TS and Msg stay (#81); ID in arrival order, kept across
                           // restarts (a file without ids is numbered in file order on load);
                           // shared file: every write under flock <path>.lock reads, merges by ID
                           // (same ID + ts/kind/msg = one record, ack and the higher Attempts kept; other content: the merging ring's own
                           // record keeps the ID, the file's is renumbered or, older than a full ring, dropped)
                           // and writes; reads merge when the file, mtime or size changed (#54; the file side is
                           // internal/ringfile, shared with the event log); SetOnRecord(fn) sees
                           // every new record (serve and the CLI mark alerts in the event log), not a
                           // continued one;
                           // Ack(ids, by) (n, unknown) — an unknown id acknowledges nothing; AckUpTo(id, by) n;
                           // Open() n. Acknowledgement is display state only: no sink, cooldown or failsafe
                           // reads it; a new record is always open
var ErrTestBusy            // second test while one runs (409)
func TemplateFiles() map[string][]byte; TemplateStatus(); InstallTemplate() (path, error)
```

Sinks: `PVE` (`perl -MPVE::Notify`, payload over the environment, template `n5-fangov`,
severity warning, fields `type`, `hostname`, `kind`), `Mail` (`mail(1)`, recipient after
`--`), `Webhook` (below), `Log`, `Off` (journal line `suppressed (transport off)`),
`Multi`. `auto` = pve when `/usr/share/perl5/PVE/Notify.pm` and perl exist, else mail,
else log; `pve`/`mail` without their tool degrade in the same order; `webhook` is never
chosen by `auto` and degrades to `log` (with the effective name `log`) only when its URL
is empty. Delivery is bounded (30 s + wait delay). With `pve-notify` in effect the daemon asks
`access(2)` whether it can write the queue of PVE 9.3 (`QueueWritable`, no file is created; a
missing directory is no finding) at start and hourly, and names it in the journal (on a
change), in `problem` of `GET /api/alerts`, on the Health page and in `check`, which asks the
running daemon: a CLI run is outside the sandbox and cannot tell (#82). The PVE template pair exists twice —
`deploy/pve-notification/` (installer) and `internal/alert/templates/` (daemon/CLI) — and
`make verify-deploy` checks they are identical. **Alert texts are ASCII** (kind, title,
message, the `Title` header): the PVE mail path delivers the body without a charset and a
mail client renders `—` as `â€”` (seen 2026-09-18). `alert.ASCII` is applied at the sink
boundary (PVE, Mail, Webhook, Log — `TestAlertTextsASCII`), so whatever a caller composes
is delivered ASCII; the Ring (dashboard, `/api/alerts`) keeps the composed text, and the
literals the daemon composes are kept ASCII anyway (no `—`, `°` in alert-bearing strings).

`Webhook` (effective name `webhook`): one `POST` per alert to `webhook_url` with
`http.Client{Timeout: Timeout}` (system CA pool, no insecure option; redirects not
followed), `User-Agent: n5-fangov/<version>`, headers `X-N5-Fangov-Kind: <kind>` and
`Title: n5-fangov <kind> on <host>` (ntfy reads `Title`). Body by `webhook_format`:
`json` → `Content-Type: application/json`,
`{"type":"n5-fangov","kind":"stall","severity":"warning","hostname":"n5host","title":"n5-fangov stall on n5host","message":"<msg>","ts":1789500000}`
(`title` + `message` are what Gotify and Home Assistant read; ntfy shows the JSON text as
the message); `text` → `Content-Type: text/plain; charset=utf-8`, body `<msg>` (ntfy and
plain receivers). A 2xx answer is success; anything else or a transport error is the
delivery error `webhook: <status or error>` (returned by `Send`, logged by `Alert`). Log
lines, `check` and the CLI name the URL **redacted** (`RedactURL`: scheme, host and the
first path segment — `https://ntfy.example/n5`, `https://ha.example/api/…` —, never the
userinfo, the query or a deeper path; a string that does not parse is cut by the same
rules) because Gotify puts its key into the query and Home Assistant an id into the path;
the full URL appears only in the config text (the file, `GET /api/config`, the settings
export and the config versions, all scope `admin`) and in `GET`/`PUT /api/alerts`
`webhook_url` for the operator's cookie, Basic and socket callers — a **token caller** of
any scope gets it redacted there. The config text is not redacted for an `admin` token: a
script that writes back what it read would replace the URL by the redacted one. The parser's warning about an invalid `webhook_url` names the
value's origin only (`https://h.example/… must not carry user:password (userinfo), ignored`;
`value is not a URL, ignored` when there is no scheme and host), never the value.
`Available()` is unchanged; the panel's "tool available" for webhook is always true.

## 8. Certificates (internal/tlscert) and TLSMgr (cmd)

```go
type Options struct { Dir string; Hosts []string; Org string; Logf func(string, ...any) }
func EnsureAuto(o Options) (tls.Certificate, string, error)   // ECDSA P-256, self-signed, 10 y, IsCA + KeyUsageCertSign,
                                                              // name constraints = exactly the SANs (IPs /32, /128), MaxPathLen 0;
                                                              // SANs always include localhost, 127.0.0.1, ::1; reissued with the
                                                              // same key when the requested SANs are not covered, expired or unloadable
func Reissue(o Options) (tls.Certificate, kept bool, error)   // new certificate, key kept when loadable
func LoadFiles(certFile, keyFile string) (tls.Certificate, error)
func ValidatePair(certPEM, keyPEM []byte, hosts []string) (tls.Certificate, []string, error)
    // every CERTIFICATE block (leaf first), the first *PRIVATE KEY block (PKCS#8, PKCS#1, SEC 1);
    // errors: no PEM, ErrEncryptedKey, key type the server cannot sign with (ECDSA ∉ {P-256,P-384,P-521}, RSA < 1024),
    //         key mismatch, expired, not yet valid, CheckUsable failed
    // warnings: SAN list lacks host <h>, expires in N days (< 30), no SANs, weak key (RSA < 2048), SHA-1/MD5 signature
func ServerConfig(getCert) *tls.Config   // TLS 1.2+, AEAD suites, h2, SessionTicketsDisabled
func CheckUsable(cert) error              // one in-process handshake over net.Pipe
func Info(cert) InfoData                  // Subject, Issuer, DNSNames, IPs, NotBefore/After, FingerprintSHA256, IsCA, KeyAlgo, SerialHex
func Warnings(info, hosts, now) []string; MissingHosts(info, hosts) []string; DaysLeft(notAfter, now) int  // ceil
func PEM(cert) / DER(cert) ([]byte, error); WritePrivate(path, data) error   // 0600, atomic
type Store struct{…}  // NewStore(cert); Get(*tls.ClientHelloInfo) for tls.Config.GetCertificate; Set(cert) → next handshake; Current()
```

`web.Server.ServeTLSStore(ctx, ln, *Store)` is the listener (`ServerConfig(store.Get)`,
HSTS `max-age=31536000` on every answer); `ServeTLS(ctx, ln, cert)` wraps a fixed store.

```go
type TLSMgr interface {          // web.Deps.TLSMgr, implemented by cmd tlsManager
    Info() (tlscert.InfoData, mode string, err error)       // auto | file | off | "auto (fallback from file)"
    ExportPEM() ([]byte, error); ExportDER() ([]byte, error)
    Regenerate(keepKey bool) (tlscert.InfoData, kept bool, error)   // auto only; file → ErrTLSFileMode (409)
    Upload(certPEM, keyPEM []byte) (tlscert.InfoData, []string, error)   // validation failure → ValidationError (400)
    ResetAuto() (tlscert.InfoData, error)
}
type TLSFallback interface{ Fallback() bool }   // optional
```

Manager semantics: tls directory `<config dir>/tls`; auto pair `cert.pem`/`key.pem`; an
upload lands as `custom-cert.pem`/`custom-key.pem` (0600) and sets `[web] tls = "file"`,
`cert_file`, `key_file` via `config.SetKey` — config first, then `Store.Set`; a failed
config write restores the previous files. `ResetAuto` reuses the auto pair, sets
`tls = "auto"` with empty paths and deletes the custom files (paths outside the tls
directory are left alone). Mode `off` (or no TCP listener) → `ErrTLSOff` from everything
but `Info`. Regenerate/Upload/ResetAuto serialise on a mutex; every certificate passes
`CheckUsable` before it reaches the store. **The manager owns the three `[web]` tls keys:**
every cmd store that rewrites the file (config, bundle, presets, alerts, account,
dashboard) is built with `tlsManager.pinConfig func([]byte) []byte`, which re-applies mode
and paths to the text before it is written (byte-identical text is left alone; not applied
under a `--listen` override or without a TCP listener). Fallback: `tls =
"file"` whose pair cannot be served keeps the dashboard up on the auto pair, logs
`FALLBACK`, sends the cooled `tls` alert; Info reports `auto (fallback from file)`, Upload
or ResetAuto end it. CLI `cert reset|upload|regen` work offline on a broken pair;
`cert info|export` need a loadable one.

## 9. Web and API (internal/web)

`web.New(Deps)` yields `Handler()` (TCP: guard) and `SocketHandler()` (unix socket: no
guard, caller `via: "socket"`, hash redacted as well). Guard order on TCP: Host header must
be an IP literal, `localhost`, the listen host or an `allowed_hosts` entry (else 421);
then the caller is resolved once — cookie session → `Authorization: Bearer` API token →
`AuthConfig` Basic — and rides in the request context (`web.CallerFrom`); state-changing
methods need `X-N5-Fangov-Csrf: 1` (else 403) **unless the caller is a Bearer token** (a
browser cannot attach that header cross-site, the CSRF header guards cookie and cached
Basic credentials); then visibility (401 anonymous on a protected path) and, for a token
caller, the **scope** check (403). Anonymous access to a protected path is a silent 401
(no log, no limiter count, no `WWW-Authenticate`). A presented Basic credential or Bearer
token that fails is counted and logged (`web: auth failure from <ip> (user …)` /
`web: bearer token rejected from <ip>: <unknown|expired>`); limiter in three layers: the
delay counter per IPv4 address or IPv6 /64 prefix (zone stripped) — 5 free, then 250 ms
doubling to 2 s, reset after 10 min or a success —, the concurrency cap per full address
— at most 4 delayed attempts in flight, further ones `429` before any PBKDF2, so one host
cannot lock its whole /64 out —, and process-wide at most 4 password verifications at the
same time, whatever the source (`429` beyond). Bearer lookups are one sha256 and go
through the concurrency cap and a delay counter **of their own** (separate buckets per
prefix: a valid token resets only the bearer bucket, a password success only the password
bucket — neither shortens the other's delay), not the PBKDF2 semaphore.
`http.AllowQuerySemicolons` wraps both handlers. Body limits: 256 KiB config/import, 64
KiB certificate upload, 4 KiB override/login/account/token JSON; 413 above. Errors are
`{"error": "..."}` (plus `"errors": [...]` where a list exists). Every write to the config
file is serialised in cmd (`configFileMu`).

**API tokens** (`internal/web/token.go`, store `Deps.TokenFile` = `<state dir>/tokens.json`,
0600, atomic, format 1, cap 50): a token is `n5t_` + 32 random bytes base64url (43
chars), shown once at creation; the store keeps `sha256(token) → Token{ID, Name, Scope,
Created, Expires (zero = never), LastUsed, LastIP}` and mirrors every change to the file;
`ID` = first 8 hex of the hash. `LastUsed`/`LastIP` are refreshed at most once a minute.
Tokens are **not** bound to the credential epoch: a password change, "Sign out other
sessions" and a user rename leave them valid — revocation is explicit. With
`auth = "none"` a Bearer header is ignored (everyone is signed in, `via: "none"`) and `POST /api/tokens` answers 409 `auth is none`.
Name rule `^[A-Za-z0-9][A-Za-z0-9 ._-]{0,31}$`, unique among stored tokens (409).
Scopes, cumulative:

| Scope | Allows |
|---|---|
| `read` (default) | `GET` on `version`, `about`, `session`, `openapi.json`, `state`, `history`, `history.csv`, `system`, `sensors`, `profiles`, `presets`, `presets/{name}`, `alerts`, `dashboard`, `schedules`, `tls` (info only, not the certificate downloads), `driver`, `health`; `POST /api/preview` (computes, writes nothing) |
| `control` | read + `PUT`/`DELETE /api/override/{name}`, `POST /api/presets/{name}/apply`, `PUT /api/dashboard`, `PUT /api/assist/{name}`, `POST /api/alerts/ack` |
| `admin` | everything the dashboard can do **except** token and account management: `/api/tokens*`, `/api/account/*`, `/api/login`, `/api/logout` answer 403 to any token (a leaked admin token cannot mint tokens or change the password); the whole-file writes (`PUT /api/config`, import, restore) refuse a token that changes `[web]` `auth`, `user` or `password_hash` (403, `checkWrite`) |

Out of scope → 403 `{"error":"token scope read does not allow PUT /api/override/cpu","scope":"read","required":"control"}`.
The scope of every endpoint is a column of the route table (`openapi.go`) — one source
for the guard, the OpenAPI document and the docs. A per-token request limit of 20 req/s
sustained, burst 40 (token bucket per `ID`, in memory) answers 429
`{"error":"token rate limit"}` above; the limiter never blocks cookie or Basic callers.

**OpenAPI** (`GET /api/openapi.json`, public, `Cache-Control: no-store`, ETag = sha256 of
the body, 304 on `If-None-Match`): an OpenAPI 3.1 document rendered once at start from the
route table `(*Server).routeTable() []route{Method, Path, Handler, Class, Scope, Summary,
Body, Response, Responses, Params}` that `routes()` also registers from — the table is the
only place a route is declared (`Response` names the 2xx component schema, `Params` the
query parameters). `info.version` = the daemon version,
`servers: [{url: "/"}]`, security schemes `bearer` (http/bearer), `basic`, `cookie`
(apiKey in cookie `n5fangov_session`); every operation carries `summary`, its parameters
(path `{name}`, query `minutes`/`since`/`lines`/`strict`), `requestBody` with the content
type and, where the body is JSON, a schema from `components.schemas`, the response codes
listed in the endpoint table with descriptions, `x-class` (`public`, `filtered`,
`protected`) and `x-scope`. Component schemas: `Error`, `State`, `Channel`,
`HistoryPoint`, `Override`, `Version`, `Session`, `Token`, `TokenCreate`, `TokenCreated`,
`Alerts`, `AlertsUpdate`, `AlertsAck`, `Healthz`, `Driver`, `Schedules`, `Dashboard`, `Assist`, `AssistSwitch`, `PreviewRequest`, `Preview`. Test `TestOpenAPICoversRoutes`: every
registered pattern appears in the document and vice versa; `TestOpenAPIShape`: version,
summaries, responses, scope values.

`Deps` members and the 501 rule: `Service` (control), `Config` (`ConfigStore`), `Validate`
(`config.Parse`), `Presets` (`PresetStore` + optional `PresetDetailer`, `PresetRenamer`, `PresetChannelSaver`),
`Log LogStore`, `Bundle`, `Profiles`, `Sensors`, `Version`, `Auth AuthConfig`,
`AllowedHosts`, `TLS`, `TLSMgr`, `TLSHosts`, `Logf`, `SessionFile`, `TokenFile`,
`Account`, `Alerts`, `Dashboard`, `Assist` (`AssistStore`: `SetEnabled(channel, on)`; cmd
`assistStore` writes the line with `config.SetAssistEnabled` under the config file lock,
then hands the file's tables to `Controller.ApplyAssists`), `Schedules` (`ScheduleStatus func() any`; nil → 501),
`About`, `System func() any`, `Channels func() []string` (history CSV column order; nil →
the snapshot's channel order), `Driver func() any` and `Health func() any` (cmd
`healthView`, `wiring_health.go`; nil → 501), `HealthGrace` (the `/healthz` grace, cmd: 3 ×
the cycle interval). A nil store makes its endpoints answer 501. `AlertAcker` (`Ack`,
`AckUpTo`, `Open`) is an optional side of the `AlertMgr`; without it `POST
/api/alerts/ack` answers 501 and `GET /api/alerts` carries no `open`.

Visibility with `auth = "basic"` (the UI mirrors it; with `auth = "none"` every caller
counts as signed in, `via: "none"`):

| Class | Anonymous | Signed in (cookie, Basic or token within scope) |
|---|---|---|
| public | full | full |
| public, filtered | reduced (`state`: `ts, status, profile, verified, hw_status, uptime_s, dry_run, channels[name,pwm,sensor,temp,duty,target,rpm,mode,assist{enabled,boost}]`; `history`: points without `extra`) | full |
| protected | 401 | full |
| static (`/`, `app.js`, `app.css`, `mock.js`) | full | full |

| Endpoint | Class | Request | Answer |
|---|---|---|---|
| `GET /api/version` | public | — | `{name, version, prerelease, tls, auth, limits{…}}`; `limits` = the validation bounds the UI takes from the daemon: `min_hdd_override`, `critical_min`, `critical_max`, `curve_points_max`, `dashboard_sensors_max`, `password_min`, `password_max`, `hysteresis_max`, `min_on_max_s`, `ceiling_min` (30) (temperature range, point minimum and the name rules are UI constants); the OpenAPI `Version.limits` schema lists exactly these keys (test) |
| `GET /api/about` | public | — | `{name, version, prerelease, license, license_url, repo, author, author_url, go, credits[{name,url,note}]}` |
| `GET /api/session` | public | — | `{authenticated, mode: none\|basic, user, expires?, remember?, via: cookie\|basic\|bearer\|none, scope?, token_id?}` (token caller: `user` = token name) |
| `GET /api/openapi.json` | public | — | OpenAPI 3.1 document (above) |
| `GET /healthz` (also HEAD) | public | — | `{status}` only, `Cache-Control: no-store`: 200 `ok` (last cycle ok or dry run), 200 `starting` (no cycle finished, within `HealthGrace` of the start), 503 `stuck` (beyond it, or the last cycle `ts` older than `HealthGrace`), 503 `degraded` (`write-error`, `sensor-error`, a channel in `sensor-error` or `stall`), 503 `failsafe` (a channel in failsafe; wins), 503 `unavailable` (no service). `critical` and `manual` are working protection: 200 |
| `POST /api/login` | public, CSRF, limiter | `{user, password, remember}` ≤ 4 KiB | 200 `{ok, user, expires, remember}` + `Set-Cookie`; 401 `invalid user or password`; 429; 403 for a token caller |
| `POST /api/logout` | public, CSRF | — | 204; cookie cleared, session revoked; 403 for a token caller |
| `GET /api/state` | filtered | — | snapshot (section 6) |
| `GET /api/history?minutes=120&since=TS` | filtered | `minutes` 1..10080 (default 120); tier by span (section 6a) | `[{ts, temp{}, duty{}, rpm{}, extra{}, assist{}}]`, only `ts > since` |
| `GET /api/events?minutes=120&since=TS` | filtered | `minutes` and `since` as `/api/history` | `[{id, ts, kind, ch?, text, by?, end?}]` oldest first, only `ts > since` (section 6c); anonymous: `[{ts, kind, ch?, end?}]`; 501 without an event log |
| `GET /api/history.csv?minutes=N` | protected, `read` | `minutes` as above | text/csv attachment `n5-fangov-history-<host>-<ts>.csv` (`<ts>` = `YYYYMMDD-HHMMSS` in the host's **local** time, the same clock as the `time` column; the log export and the settings bundle names use the same stamp): header `ts,time,<ch>_temp,<ch>_duty,<ch>_rpm,…,<extra id>…` (channels in daemon order, then extra ids sorted), `time` RFC 3339 local, empty cell = absent |
| `GET /api/tokens` | protected, session only | — | `{tokens[{id, name, scope, created, expires (null = never), last_used, last_ip, expired}]}`; 403 for a token caller |
| `POST /api/tokens` | protected, session only, CSRF | `{name, scope: read\|control\|admin, ttl_days: 0..3650}` (scope default `read`, ttl default 90, 0 = never) ≤ 4 KiB | 201 `{ok, token, id, name, scope, expires, warning?}` (`warning` = "token never expires" for 0); 400 rule; 409 `auth is none`, name taken or 50 tokens; 403 token caller (list and revoke work with `auth = "none"`, create does not) |
| `DELETE /api/tokens/{id}` | protected, session only, CSRF | `{id}` = 8 hex | 200 `{ok, revoked}`; 404 |
| `GET /api/schedules` | protected, `read` | — | `{entries[{preset, from, to, days[], fallback, active}], active: idx\|-1, next: {ts, preset}\|null, last: {ts, preset, ok, error}\|null, timezone}`; 501 without a scheduler |
| `GET /api/config` | protected | — | `{raw, config{daemon, web, log, alert, dashboard, channel[], schedule[], assist[], warnings[]}}`; `password_hash` is `<unchanged>` in both |
| `PUT /api/config[?strict=1]` | protected | raw TOML ≤ 256 KiB; `<unchanged>` restores the stored hash | 400 `{error, errors[]}` on a syntax error (nothing written); with `strict=1` also on any `[[channel]]` value that would be replaced by a default (warnings on the other tables stay `warnings[]`); else write (tls keys pinned, `[alert]` re-applied) → reload: 200 `{ok, restart_required:false, warnings[]}` or 202 `{restart_required:true}` |
| `GET /api/config/export` | protected | — | JSON attachment `n5-fangov-settings-<ts>.json`: `{format:1, version, exported, config, presets{}}`, hash redacted |
| `POST /api/config/import` | protected | the bundle | everything validated first; 200 / 202 / 400 `{error: "import rejected: …", errors[]}` |
| `PUT /api/override/{name}` | protected | `{duty}` or `{percent}` ≤ 4 KiB | 200 `{ok, channel, duty, mode}` (applies next cycle; critical/stall win); 400 below `MinHDDOverride` |
| `DELETE /api/override/{name}` | protected | — | 200 `{ok, channel, mode}` |
| `GET /api/presets` | protected | — | `[{name, channels[names], builtin, description}]` |
| `GET /api/presets/{name}` | protected | — | `{name, builtin, description, channels[{name,pwm,sensor,curve,critical,stop,hysteresis,min_on}]}`; 404 |
| `POST /api/panic` | protected, `control` | `{"action":"start"\|"stop"}` | 200 `{active, until}` (until unix, 0 = none); 400 other action; 409 refused with the reason (profile monitor, read-only driver); 501 not wired (section 6 "Full cooling") |
| `POST /api/presets/{name}/apply` | protected | — | 200 `{ok, applied}` / 202 `{restart_required}`; 404 unknown or built-in of another profile |
| `PUT /api/presets/{name}` | protected | empty, or JSON `{channels[{name,pwm,sensor,curve,critical,stop?,hysteresis?,min_on?}]}` ≤ 256 KiB | empty body: saves the current `[[channel]]` tables; JSON body (`PresetChannelSaver`, else 501): stores the composed channels **without applying** — rendered as `[[channel]]` TOML and parsed with the config rules, every warning the parser would substitute a default for is an error, and the channel names must be the running config's (a preset is applied to this host); 200 `{ok, saved}`; 400 `{error, errors[]}`; 409 built-in; 413 |
| `POST /api/presets/{name}/rename` | protected | `{name}` | 200 `{ok, name}`; 409 built-in or target exists; 404 |
| `DELETE /api/presets/{name}` | protected | — | 200; 409 built-in; 404 |
| `GET /api/sensors` | protected | — | `[{id, description, temp?, kind?}]` (catalogue with live readings; `kind` `ssd`/`hdd` for `disk:*`, section 5) |
| `GET /api/dashboard` / `PUT /api/dashboard` | protected | `{sensors[]}` | `{sensors}` / `{ok, sensors, warnings[]}`; 400 above 8 or unparsable id |
| `POST /api/preview` | protected, `read` | optional JSON `{channels[], preset, assist{}, span: 24h\|7d}` ≤ 256 KiB; channels validated like the preset body (pwm/stop default to the running channel), not with `preset` | 200 `{span, step, note, order[], channels{<name>: {series[{ts, actual, preview, boost}], summary{actual, preview}, error?, measured?}}}` (section 6 "Preview"); 400 invalid body, curve rules, unknown channel, assist without a table, bad span; 404 unknown preset; 429 another preview runs; 501 no previewer. Writes nothing |
| `PUT /api/assist/{name}` | protected, `control` | `{enabled: bool}` ≤ 4 KiB (unknown members 400) | writes only the `enabled` line of the channel's `[[assist]]` table (section 3), then the file's `[[assist]]` tables to `Controller.ApplyAssists` (next cycle; a table added by hand included): 200 `{ok, channel, enabled}`; 404 no valid table in the file; 500 not written, or written but the table does not fit the running channels (`ReloadError`; nothing applied, restart); 501 no store |
| `GET /api/config/versions` | protected, `admin` | — | `[{id, ts, by, reason, sections[]}]` newest first (section 6d); 501 without versions |
| `GET /api/config/versions/{id}` | protected, `admin` | — | `{id, ts, by, reason, sections[], raw, diff[{op, line}], changes[], removed, added, password_changed, restart_keys[], warnings[]}` (redacted; diff current → version); 404 unknown |
| `POST /api/config/versions/{id}/restore` | protected, `admin`, CSRF | optional `{if_current}` | 200/202 `{ok, restored, version, config_sha256, restart_required, restart_keys[], warnings[]}`; 400 does not parse or placeholder (nothing written); 404; 409 `if_current` stale; 500 not written / not reloaded (`ReloadError`) |
| `GET /api/profiles` | protected | — | `[{name, title, verified, hw_status, notes, active}]` (`hw_status` of this machine per profile, `verified` = validated or tested) |
| `GET /api/log?lines=N` | protected | 1..5000 | `{lines[], source: file\|journal}` |
| `GET /api/log/export` | protected | — | text attachment `n5-fangov-<host>-<ts>.log` (current file; journal: newest 100000 lines) |
| `DELETE /api/log` | protected | — | `{cleared:true, note}`; 501 without a file |
| `GET /api/tls` | protected | — | `{mode, info\|null, hosts[], warnings[], fallback}` |
| `GET /api/tls/cert.crt` / `cert.cer` | protected | — | PEM / DER attachment (certificate only) |
| `POST /api/tls/regenerate` | protected | `{keep_key}` (default true) | `{ok, keep_key, kept, info}` + `warning` when a new key; 409 in mode file |
| `POST /api/tls/upload` | protected | multipart `cert`/`key`[/`force`] or JSON `{cert, key, force?}` ≤ 64 KiB | `{ok, mode:"file", info, warnings[]}`; 400 invalid pair; 400 `{error, host, force_required:true}` when the leaf does not cover the session's name (HSTS guard) |
| `POST /api/tls/reset` | protected | — | `{ok, mode:"auto", info}` |
| all `/api/tls/*` except GET | — | — | 409 `tls is off` in mode off |
| `GET /api/account` | protected | — | `{user, mode, sessions[{id, created, expires, last_seen, remember, ip, current}]}` |
| `POST /api/account/password` | protected | `{current_password, new_password}` (8..128) | `{ok}`; 403 `current password wrong` (counted); 409 `auth is none` |
| `POST /api/account/user` | protected | `{current_password, user}` | `{ok, user}`; same errors |
| `POST /api/account/sessions/revoke` | protected | `{others:true}` | `{ok, revoked}` |
| `GET /api/alerts` | protected | — | `AlertStatus{transport, effective, mail_to, webhook_url, webhook_format, pve_available, mail_available, problem?, template{installed,current,writable,path,reason}, cooldown, kinds[]} + {last{kind:ts}, recent[{id,ts,kind,msg,error?,attempts?,last_ts?,ack_ts?,ack_by?}], open}`; `webhook_url` full for cookie, Basic and socket callers, redacted (`RedactURL`) for a token caller of any scope |
| `PUT /api/alerts` | protected | `{transport, mail_to, webhook_url?, webhook_format?}` (omitted keys keep the value **in the file** — the merge basis is the `[alert]` section read under the file lock, only the keys sent are written; a transport other than `webhook` **clears `webhook_url`** in the file and in effect, so a receiver key does not linger after the switch back — the daemon has no other `[alert]` writer, `PUT /api/config` and an import write the text they are given) | `{ok, status}` (`webhook_url` redacted for a token caller as in `GET`); 400 (invalid URL, format, mail_to; `webhook` without URL) |
| `POST /api/alerts/test` | protected | — | `{ok, transport}`; 502 `{error, transport}` delivery failed; 409 test in progress |
| `POST /api/alerts/template` | protected | — | `{ok, path}`; 501 no PVE; 500 with the CLI hint |
| `GET /api/system` | protected | — | `sysinfo.Info` verbatim (section 10), `Cache-Control: no-store` |
| `POST /api/alerts/ack` | protected, `control`, CSRF | `{ids:[…]}` (1..50) or `{all:true, up_to}` ≤ 4 KiB | 200 `{ok, acked, open}`; 400 both, empty ids, `all` without `up_to`; 404 `{error, unknown[]}` (nothing acknowledged); 501 without `AlertAcker`. `ack_by`: `user:<name>` (cookie, Basic; `user` with auth none), `token:<name>`, `cli` (socket) |
| `GET /api/driver` | protected, `read` | — | `{module, loaded, version, srcversion, mode, expected, pending}`: n5pro from `/sys/module/minisforum_n5_it5571` (`mode` = `n5driver.State.Mode()`), `expected` = the MODULE_VERSION of the installed package (the `check` rule, looked up at most once a minute), `pending` = loaded and `version != expected`; other profiles: the hwmon chip name, no versions |
| `GET /api/health` | protected, `read` | — | `{checked, summary, checks[{level,name,detail}], gate[…], driver, started, status, last_events{kind:ts}}`: `runChecks` of `check` (levels ok/warn/fail, summary `all good` / `passed with warnings` / `FAILED`), the kernel gate (alert lines fail, info lines warn) — computed when `/lib/modules` is readable, else read from `<state dir>/kernel-gate.json`, which `check --after-update` writes (0600, `{ts, lines[]}`; the unit hides `/lib/modules` with `ProtectKernelModules`), the `dkms` check line then `skipped` —, `last_events` for restart, failed, emergency, kernel, driver; computed at most every 15 s, one build at a time |
| other `/api/*` | — | — | 404 `{error}` |

Sessions: cookie `n5fangov_session=<token>; Path=/; HttpOnly; SameSite=Strict;
Max-Age=<remaining>`, `Secure` when the request came over TLS or `behind_tls_proxy` is
set. Token 32 random bytes base64url; lifetime 12 h, 30 days with remember; `LastSeen`
refreshed at most once a minute. `SessionStore` keeps `sha256(token) → Session{ID, User,
IP, Created, Expires, LastSeen, Remember}` in memory and mirrors it to `SessionFile`
(0600, atomic) on every change; cap 50, oldest dropped; `ID` = first 8 hex of the hash.
`Create`, `Lookup`, `Revoke`, `RevokeAll(keep)`, `RevokeAllRename(keep, newUser)`,
`SetEpoch(epoch)`, `List`. `web.New` binds the store to `CredentialEpoch(user, hash)`: a
password rotated outside the dashboard drops every persisted session at the next start
(`R-M1`). Account handlers move the epoch, then revoke everything but the caller.

`AccountStore.Update(user, passwordHash)` rewrites `[web]` in place and returns the
`AuthConfig` now in effect (atomic pointer in the server). `AlertMgr`: `Status()`,
`Recent(n)`, `Test()`, `InstallTemplate()`, `Configure(AlertSettings{Transport, MailTo,
WebhookURL, WebhookFormat})` (`*string` members, nil keeps the value in the file — the basis is the `[alert]` section parsed from the file under `configFileMu`, not the section in effect, and only the set keys are written; the merged
section is validated as a whole) — the template probe is cached 10 min. `DashboardStore`:
`Sensors()`, `SetSensors(ids)`. `TokenStore` (`NewTokenStore(path, logf)`): `Create(name,
scope string, expires time.Time) (secret string, t Token, err)`, `Lookup(secret, ip) (Token,
ok, expired bool)` (expired → not ok, `expired` names the reason for the log line; a hit
touches LastUsed/LastIP), `Revoke(id) bool`, `List() []Token` (expired tokens stay listed
until revoked).
`Bundle`: `Export()`, `Import(b) (restartRequired, error)` with `Errors() []string` on the
error. `LogStore`: `Lines(n)`, `Export(w)`, `Clear()`, `Path()`.

## 10. System inventory (internal/sysinfo)

```go
type Info struct { Host; Machine; CPU; Memory; GPUs []GPU; NPUs []NPU; NICs []NIC; Storage; FanController; Collected, StaticAt int64; Errors []string }
type Options struct { Sysfs, Proc, OSRelease, LSPCI string; Hostname func() (string, error); Fan FanController; Now func() time.Time; CacheTTL time.Duration }
func NewCollector(Options) *Collector; func (*Collector) Collect() Info
```

JSON keys snake_case; slices never null. Every source is read on its own; a failure adds
one `errors` line ("source: reason") and leaves the section empty. Sources: Host
(hostname, `/etc/os-release`, `/proc/sys/kernel/osrelease`; live `/proc/uptime`,
`/proc/loadavg`), Machine (`/sys/class/dmi/id/*`), CPU (`/proc/cpuinfo`, `cpufreq`),
Memory (live `/proc/meminfo`; modules from SMBIOS type 17 in
`/sys/firmware/dmi/tables/DMI`, ECC from type 16, version from `smbios_entry_point`),
PCI (`/sys/bus/pci/devices/*`, names from `lspci -mm -D` with a 5 s timeout, `Options.LSPCI
= "-"` never; without lspci `PCI device vvvv:dddd`), GPUs (`/sys/class/drm/card*` +
class 0x03), NPUs (`/sys/class/accel/*`, amdxdna/intel_vpu/ivpu, `/sys/module/<drv>/version`),
NICs (`/sys/class/net/*` with a `device` link; live operstate/duplex/speed/mtu), Storage
(controller classes nvme/sata/sas/scsi/raid; `/sys/block/*` minus virtual devices; per
disk the **live** `temp_c` from the same hwmon `disk:<dev>` uses, `null` without one, and
`sensor` = `disk:<dev>` when readable), FanController (module link + version). Static
parts cached `CacheTTL` (10 min) under a mutex, disk temperatures re-read on every
`Collect`; the sysfs root follows `N5FANGOV_SYSFS`. No serial numbers. cmd wires
`newSystemCollector(fs, dev)` into `Deps.System`; `n5-fangov system` asks the socket
first and collects locally otherwise.

## 11. Dashboard (internal/web/static)

No framework, no build step; `app.js` ≤ **152 KiB**, `pv.js` and `cv.js` ≤ **24 KiB** each, `mock.js` ≤ **48 KiB**,
`app.css` ≤ **48 KiB** (test `web_test.go`; `index.html` carries the SVG sprite and has no budget),
CSP `script-src 'self'`, no `innerHTML`, no inline handlers. Colours, spacing, radii and
type scale are tokens in one `:root` block (dark; light overrides under
`[data-theme="light"]` and `system`) and a JS constant block (`UI`) after `cssVar`; the
mock's version string is one constant in `mock.js` (`MV`), bumped with the release.

**Mock split:** the mock lives in `mock.js` (served by the static handler as the fourth
file, never referenced by `index.html`). With `?mock=1` `app.js` inserts
`<script src="mock.js">` and boots on its `load` event; `mock.js` publishes one function
`window.n5mock(path, opt) → Promise<{status, body, filename?}>` that `api()` calls
instead of `fetch`. Without the parameter the production page never requests `mock.js`.
Every mock answer is a JSON copy (`ok()`), never the mock's live object — the page sees what
a `fetch` would deliver. The mock implements every endpoint of section 9 including tokens (`n5t_mock…`),
schedules, history tiers (24 h / 7 d synthesised), CSV, webhook status, `disk:*`
sensors and the preset body, and checks curves, stop and min_on with the daemon's rules.
Every channel of the mock state carries `ceiling` (cpu 100, ssd 85, hdd 65) and
`ceiling_hit`; `&ceiling=1` puts the hdd reading above its ceiling (duty 255, mode
`critical`, `ceiling_hit` true, an alert of kind `ceiling` at the head of the recent list).

- **Shell:** one `nav` (sidebar) + one page header + one `main` with one `section
  id="p-<id>"` per page. `PAGES` in `app.js` defines the nine pages in five groups —
  Monitor: `overview`, `health`, `system`; Control: `fans`, `schedules`; Operate: `alerts`, `log`;
  Settings: `settings`; Info: `about` — with their sprite icon; `overview` and `about`
  are anonymous, every other section and nav entry carries `data-auth` / is filtered by
  `visible()`. The sidebar is 220 px: brand row (logo, name and, at its right end, the
  **sidebar toggle** `.tog` — the panel-left icon `i-panel` as a 32 px ghost icon button
  (`--tog`), tooltip *Collapse sidebar · [* / *Expand sidebar · [*, `aria-label`,
  `aria-expanded`, `aria-keyshortcuts="["`), group captions in 11 px caps (`ul`
  labelled by the caption), every entry a `button` in Tab order with
  `aria-current="page"` and an accent bar, the footer with the version only. The toggle
  switches the 56 px icon rail (`toggleNav`: `S.nav`, also the *Navigation* select in
  Settings → Display; the `[` key toggles when the focus is not in a field or a dialog).
  In the rail the brand row holds the logo alone and the toggle stands directly under it
  as the first item, set apart by a `grp-sep` — the trigger never leaves the sidebar.
  700–1099 px force the rail (`RAIL_MQ`): no toggle, an empty slot of its size keeps the
  entries in place across 1100 px, the logo's tooltip reads *Sidebar
  collapses below 1100 px*; the stored preference applies from 1100 px. Below 700 px the sidebar is `display:none`
  and `#bnav` is a fixed bottom bar with Overview · Fans · Alerts · Settings · *More*
  (`BOTTOM`; the rest in the `<dialog class="sheet">` *More* with the group as
  `aria-hidden` tag; anonymous: Overview · More → About); `main` gets `--bottom-h` as
  bottom padding, the sticky action bar sits above the bar.
- **Routing:** `go(id, sec, replace)` switches the section, marks every `[data-page]`,
  writes `#<page>[/<section>]` (`replaceState` at boot and for a fallback, so Back never
  re-triggers), renders the header, runs the page's dispatch entry (every page has one —
  `TestNavHasPages` pins sections, `PAGES` and the dispatch map to each other),
  scrolls to `sec` when given (Settings sections `st-*`, `compat` on About) and, after a
  user-initiated switch (`goUser`: nav, `[data-go]` links, `hashchange`), focuses the
  section or the page heading. A page that needs auth or an unknown hash falls back to
  the Overview. In mock mode the 0.3 parameter `&tab=` is consumed once and maps
  `curves|manual|presets → fans`, `compat → about` (screenshot script). `#skip` focuses
  `main` without routing.
- **Page header:** title from `PAGES` (`document.title` = `<page> · n5-fangov`), profile
  title (verified state in its tooltip); right: first the **full cooling** group `#h-pn`
  (`data-auth`; `pnState` per poll, `pnTick` every second): *Full cooling* `#pn-go`
  (one click, no confirm, `POST /api/panic {"action":"start"}`; tooltip "all fans at
  maximum for 10 min (loud)"; `aria-disabled` with `panic_refused` as tooltip, a click
  then only repeats the reason), while `snap.panic` runs `#pn-on` instead: icon, the time
  left `m:ss` from `until` and the server clock offset, *+10 min* (start again) and
  *Stop*; the header gets `.pn-act` (protection colour). A running → none transition
  while signed in toasts *Full cooling ended* (expiry, Stop here or elsewhere). Toasts of
  an override, assist or preset change made meanwhile end in *— applies after full
  cooling ends* (`pAft`); the override switch then holds the curve's value, not the
  running 255. Phone: icon and time only (`.mx`). Then the status chip (`role="status"`, text
  written only on change; `dry-run` wins over `status`), uptime, version + `beta` badge
  when `prerelease != ""`, the **certificate warning chip** `#h-cert` (`secState`:
  shown only while signed in and the certificate is in fallback, expires in < 30 days,
  is expired, or the listener is plain HTTP off loopback; text `plain HTTP` /
  `certificate fallback` / `certificate expires in N d` / `certificate expired`; click →
  `go('settings', 'st-cert')`), the **driver chip** `#h-drv` (`drvState`, signed in only,
  from `GET /api/driver` every minute: `drv <version>`; class `warn` and text
  `reload pending: <version>` while `pending`, `warn` also while `mode` is not
  `write-enabled`; tooltip module, srcversion, mode, expected; click → `go('health')`; below
  700 px only with class `warn`),
  live indicator (`paused` while `document.hidden`, `err`
  after two failed polls), user name, *Sign in* / *Sign out* (icon + text; hidden with
  `auth = "none"`). Below 1000 px uptime and version hide, below 900 px the chip is
  icon-only (`aria-label` keeps the text), below 700 px `.mx` elements hide (profile,
  button texts). `--hdr-h` (ResizeObserver) feeds the sticky sub-navigation and the
  section scroll margin; `--actbar-h` lifts the toasts above the action bar.
- **Overview:** tiles (`renderCards`, one `.tile` per channel built once and updated in
  place): name, `pwmN · sensor`, `hold` badge with the remaining `min_on`, mode badge,
  temperature 32/700 coloured by share of `min(critical, ceiling)` (`tempClass`; `critOf` takes the
  snapshot's `ceiling` into account; neutral without a config = anonymous), `held …` when `held_temp` differs, a 2 h **sparkline** (canvas
  `role="img"`, the channel's series colour, `--spark-h`; drawn from `hist` regardless
  of the chart range, redrawn on poll, history load, theme change and resize), duty bar
  with target marker (`(85 → 107)` while slewing), rpm (`no tach` for `rpm = -1`, `0
  rpm` in `--crit`). History bar: range switch `2 h · 24 h · 7 d` (`S.range`; 2 h polls
  `since` every 30 s, 24 h / 7 d reload the averaged tier every 60 s; x-axis `HH:MM`,
  `Www HH:MM`, `dd.mm HH:MM`; the raw-tier cap follows `[daemon] interval`), *CSV*
  (`data-auth`, `download('/api/history.csv?minutes=…')`). Charts: temperature, fan
  (RPM autoscaled / duty 0..255), extra sensors as a third chart of the same kind
  (`#extra-card`, hidden until `dash` is non-empty; legend entries with a remove `×`
  → `PUT /api/dashboard`; legend names from the catalogue description); three columns
  from 1500 px. **Event markers** (section 6c) in the temperature and fan charts and the
  preview charts (`opt.ev`): `GET /api/events?minutes=10080` with every history load
  (`evs`; incremental with `since` = newest − 1 s, deduplicated by id; the whole span at
  start, after a sign-in or out and every tenth load; a failure keeps the last list; one
  redraw per poll); groups `EVG` op ● circle `--man` (preset,
  override, assist, reload), prot ▲ triangle `--crit` (alert, critical, ceiling,
  failsafe), sys ■ square `--ok` (start) — colour never alone. `evDraw`: spans (start …
  `-end` per kind + channel; an end without its start begins at the left edge, an open
  span ends at the right one) as bands (`evBand` alpha), point events as a 1 px line
  (`evLine` alpha); every event a symbol, a DOM `span.evm` over the canvas with
  `title` / `aria-label` (`role="img"`), events closer than `evGap` (6 px) merged into one
  with `data-n` and the most severe group's shape. The chart tooltip lists the events
  within 6 px of the pointer (`rg.fmt` time + text). Anonymous events carry no text: a
  neutral label from kind and channel (`evTxt`); sign-out strips the texts at once.
  Filter chips `#ev-chips` (*Operation · Protection · System*, `aria-pressed`) in the
  history bar, stored in `S.ev` (group → boolean, absent = on). Signed in: Sensors card (catalogue grouped CPU / SSD·NVMe / HDD / GPU /
  NIC / EC·board / other by `kind`, id prefix and hwmon name; one `<details class="sg">`
  per group, summary `name · count · max N °C` (the live maximum, updated per poll),
  open by default when the group holds a channel sensor — `parts()` of every `cfg`
  channel — or a charted id (`dash`), a summary click stores the state in `S.sensors`
  (`localStorage`, group name → boolean); rows: description, id, live
  value, *chart* toggle with `aria-pressed`, disabled at `dashboard_sensors_max` with a
  reason; empty state names the Log page), System glance (`data-go="system"`), Recent
  alerts (`data-go="alerts"`; `not delivered: …`). Empty states name the next step.
- **System:** hint line, `live HH:MM · static N ago`, *Refresh*; Host / Machine / CPU /
  Fan controller cards, Memory with the module table, GPU · NPU, Network, Storage
  (controllers; disks with `temp_c` and a sum row), notice for `errors` (`lspci` text
  mapped to the apt hint), 501 → "no system inventory"; polled every 30 s while current
  (also for the Overview glance).
- **Fans:** glossary line + `<details>` *More about duty, critical, stall, stop*;
  `#cv-notice` (`role="alert"`); the channel selector `#ch-sel` (below 700 px, one card
  at a time, `SEL.ch` kept across rebuilds, dirty dot per entry); one `.card.fan` per
  channel (`buildEditors` from `edState`, a copy of the config channels): header `h2`
  name, `pwmN · sensor`, the **preset badge** (`presetsOf`: **every** preset whose
  channel matches `chKey` after `mergePre` — the merge *Apply* would do, a preset
  without hysteresis/min_on keeps the host's —, user presets first in the row order,
  rendered `✓ alternative · n5pro-balanced` with the names one per line in the tooltip;
  `custom` when none matches) and the mode badge. The badge compares the **daemon's**
  channel, not the editor's unsaved values. Left, the
  curve editor: sensor select (a composite id is one option `a,b (max of 2)`, the
  catalogue's single ids with their reading follow), critical, stop (`auto`/empty =
  auto), hysteresis, min_on (`MIN_ON` select, canonical Go form), canvas with drag
  points (`bindCurveDrag`, touch radius 22 px), `crit` line, the **`ceiling` line** (second
  dashed line in `--crit` at reduced opacity, label `ceiling`, from the snapshot's `ceiling`
  of that channel; drawn only when it lies inside the x-range) and `now` marker, the point
  table (re-sorted on `focusout`), *+ add point* (inline row prefilled by `gapPoint`,
  *Add* / *Cancel*), the duty→RPM reference on the N5 Pro (`REF`, filled once the
  profile is known); edited in °C whatever the display unit. Right, **Live & override**
  (`renderLive` on every poll, no editor rebuild): reading → running duty · %, rpm,
  `curve target N · mode` / `held N · mode` + badge, the `role="switch"` *Manual
  override*, slider + number + %, *Set*, the guard note. Switch on = `PUT
  /api/override/{name}` with the snapshot duty (target when duty is `-1`, never 0)
  raised to `minDuty` — the daemon's `hddLike` rule: fixed stop duty or pwm3 on the N5
  Pro → `min_hdd_override` —; off = `DELETE`; *Set* re-PUTs the slider value. The
  switch shows the client flag `lv.on` through a pending window of two daemon intervals
  (`lv.pend`) because the snapshot's `mode` follows a cycle later; `critical`/`stall`
  leave the flag alone, so the override stays switchable off; slider, number and *Set*
  are disabled (not only dimmed) while off, *Set* also below the minimum; `aria-busy`
  during the call, never disabled. Below it, only for a channel whose snapshot carries
  `assist` (0.7.0, operator decision: switch and values only, no editor): a second
  `role="switch"` *Assist* (`PUT /api/assist/{name}`, the same two-interval pending
  window, `lv.asOn`/`lv.asUntil`), the sentence *Raises this fan when other parts get hot
  (amdgpu, nvme:max).* and the value line (0.7.0-rc2) — `now +45 — amdgpu 59.0 °C (full at 58 °C)`
  under a boost (its source), else every source with its threshold: `now +0 — amdgpu
  45.0 °C (starts at 50 °C), nvme:max 43.0 °C (starts at 46 °C)` (thresholds in the display unit), `now +0 (<mode> wins) — …`,
  `off — …`, `unreadable` for a source without a reading; below it *Compare without
  assist* / *Compare with assist* (follows the switch) and *What is this?* (the docs of
  the `repo` from `/api/about`, `06-configuration.md#assist`). The tile shows
  `+N` (`.asb`) after the duty while `assist.boost > 0`. **Preview** (0.7.0, section 6
  "Preview"; the module `pv.js`, loaded on the first open, see 11a): one panel at a time
  (`<template id="t-pv">`, `PV`), opened under a card by *Preview 24 h* (card header, while
  the channel is dirty; recomputed 1 s after an edit), the chart icon of a preset chip (all
  channels) or *Compare without/with assist* (the switch inverted, read live at request
  time); *24 h / 7 d*. The header names the comparison: *Preview hdd: recorded vs. assist
  off*, *… vs. preset "quiet"*, *… vs. unsaved curve*. Per channel a legend that names
  what is drawn (*recorded* `--fg3`, *with the change* in the series colour, *assist boost
  (duty points)* `--man` only when the change carries a boost), a chart of lines only
  (`chart()` option `lines`: no area fill, which read as a share), a table *recorded /
  with the change* with the rows mean duty, P95 / max, ≥ 200, assist active, then the
  channel's `notes[]` and `measured`, and the answer's `note`; *What is this?* links
  `04-dashboard.md#preview`. One request in
  flight (`PV.busy`): a change meanwhile is queued and sent when it returns, an answer
  whose body (draft + span) is no longer the latest is dropped, the chart axis is the
  span the answer was asked for; a channel error or a failed request greys the chart
  (`.pv-off`). Sticky action bar `#actbar`: dirty indicator (also
  `#nav-dirty` on the sidebar entry, the bottom bar and the selector entry), *Revert*
  (`loadEditor`), *Apply to daemon*. Client validation (`validateChannel`, shared with
  the preset editor) before the PUT: `curve_points_min..max` points, integers only,
  temperatures −20..120 ascending, duties 0..255 non-decreasing, critical ≥ last point
  + 1 and ≤ `critical_max`, stop `auto`/empty or `min_hdd_override..255`, hysteresis
  0..`hysteresis_max`, min_on ≤ `min_on_max_s`; errors in the notice (no toast on top).
  A `critical` above the channel's ceiling is **not** an error: the notice carries the
  warning `<name>: critical N above the built-in ceiling M — the ceiling acts first`
  (`configured ceiling M` when the editor's own `ceiling` is the one below critical — the
  wording of `check`; `ceilingWarnings`, shown with the apply result, never blocks). The channel card
  header `pwmN · sensor` carries the tooltip `ceiling M °C (built-in floor below critical)`.
  Apply re-reads the config first (`loadConfig`: `[dashboard]`, `[alert]`,
  `[[schedule]]` may have changed), then `spliceTables(cfgRaw, 'channel', …)` — the rule of
  `config.ReplaceChannels`: a `[[channel]]` block runs from its header to its last key
  line, comments behind it stay, the new tables go where the first block was — with
  `tomlChannel` per channel (`sensor` as an array for a composite, `hysteresis`/`min_on`
  omitted at their defaults) → `PUT /api/config?strict=1`; 202 shows the restart notice,
  warnings outside the channel tables are listed; notice and warnings survive the editor
  reload (`keepNotice`) until *Revert*, the next apply, a page switch or a session
  change. Edits persist across page switches (no dialog), *Sign out* asks, a session
  loss stashes them (`edStash`), `beforeunload` covers a page close. While dirty the
  action bar shows **Save as preset…** (`#cv-saveas`, icon plus, left of *Revert*):
  the preset editor opens with *Start from* = the editor, locked (select disabled, hint
  *from the edited curves*); saving stores the preset and leaves the editor dirty (toast
  *Preset X saved — the editor still has unsaved changes; Apply to daemon writes them*).
  While the page is current, `refreshFans` re-reads config and presets every 30 s
  (`UI.timing.fans`): a changed channel set rebuilds a **clean** editor, a dirty one keeps
  its edits; badges, active set and the presets row always follow the daemon (a preset
  applied from another browser or the CLI shows within 30 s). `loadPresets` skips the
  DOM rebuild when list, details and config are unchanged (`psSig`).
- **Presets** (row under the cards, `loadPresets`: list + every detail cached in `PD`,
  re-read on every load and cleared on sign-out). First line of the card: the **active
  set** `#ps-active` (`activeSets`: every preset whose merge equals the whole running
  config, user presets first — *Active set: alternative — the daemon runs exactly these
  values*, several names joined by ` · `, else *Active set: custom (matches no preset)*;
  filled dot = a match, ring = custom). Rule: a channel can belong to several presets;
  *Apply* switches only channels whose values differ (the daemon's merge leaves a shared
  table byte-identical, `TestPresetApplySharedChannelsByteIdentical`). Then one `.pchip`
  per preset — active dot
  (`chKey(applied(preset, config)) === chKey(config)`), ★ recommended (`description`
  starts with "Recommended" or name `n5pro-balanced`), name, `built-in` badge,
  description, *Apply* (confirm; `active` and disabled while active; `POST …/apply`,
  202 → `#ps-notice`), icon button *Details* (built-in → editor read-only) / *Edit*
  (user preset), *Delete* (user preset, confirm); the hint under the heading reads *Apply
  writes a preset into the daemon · New preset… saves a set without applying it*.
  *New preset…* (icon plus) opens the **preset editor** `<dialog id="preset-ed">`: *Start
  from* (`daemon` = `chList()` — the default —, `editor` = `edState`, `p:<name>`; fixed
  when editing, locked to `editor` from *Save as preset…*), name (client rule `LIM.name`, built-in
  names refused), one `peChannel` block per channel (critical / stop / hysteresis /
  min_on, editable point table with `%`, remove, *add point*), Save = `PUT
  /api/presets/{name}` with the composed channels (nothing applied) — under the old
  name first, then `POST …/rename` when the name changed; a new preset over an existing
  name asks; `peDirty` asks before Escape, backdrop or *Cancel* drop edits (Escape is
  answered by the dialog's own `keydown`, `ask()` answers its own Escape, so one Escape
  never closes both). No description field — user preset files carry none.
- **Schedules:** editor card, one row per entry of `GET /api/schedules` (`scState`) —
  preset select (from `/api/presets`; `— choose —` on a fresh row, a missing name stays
  selectable as `<name> (missing)` and is flagged), *From* / *To* (`<input type=time>`),
  day toggles Mo…Su (`aria-pressed`, updated in place; none = *every day*), fallback row
  (*fallback — outside every window*; *make fallback* disabled while another fallback
  exists / *add window*), ACTIVE, remove; *Add entry* (disabled without a scheduler or
  without presets, hint names the Fans page), *Revert*, *Save* (disabled while clean;
  dirty indicator, leave-page guard `scGuard` from `go`, sign-out and `beforeunload`
  guards). Client validation: preset set, `HH:MM` both on a windowed entry, from ≠ to,
  one fallback, ≤ 16 entries; errors in `#sc-err` (`role="alert"`). Save = fresh raw
  config → `spliceTables(cfgRaw, 'schedule', …)` (as in the curve editor: comments between the
  tables and their place in the file stay) with `tomlSchedule` per entry (`from`/`to` only when windowed, `days` only when not
  every day) → `PUT /api/config?strict=1`; 200 toast, 202 restart notice, 400 the
  server's errors (`TestScheduleEditorKeepsOtherTables`; `spliceTables` runs
  under node against sample TOML, for channels compared with `config.ReplaceChannels`). Status card: active entry, next switch (`<time>` absolute +
  `in …` + preset, `no preset (no fallback)`, `none within 8 days`), last switch (relative,
  absolute on hover) with `ok` or its error in `--crit` (also as a warn notice); both
  absolutes in the host zone + abbreviation (`hostAbs`, the clock's offset `hostOff`; the
  browser zone while `timezone` is unknown); first row **now** = the daemon's
  local clock `HH:MM:SS · <timezone>` (`scTick`, every second while current: browser
  time + `clkOff`, the largest `state.ts − Date.now()` seen — the snapshot `ts` is up
  to one cycle old —, shifted by the offset parsed from `timezone` `"CEST +02:00"`;
  `browser time` before the first snapshot); polled every 60 s
  while current, a dirty editor is never rebuilt. 501 → `unavailable (501)`; no entries
  → the empty state names the next step. Editor and status side by side from 1400 px;
  below 700 px every entry is a stacked block.
- **Alerts:** Delivery card (effective transport, `pve-notify` / `mail(1)` availability
  with the apt hint, webhook URL + format or `no URL configured`, cooldown; *Configure*
  = `data-go="settings" data-sec="st-alerts"`), *Send test alert* (`sendTest`, shared
  with the Settings section; 409 → "already running"), Recent alerts (`alertList`: open
  ones first with *Ack* — `POST /api/alerts/ack {ids:[id]}` —, acknowledged ones folded
  into a `details` *N acknowledged* with `acknowledged by …`; *Acknowledge all* in the card
  header, shown while `open > 0`, sends `{all:true, up_to: recent[0].id}`; the Overview
  card uses the same list without buttons), kinds table with last delivery (empty state
  for no kinds). Every `[data-page="alerts"]` nav button carries `data-n` = `open`, drawn
  by CSS as a count. The transport form lives in Settings.
- **Health:** Checks card (`hlList`: level word coloured ok/warn/fail/skipped, name,
  detail; summary and time in the card header), Kernel gate card, *Driver and daemon*
  `kv` (module + version, srcversion, mode, package builds + *reload pending*, daemon
  started, last restart/failed/emergency/kernel/driver alert). `GET /api/health` on entry
  and every minute while current; a successful load also refreshes the driver chip.
  *Recent events* (`#hl-ev`, `hlEv`): the newest 20 of the loaded events, newest first,
  group glyph + kind in the group colour, age, text.
- **Log:** filter (`n of m match`), auto-scroll, `last N lines · source: file|journal`,
  *Refresh*, *Export*; WARN/ERROR colouring; re-read every 10 s while current. *Clear
  log* is in Settings → Danger zone (`#lg-clear`, disabled with `source = journal`).
- **Settings:** one page, `section.card.st` with `id="st-…"` per block, sub-navigation
  `#subnav` on the left from 900 px (sticky below `--hdr-h`; chips on top below that)
  built from the visible sections, marker from an `IntersectionObserver` (a click pins
  its section for `subLock` ms, the last sections cannot reach the top) and from the
  scroll position on entry; a sub-nav click writes `#settings/<id>` with `replaceState`.
  Sections: *Display* (`s-unit`, `s-interval`, `s-theme`, `s-nav`; hint about the forced
  rail), *Account & sessions* (`signed in as`, *Change password…*, *Change user…*,
  *Sign out other sessions*, the two forms with hidden username fields, sessions table
  with THIS SESSION and `· remembered`), *API tokens* (`#st-tokens`, shown only when
  `sess.via` is `cookie` or `basic`: table name · id · scope · created · expires ·
  last used · last address · *Revoke* (confirm), *Create token…* form — name, scope
  select with one-line explanations, expiry `30 d · 90 d · 1 y · never` with a `warn`
  notice for never —, after creation the secret once in a read-only field with *Copy*
  (clipboard, fallback selects the text) and *Done*), *Certificate* (badge `automatic`
  / `own certificate` / `automatic (fallback)` / `TLS off`; TLS off = one hint;
  otherwise key/value block, SAN chips, fingerprint + copy, notice with the server's
  warnings (`SAN list lacks host …` folded into one HSTS sentence, the fallback
  explanation first), *Download .crt/.cer*, *Regenerate…* with *generate a new key*
  (hidden in file mode and fallback), *Upload own certificate…* with file inputs + PEM
  textareas (64 KiB) and the *install anyway* checkbox after `force_required`, *Back to
  auto* (file mode and fallback), collapsible *How to trust this certificate*), *Alert
  transport* (select incl. `webhook`, unavailable transports disabled and marked;
  `mail_to` for auto/mail, `webhook_url` + `webhook_format` for webhook; *Save* →
  `PUT /api/alerts`; unsaved form edits survive the 60 s refresh (`alDirty`); PVE
  template card hidden without `pve_available`, *Install / Update template* disabled
  with reason; Test card with *Send test alert* and a link to the Alerts page), *Backup*
  (Export/Import bundle — fetch + blob so the credential and the CSP stay; import
  confirm, 1 MiB cap, 202 → `#g-notice`), *Config versions* (0.7.0, `cv.js` on *Show versions*:
  the list, *Diff* under its row — red goes, green comes, redacted —, *Restore* with a
  confirm naming lines, sections and a password change; section 6d), *Danger zone* (*Clear log*, *Regenerate with
  new key* (confirm), *Back to auto* (confirm); the certificate buttons enabled only
  where they apply). Entering the page re-reads account, sessions, tokens, certificate
  and the alert status. Display values persist in `localStorage` key `n5-fangov` as one
  object `{unit, interval, theme, range, nav, sensors}`, whitelisted per key (`sensors`:
  Overview sensor groups the user toggled, group name → boolean).
- **About** (public): name, version, `beta` badge, description, licence, repository,
  author, releases link, *built with* (signed in only; the page is re-read on every
  sign-in / sign-out), credits, the mock hint (mock mode only, lists every flag). The
  **Compatibility** card (`#compat`, `data-auth`): profiles table with ACTIVE and
  verified/untested badges; deep link `#about/compat`.
- **Dialogs** (`<dialog>`, focus trap, Escape): Login (user, password, *Remember me*,
  inline error, the recovery hint *Forgot the password? On the host, as root:
  `n5-fangov passwd`* — root on the box is the only recovery path, by design; after the
  sign-in the focus goes to the page's nav entry that is rendered, else the heading),
  Confirm (`ask(title, text, {ok, danger})` replaces the native dialogs; a second ask
  answers the open one with "no"; danger focuses *Cancel*; Escape handled by the dialog
  itself), the preset editor (above), the phone *More* sheet (initial focus on the
  current page's entry).
- **Auth split** (`applyAuth`): nav entries, bottom bar and every `[data-auth]` element
  are hidden while anonymous; on sign-out the protected content leaves the DOM (tables,
  lists, editors, forms, token secret) and the route falls back to the Overview. Sign-in
  loads config, certificate, dashboard sensors, alerts, system, history and profiles,
  restores a stashed curve (`edStash`) or schedule (`scStash`) state with a notice on
  the page and a toast when another page is current, then routes and polls.
- **Polling** (`schedule`): `/api/state` every `S.interval` s, history per range, alerts
  every 60 s on Overview and Alerts, schedules every 60 s, system every 30 s on Overview
  and System, log every 10 s; nothing while `document.hidden`; a poll called mid-poll
  queues one more round.
- **Connection banner** after two consecutive network / 5xx answers (`tally`; the mock's
  `&down=1` answers status 0); the live dot turns `err`; a 401 on a protected call while
  signed in (`sessionLost`) stashes dirty curve and schedule edits, toasts *Session
  expired — sign in again — curve edits kept — schedule edits kept* and returns to the
  anonymous Overview. **Toasts:** at most 3 visible per region (polite / assertive for
  errors), the oldest is dropped when a fourth arrives.
- **Keyboard / screen readers:** skip link; nav lists labelled by their group caption;
  heading focus after a user page switch; every curve point focusable (`role="slider"`,
  `aria-valuetext`, arrow keys 1 °C / 5 duty, Shift × 5, clamped to the neighbours);
  the switch `role="switch"` + `aria-checked` + `aria-busy`; day, chart, range and
  metric toggles `aria-pressed`; notices `role="alert"`; icon-only controls carry
  `aria-label`, icons next to text are `aria-hidden`; `th scope="col"` everywhere, the
  actions column has a visually hidden header. `prefers-reduced-motion` stops the live
  pulse, the bar and switch transitions and the toast animation.
- **Mock:** `?mock=1` anonymous, `&user=1` signed in, `&auth=none`, `&tls=off|file|soon|fallback`,
  `&tab=<id>` (mapped, see routing), `&syserr=1`, `&reject=1` (strict PUT 400),
  `&restart=1` (PUT /api/config answers 202), `&expire=1` (session dies after 15 s),
  `&schedfail=1` (last schedule switch failed; the first entry names a preset the store
  lacks), `&pwm4=1` (fourth channel `pcie`, pwm 4, no tach), the user preset
  `alternative` that shares cpu and ssd with `n5pro-balanced` (the multi-name badge),
  `&lag=1` (an override
  PUT/DELETE shows in `/api/state` only after two more polls — the daemon's next-cycle
  lag), `&down=1` (state, history and sensors unreachable from 2 s after the boot — the
  connection banner); login `admin`/`admin`; names and addresses are documentation
  values (`n5host`, `192.0.2.x`, `n5.lan`).

### 11a. Redesign decisions and rules (0.4.0)

Decided 2026-09-18 from `docs/design/REDESIGN-CONCEPT.md` and the 0.3.1 release-gate
findings; section 11 describes the result. What the concept lists under *What does not
change* holds: anonymous view, API, mock, CSP, no framework, visibility model, keyboard
and screen-reader behaviour, the backend packages (the only backend change is the
optional body of `PUT /api/presets/{name}`, section 9).

- **Operator decisions (on the prototype screenshots, 2026-09-18):** sidebar, expanded by
  default, collapsible to the icon rail — no top-bar variant; the toggle in the brand row
  (0.4.0 gate G4, not in the footer) in the admin-tool pattern (gate re-test: "must be
  integrated more nicely and be unmistakable"): panel-left icon at the right end of the
  brand row, in the rail the same icon directly under the logo; nothing in the page
  header (operator decision: the trigger stays in the sidebar), `[` as the shortcut; sparklines on the tiles:
  yes; Fans stacked on desktop, a channel selector below 700 px (a breakpoint, not a
  setting); Compatibility folded into About (`#about/compat`) — eight sidebar entries.
- **Page model:** Monitor / Control / Operate / Settings / Info; Curves, Manual and
  Presets become the channel-centric Fans page with an explicit override switch and a
  preset editor; the read-only Schedules card becomes the editable Schedules page; gear
  popover, Account dialog and Certificate dialog become sections of one Settings page
  (Display · Account & sessions · API tokens · Certificate · Alert transport · Backup ·
  Danger zone); the lock button becomes the header's certificate warning chip that is
  shown only while something is wrong.
- **Override switch (gate finding):** switching to Manual holds the duty the channel
  runs at that moment (raised to the HDD minimum), *Set* changes it, Auto is the
  `DELETE`; the client keeps its flag through one daemon cycle because the snapshot lags.
- **Preset editor (gate finding):** *New preset…* composes values (*Start from*
  daemon — the default —, editor or preset) and saves without applying — `PUT
  /api/presets/{name}` with a JSON body, validated with the config's channel rules against
  the running channel set. The hint under the Presets heading names both directions
  (Apply writes into the daemon, New preset… saves without applying; 0.4.0 gate G6).
- **Budgets:** `app.js` ≤ 152 KiB (raised from 128 KiB during 0.4.0 for the badge
  lists, the active set, *Save as preset…* and the toggle pattern, and from 136 KiB for
  0.7.0 for assist, preview, event marks, panic button and config versions — decided
  raises, noted in the CHANGELOG, not silent ones), `pv.js` and `cv.js` ≤ 24 KiB each, `mock.js` ≤ 48 KiB,
  `app.css` ≤ 48 KiB (`web_test.go`); `index.html` has none. Do not raise a limit to make a
  change fit.
- **Modules on demand (0.7.0-rc2, operator decision):** growth beyond the `app.js` budget
  is split off, not budgeted in. A part that only a rare action needs is its own file,
  inserted by `app.js` on first use as `<script src>` (same origin, CSP `script-src
  'self'`, no inline script; `js(src)`, the same path as `mock.js`), then called directly.
  The module is one global factory (`window.n5pv(X)`) that receives what it needs from
  `app.js` (`h`, `api`, `chart`, …) and returns its entry points; `app.js` keeps a stub
  whose calls do nothing before the load. A failed load shows an error in place of the
  panel, the next use retries. Each module is embedded and allow-listed in `web.go` like
  `app.js` (same headers) and has its own budget in `web_test.go`; `index.html` never
  references it. Present: `pv.js` (the curve preview, ≤ 24 KiB) and `cv.js` (the config
  versions card and the Undo toast, ≤ 24 KiB; `app.js` keeps `vsTop` — the newest version id
  read before a write — and `undo`). Next candidates: the rare dialogs.
- **Icons:** one inline SVG sprite at the top of `index.html` (`<svg hidden><symbol
  id="i-…">`), used as `<svg class="ic" aria-hidden="true"><use href="#i-gear"/></svg>`
  or `ico('gear')` in `app.js`; 16 px, `currentColor`, `stroke-width 1.75`. Present:
  gauge, chip, fan, clock, bell, list, gear, info, warn, close, external, chart, plus,
  trash, edit, copy, chev-r, more, user, sign-in, sign-out, check, download,
  refresh, star, panel (the sidebar toggle). Unused symbols are removed (review C18). Icon-only controls carry
  `aria-label`; icons next to text are `aria-hidden`.
- **Navigation state:** the rail preference is the field `nav` (`side` | `rail`) of the
  `n5-fangov` `localStorage` object next to unit, interval, theme and range; the rail
  is forced below 1100 px and the preference never overrides that. Below 700 px the
  bottom bar carries Overview · Fans · Alerts · Settings · More.
- **Tokens added to `:root`:** `--nav-w:220px; --rail-w:56px; --bottom-h:56px; --tog:32px;
  --subnav-w:200px; --spark-h:28px; --fs-20:20px; --fs-32:32px; --z-nav:15;
  --nav-active:color-mix(in srgb, var(--info) var(--tint-bg), transparent); --ic:16px;
  --ic-stroke:1.75` (plus `--ic-sm/--ic-md/--ic-lg`, `--logo`). Light theme overrides
  nothing new except `--info #1a5fb4` for contrast (review D11). `--hdr-h` and
  `--actbar-h` are measured by `app.js`.
- **Routing contract:** `location.hash = '#' + pageId[ + '/' + section]`; every nav entry
  has a page section and a dispatch entry (`TestNavHasPages` replaces
  `TestTabsHaveHandlers`); `&tab=` stays as a mock-only alias for the screenshot script.
- **Acceptance:** every task of `docs/DESIGN-AUDIT.md` §4 in the same
  or fewer clicks (curve change 2, manual set 2 + switch, preset apply 2, password
  change 2 from the Settings page, certificate download 2); contrast table §5 recomputed
  for every new pair (nav text, active entry, sparkline stroke, switch track, day
  toggles, preset dot at 3:1); 375 px pass with the bottom bar; no console messages in
  every mock state; `docs/screenshots/` regenerated for every page (set 01–28, done
  2026-09-18). The contrast and console checks are part of the review rounds C/D and of
  the release gate for 0.4.0.

## 12. Deploy

`deploy/n5-fangov.service`: `Type=notify`, `NotifyAccess=main`, `WatchdogSec=60`,
`Environment=N5FANGOV_UNIT_START=1`, `ExecStartPre=+-/usr/bin/udevadm settle --timeout=10` (udev loads the driver by its DMI alias;
bounded, ignored on failure, delays this unit only; #78), `ExecStartPre=/usr/bin/n5-fangov check --quiet` (only with
`N5FANGOV_UNIT_START=1` or `--unit-start` does `check` send the start alert; `INVOCATION_ID` is set
for every process systemd starts; a variable and not a flag, so a rolled-back older binary still
starts under this unit; `serve` removes it from its environment), `ExecStopPost=/usr/bin/n5-fangov failsafe`,
`Restart=always`, `RestartSec=5`, `StartLimitBurst=5` / `StartLimitIntervalSec=300`,
`OnFailure=n5-fangov-onfailure.service`, `Conflicts=n5-fand.service`,
`After=systemd-modules-load.service`, `TimeoutStopSec=20`, `Nice=-5`. Directories:
`RuntimeDirectory=n5-fangov` (0750, preserved), `LogsDirectory=n5-fangov` (0750),
`StateDirectory=n5-fangov` (0700), `UMask=0077`. Sandbox: `NoNewPrivileges`,
`ProtectSystem=strict` + `ReadWritePaths=-/etc/n5-fangov -/run/n5-fangov -/var/log/n5-fangov
-/var/lib/n5-fangov -/sys/class/hwmon -/sys/devices/platform -/var/spool/postfix/maildrop
-/etc/pve/notification-templates -/var/lib/pve-manager/notifications/queue` (the queue: PVE::Notify
of Proxmox VE 9.3 and later; the pwm files of every supported chip live under
`/sys/devices/platform/<driver>/hwmon/hwmonN` — it5571, nct6775, it87 are platform
drivers; `/sys/class/hwmon` holds the symlinks the daemon opens; everything else under
`/sys` is read-only, which is all the sensors, DMI and disk temperatures need — narrowed
from `-/sys/devices` in 0.3.1), `ProtectHome`, `PrivateTmp`, `PrivateDevices`,
`ProtectKernelTunables=no` (**must stay** — pwm files are kernel tunables),
`ProtectControlGroups`, `RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK`,
`RestrictNamespaces`, `LockPersonality`, `MemoryDenyWriteExecute`, `RestrictRealtime`,
`SystemCallArchitectures=native`, `SystemCallFilter=@system-service`,
`CapabilityBoundingSet=` (empty). Verified on the reference host: the sandbox writes pwm
files, reads the DMI tables, runs `lspci`, writes into pmxcfs. The `mail(1)` path on
non-PVE hosts additionally needs `CAP_DAC_OVERRIDE` (docs/08-https-security.md "Hardening").

**Emergency hook under the sandbox** (section 6): `/etc/n5-fangov/emergency.sh` is
executed directly inside this unit. `deploy/emergency.example.sh` (installed to
`/usr/share/doc/n5-fangov/examples/`, mode 0644, never executed by the package — Debian
policy 12.6 keeps examples out of the doc root) is the template the operator copies with
`install -m 0750 -o root -g root … /etc/n5-fangov/emergency.sh`; it logs the environment
through `logger -t n5-fangov-emergency`, is `set -eu` and lets the last command's status
through (no trailing `exit 0`), and carries a commented `systemctl poweroff` line. What is
known from the unit file: the sandbox allows `AF_UNIX` and `@system-service`, so
`systemctl` can reach PID 1 over `/run/systemd/private` and `logger` the journal socket;
`CapabilityBoundingSet=` is empty, but a poweroff request is carried out by PID 1, not by
the caller, and uid 0 needs no polkit for it; `PrivateDevices` keeps the API pseudo
devices (`/dev/log` is a symlink into `/run/systemd/journal/`); `ProtectHome` hides
`/root` and `/home` (a hook there is `absent`), the hook may write only under
`ReadWritePaths`, and `TimeoutStopSec=20` ends a running hook with the unit. Measured on a
Debian 13 / systemd 257 box with the unit's property set (review of rc1): `/dev/log`
exists, `logger` reaches the journal, `systemctl` answers. The `logger` form **has been
executed on the reference host** from inside the sandbox by the 0.4.1 release-gate
re-test (U4: hook fired after 6 cycles, `logger` reached the journal, exit 0); the
`systemctl poweroff` form has not and stays "to be verified on the host" until an
operator runs it (docs/06-configuration.md).

**Why the hook is a file and not a config value** (review finding S01 of the 0.4.1 rc): a
command string in the config would be writable through `PUT /api/config` and the bundle
import and would run as root inside the sandbox — an admin token or the dashboard
password would be root code execution on the host, and the very instance the ceilings
guard against could disable the fans. The hook is therefore a root-owned file at a fixed
path that **no API path can create or change**. The writes the API can reach are, by
path: `/etc/n5-fangov/config.toml` (config store, atomic rename), `/etc/n5-fangov/presets/
<name>.toml` with `<name>` validated by `config.ValidPresetName` (`[a-z0-9_-]{1,64}`, so no
separator reaches the path), `/etc/n5-fangov/tls/custom-cert.pem` and `custom-key.pem`
(fixed names; `cert_file`/`key_file` are only read), the state directory files
`/var/lib/n5-fangov/{sessions,tokens,alerts,history}.json` and `/etc/pve/notification-
templates/default/n5-fangov-*.hbs` (fixed names, template install). Nothing writes
`/etc/n5-fangov/emergency.sh`, nothing writes into `/usr/local/sbin` or any other place
the ownership rule would accept. `HookStatus` additionally refuses a symbolic link and a
file with a group- or world-writable bit, so a file planted through another service's
hole still does not run unless it is root's and private.

**Tokens backup on removal**: `postrm` (`remove` and `purge` — `apt purge` runs both, and
the state directory goes with `remove`) and `uninstall.sh` copy
`/var/lib/n5-fangov/tokens.json`, when it exists, to
`/var/backups/n5-fangov/tokens.json.<YYYYmmdd-HHMMSS>` (directory and file 0600, root)
and print one line naming the copy before the state directory is removed; the backup is
not tested by the release gate on the host (a purge is not part of the update re-test).

Watchdog: the loop sends `WATCHDOG=1` every cycle; serve pings every 10 s from a ticker
**only while the loop is alive** (`LastCycle()` within 3 × interval); `interval` is capped
at 30 s so two cycles fit into 60 s. `n5-fangov-onfailure` reads
`Result/ExecMainCode/ExecMainStatus`, sleeps 8 s, polls `is-active` up to 25 s while
`activating`; `active` → `restart` alert, still `activating` → "restart in progress" (same
kind), else `failed`; three tries 30 s apart while `n5-fangov alert` exits 1, each with kind and
text for the state of that moment, and one more look after a `restart` report, because systemd
does not start the unit again while it runs (#80); cooldown 30 min via
`/run/n5-fangov/alert.<kind>`, stamped only for the kind that was delivered; a stamp ahead of
the clock counts as none. `failsafe` (ExecStopPost) sets
the safe state without the writer lock when its holder is the daemon that just ended
(`endedDaemonHoldsLock`: holder `serve` and `$MAINPID` names it, or no `$EXIT_CODE` after
`timeout`/`watchdog`). The log file is written through a queue (`logfile.Async`, 1024 lines).

Runtime files: `/run/n5-fangov/n5-fangov.sock` (CLI, root only), `state.json`,
`override.<name>`, `panic.until`, `alert.<kind>`; `/var/lib/n5-fangov/sessions.json`, `tokens.json`,
`alerts.json`, `history.json`, `events.json` (0600; an unwritable state dir is logged once, the daemon
runs without persistence; `.gitignore` and the pre-commit file guard list all five);
`/etc/n5-fangov/{config.toml, presets/, tls/}`; `/var/log/n5-fangov/n5-fangov.log[.N]`.
The settings bundle (`export`/`import`) carries config and presets only — never tokens,
sessions, history or events. The password hash is redacted (`<unchanged>`, restored on import from
the running config); **the bundle carries the webhook URL** as it stands in the config
(with the receiver's key): it is a setting the bundle exists to move between hosts, and the
placeholder mechanism is the password's — treat the file like the config.

Install (`deploy/install.sh`, needs `dist/n5-fangov` or `./n5-fangov`; refuses on a host where the
package is installed, as does `uninstall.sh` — apt maintains those): stops and disables
`n5-fand.service`, installs binary, onfailure script (`/usr/libexec/n5-fangov/`), both
units (`/etc/systemd/system/`), `/etc/n5-fangov/{,presets}`, the log directory, the config
example and the deploy README (`/usr/share/doc/n5-fangov/`), the emergency hook example (`…/examples/`), the PVE templates
(`/usr/share/n5-fangov/pve-notification/` and, when `/etc/pve` exists and pmxcfs is
writable, `/etc/pve/notification-templates/default/`), the apt hook
(`/etc/apt/apt.conf.d/90n5-fangov`), `daemon-reload`, enable; writes no config and starts
nothing. `uninstall.sh [--purge]`: disable, failsafe, remove units/binary/hook/templates/
`/run` and `/var/lib` state; `--purge` also `/etc/n5-fangov` and `/var/log/n5-fangov`. The
`.deb` (`make deb`, no debhelper, no conffile, `DEBIAN/md5sums` for `dpkg -V`) does the
same through `postinst`/`prerm`/`postrm`; `deploy/debian/copyright` (DEP-5) names GPL-2.0
and the MIT text of toml. **Switching from `install.sh` to the package** (release-gate
finding 2026-09-18): `install.sh` puts the units under `/etc/systemd/system/`, the package
under `/lib/systemd/system/`; the `/etc` copy would shadow every later package update and
survives `apt remove`. `postinst` therefore removes `/etc/systemd/system/n5-fangov.service`
and `n5-fangov-onfailure.service` when they are byte-identical to the package's units (and
says so), restarts a running daemon so the packaged binary takes over, and only warns — naming the file — when they differ (an operator's edit is never
deleted; a drop-in under `n5-fangov.service.d/` is untouched either way).

apt hook: `DPkg::Post-Invoke { "if [ -x /usr/bin/n5-fangov ]; then /usr/bin/n5-fangov check
--after-update || true; fi"; };` — the gate requires `updates/dkms/minisforum_n5_it5571.ko`
for every kernel the box can **boot into** (running + `proxmox-boot-tool kernel list`
selection; without the tool: running + newest installed); other installed kernels are
info lines; missing → printed + `kernel` alert; the apt run never fails. `check`
(ExecStartPre) is fatal (exit 1) only when serve itself cannot run: config exists but is
unreadable, no device for the profile, a managed `pwmN`/`pwmN_enable` does not open for
writing (`O_WRONLY` probe, nothing written). Everything else is a `warn` line with exit 0.

Versioning: `internal/version.Version` is the only literal; `make` overrides it with `git
describe` (`-X`). Debian version: leading `v` stripped, `-alpha|-beta|-rc` → `~` (sorts
before the release), every other `-` → `+` (`X.Y.Z~beta.1+3+gabcdef`). `make release`
(clean tag, gh CLI) uploads the static binary and its sha256; `-` in the version marks a
pre-release. **One release, one binary:** the release workflow builds `dist/n5-fangov` once
with `Version=<tag without v>` and packages that file (`make deb-only`, which does not
depend on `build`); the `.deb`'s binary is asserted byte-identical to the uploaded asset
(sha256) before the release is created. The version literal never carries a leading `v` —
`n5-fangov version`, `/api/version`, the `User-Agent` and the alert texts print `0.3.1`;
the dashboard adds the `v` for display.

## 13. Testing

`go vet ./... && go test ./...` must pass in the Docker builder (`tools/remote-go.ps1`,
image `golang:<go.mod version>-alpine`, `CGO_ENABLED=0`). `make test-race` runs
`CGO_ENABLED=1 go test -race -count=1 ./...` in a cgo-capable image
(`tools/remote-go.ps1 -Image golang:<version>-bookworm -Cmd "make test-race"`) — once per
release. Fake sysfs `testdata/sysfs/n5pro` mirrors the reference host with generic names;
the PCI directories and symlinks the sysinfo tests need are created in a temp copy (a
Windows checkout cannot hold them). Controller tests use a fake `Device`
(`fakes_test.go`); the safety rules are pinned in `safety_test.go`. `TestServeSmoke`
starts the real `cmdServe` (dry-run, fake sysfs, TCP + socket, override, SIGTERM).
Frontend: `web_test.go` checks the JS budgets (`app.js`, `pv.js`, `cv.js`, `mock.js`), that `index.html`
does not reference `mock.js`, the page/handler list (`TestNavHasPages`), the CSP and the contrast of the
primary buttons; the mock (`?mock=1`) is the manual test bed. `TestOpenAPICoversRoutes`
pins the route table to the document. `internal/history` is tested with a fake clock
(bucket means, tier cut-offs, save/load round trip, corrupt file); `internal/schedule`
with fixed times (midnight crossing, days, fallback, next switch, DST day). Disk sensors
and the sysinfo temperatures are tested in a temp copy of the fake sysfs with
`block/<dev>/device/hwmon/hwmonN/temp1_input` (plain directories; a Windows checkout cannot
hold the symlinks). No test writes into `testdata/`.

## Review tags

Code comments and test names carry **no** review tags any more (0.3.1). What the review
rounds of v0.1–v0.3.0-beta found and where it was fixed is the legend
[docs/REVIEW-TAGS.md](docs/REVIEW-TAGS.md) (`M1`–`M7`, `H1`–`H4`, `L1`–`L9` per package;
`R-M1`–`R-M3`, `R-L4`–`R-L11`); the comments keep the *reason*, not the tag. The audit
lists are [docs/AUDIT.md](docs/AUDIT.md) and [docs/DESIGN-AUDIT.md](docs/DESIGN-AUDIT.md).
