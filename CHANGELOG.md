# Changelog

All notable changes to n5-fangov. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/);
versions follow [Semantic Versioning](https://semver.org/). The version string of a build is
`n5-fangov version` (source: `internal/version/version.go`); the Debian package maps a
pre-release suffix to `~` (`0.3.0~beta.4`).

Review findings referenced as `M1`…`M7`, `H1`…`H4`, `L1`…`L9` (reviews of v0.1/v0.2) and
`R-M*`/`R-L*` (review of v0.3.0-beta) are the tags of the review rounds; since 0.3.1 they
live in [`docs/REVIEW-TAGS.md`](docs/REVIEW-TAGS.md), not in the code. The audit that
drove the 0.3.1 work is `docs/AUDIT.md` (code) and `docs/DESIGN-AUDIT.md`
(dashboard); the reviews of the 0.4.0 redesign are referenced as `C01`… (code) and
`D01`… (design), the findings of its release gate as `G1`…`G12`, in the 0.4.0 section.

## [0.7.2] — 2026-12-25

Bug fixes; no new functions. **Update if you use preset schedules and edit the config by
hand**: a scheduled switch could overwrite an edit made while the daemon was stopped without
keeping it. The other fixes concern rare cases: a clock that is set back, a password changed
in the moment of a login, alerts that cannot be delivered. Curves, assist and the config
format are unchanged.

### Fixed

- **A hand edit could be lost (BACKLOG #70).** An edit of `config.toml` made while the
  daemon was stopped was noticed at the start but not stored; when a scheduled preset switch
  was the next write, the edited text was gone. It is now kept as a config version.
- **A login could undo a password change (BACKLOG #71).** Only with a password hash in the
  old format (before 0.2): when the password was changed on the command line at the moment of
  a login, the login's upgrade of the hash wrote the old password back. It now looks at the
  file once more right before it writes, and leaves a changed one alone.
- **Clock set back (BACKLOG #73).** After a step back the charts stood still until the old
  time was reached again, or lost the present; the watchdog and the 30-minute cooldown of the
  failure script were computed with the wrong time. The history now stays in order and drops
  what was recorded ahead of the corrected time.
- **Override below 60 on a disk channel (BACKLOG #74).** The limit was checked when the
  override was set, not when a config change gave the channel a fixed stop duty afterwards. Such an override now ends
  with the reload.
- **Kernel check passed an unreadable module (BACKLOG #75).** A driver module that `modinfo`
  cannot read counted as present. For a bootable kernel it is now reported like a missing one.
- **Start before the driver (BACKLOG #78).** The unit was ordered after
  `modules-load.d`, which no longer loads the driver; it now waits for udev, which does, for at most
  10 s (`udevadm settle`). Until now the first start could fail and be repeated 5 s later.
- **Failure alert with an outdated state (BACKLOG #80).** The failure script decided once
  whether the daemon was back and repeated that text for up to three tries. Each try now
  reports the state of its moment, and a daemon that dies again meanwhile is reported as down.
- **Undeliverable alerts filled the list (BACKLOG #81).** Since 0.7.1 they are tried again
  every few minutes, and every try was an entry of its own: within two hours they pushed all others out.
  The tries of one alert are now one entry with their number and the time of the last one
  (`attempts`, `last_ts` in `GET /api/alerts`).
- **Notification queue not writable (BACKLOG #82).** A daemon that was running during the
  upgrade to Proxmox VE 9.3 cannot deliver alerts until it is restarted, and nothing said so
  before the first alert. The journal, the Alerts and Health pages, `check` and `alerts
  status` now do (`problem` in `GET /api/alerts`).
- **`serve --dry-run` next to the daemon (BACKLOG #62).** It wrote into the state and run
  directories of the running daemon: the chart history could be overwritten and the socket
  taken over. It now keeps its state in memory and in a temporary run directory, unless
  `--run-dir` or `--state-dir` name one, does not open the log file, does not switch presets
  by schedule (that rewrote the live config at every start) and has a certificate of its own.
- The `temp` alert names the channel that is critical, not only the temperatures of all.

## [0.7.1] — 2026-12-25

**Update if you run Proxmox VE 9.3 or later.** Its notifications go through a queue
directory that the sandbox of the daemon did not let it write to, so alerts of the running
daemon (sensor, stall, critical temperature, …) could not be delivered. The fans were not
affected. After the update, send a test alert from the *Alerts* page.

Also fixed: saving the chart history and writing the log file no longer hold the regulation
when the disk hangs, the safe state is set even when the ended daemon cannot be killed, and
an alert that could not be delivered silences its kind for 2 minutes instead of 30. Curves, assist and the config format are unchanged.

### Fixed

- **Alerts on Proxmox VE 9.3.** `PVE::Notify` only stores the message in
  `/var/lib/pve-manager/notifications/queue` there and `pve-notify-worker` sends it; the
  directory is now in the unit's `ReadWritePaths`. The directory must exist when the daemon
  starts: after an upgrade to 9.3 restart the daemon (or the host).
- **History and log file held the regulation on a hanging disk (BACKLOG #69).** The chart history was written, with
  an fsync, inside the regulation cycle every 10 minutes, and so was the log file on every
  line. Both now run beside the loop. A save that does not finish is logged once; the last
  save at a stop is given up after 5 s.
- **No safe state after a daemon that cannot be killed (BACKLOG #68).** A process that
  waits for a hanging disk or driver call outlives `SIGKILL` and keeps the writer lock;
  `failsafe` took it for another writer and wrote nothing, so the fans stayed at the last
  duty. It now recognises the ended daemon and sets the safe state. A running `validate` or
  `test` is still left alone. Reading the config there is bounded to 3 s, then the built-in
  safe state applies.
- **A lost alert silenced its kind (BACKLOG #72).** After a failed delivery the cooldown is
  now 2 minutes instead of the full one; the next alert of the kind goes out then, the lost
  one is not sent again (it stays in the journal and in the list). `n5-fangov alert` exits 1 when the delivery
  failed; the failure script of the unit then tries three times and writes no cooldown.

## [0.7.0] — 2026-12-25

New since 0.6.0: **assist** (another hot part raises a fan), a **preview** of a change
against the recorded history, **event markers** in the charts, **full cooling** for ten
minutes at one click, and **config versions** with diff and undo. The regulation without
an `[[assist]]` table is unchanged; existing configs run as they are.

Update from 0.6.0 also for security: an `admin` API token could change the dashboard
sign-in through the config API, and Go 1.26.12 fixes five vulnerabilities of the standard
library that the daemon's code can reach.

The daemon code equals 0.7.0-rc3, which runs on the reference host since 2026-12-24 and
came up by itself after a cold boot into kernel 7.0.14-36 on 2026-12-25 (driver
0.2.1+sr3). The hardware status of the N5 Pro stays `experimental`. The details are in
CHANGELOG.md under 0.7.0-rc1 to 0.7.0-rc3.

### Fixed

- **Dashboard header in two lines.** With the *Full cooling* button the right side of the
  header wrapped on a phone, in narrow windows and, with a certificate warning, at 1280 px.
  The profile title now gives way first, and a phone shows the driver chip only while it is
  yellow. Two lines remain where the parts do not fit: on a phone during full cooling or
  with a warning, and in some windows of 1000 px or less.
- Health page: the gap below the *Checks* card was missing.

### Changed

- **Release workflow:** a tag must name the version in `internal/version/version.go` and
  have its own section here, otherwise nothing is published. A tag set on an older commit
  published old code under the new number, and `v0.7.0` without a section would
  have taken the notes of a release candidate.
- Screenshots regenerated, new: Health, assist, preview, full cooling, config versions.
  `shots.mjs` sets the clock, so two runs show the same values.

## [0.7.0-rc3] — 2026-12-24

rc2 plus the findings of a month on the reference host and of a review of the whole code:
two pages that dropped comments from `config.toml`, a preview that started one hysteresis
step off, a dashboard that stayed off when the daemon started before the network, and the
current Go security release. The regulation is unchanged. Release candidate: 0.7.0 follows with this
code after a short check on the reference host.

### Fixed

- ***Apply to daemon* and saving the schedules deleted comments (BACKLOG #64).** Comments
  between the last key of a `[[channel]]` (`[[schedule]]`) table and the next table were
  dropped, and the tables moved to the end of the file. Both pages now follow the rule of
  the preset switch: comments between the tables and the place in the file stay. A comment
  *inside* a table is still replaced together with the table. A text lost this way is
  still in Settings → *Config versions* while its version is kept.
- **A preset switch deleted all comments when a curve was written over several lines.** The
  lines of the array were taken for table headers; the result did not parse, so the file
  was rewritten from the parsed config. It is now edited in place. Repeated switches also no longer add blank lines between the channel tables.
- **Preview: wrong start value with `hysteresis` (BACKLOG #65).** It started at the first
  recorded temperature instead of the value the daemon was holding, and could stay one
  hysteresis step off over the whole span. It now reads the held value back from the
  recorded duty.
- **No dashboard when the daemon starts before the network.** The web listener was opened
  once. With a fixed address in `[web] listen` a boot could reach the daemon before the
  address was up; the page (and every client of the API) then stayed off until a restart of
  the service. The listener is now retried in the background, at least every 15 s; the
  regulation does not wait for it. The alert `web` goes out after 2 minutes without it.
- **Unsaved edits were lost or saved over an old file when a request failed.** One failed
  refresh of the Schedules page (every 60 s) discarded unsaved entries; *Apply to daemon*
  and *Save* continued with an older text when the current config could not be read. The
  edits now stay and the page says why nothing was written.
- **A write could leave a config that does not parse.** With an inline `web = { … }` table
  the daemon's own keys were added behind it. Such a write is now refused.
- **Preview: the note said "never too little" (BACKLOG #66).** Every point is a mean, so
  a short peak, and an assist boost of a minute or two that it started, can be missing.
  Note and documentation say so.

### Security

- Toolchain pinned to **Go 1.26.12** (`go.mod`): fixes GO-2026-7037, -7039, -7049, -7051
  and -7052 in the standard library, which `govulncheck` reports as reachable in the rc2
  binary (two of them through the certificate upload, which needs an admin sign-in).
- **An `admin` API token could change the dashboard password.** `/api/account` refuses
  tokens, but `PUT /api/config`, the import and the restore of a version did not look at
  `[web]` `auth`, `user` and `password_hash`. A token that changes one of them now gets 403;
  everything else in the file stays open to it.
- A rejected request could write lines of its own into the log (percent-encoded line break in
  the path). The path is now quoted.
- The error text of a failed webhook could contain the receiver's key when the URL in the
  config was not in normal form (`HTTP://…`, a blank in the path).

## [0.7.0-rc2] — 2026-11-22

All six 0.7.0 points: rc1 plus config versions with diff and undo (point 4), preview and
assist explained on the page, the preview and the versions as modules loaded on demand, hover
on the Overview tiles, and a hand-added `[[assist]]` table without a restart (BACKLOG #63).
The regulation is unchanged apart from #63. Release candidate: 0.7.0 follows after the
reference host ran it.

### Added

- **Config versions with diff and undo (0.7.0 point 4).** Before every write of
  `config.toml` the daemon keeps the text it replaces as a version — time, who
  (`user:<name>`, `token:<name>`, `cli`) and why (`editor`, `preset quiet`, `assist hdd
  on`, `account`, `alerts`, `dashboard`, `tls`, `import`, `restore 7`). A change made by
  hand (found at start or before the next write) keeps both texts: the daemon's last one
  (replaced by `external edit`) and the hand-edited one (replaced by the next write).
  Ten are kept, an unchanged text makes none, scheduled preset switches make none unless
  they overwrite a hand edit. Stored in
  `/var/lib/n5-fangov/config-versions/` (0600, directory 0700), never in the settings
  bundle, removed with the state directory. Settings → *Config versions* (the module
  `cv.js`, loaded on first use): list with the sections each change touched, *Diff*
  against the current file (red goes, green comes), *Restore* with a confirm naming the
  change, the restart-only keys and warnings (sign-in off, listener leaving loopback,
  another user, a password reset). *Undo* for 10 s in the toast after a preset apply,
  *Apply to daemon* in the curve editor and the assist switch: those answers name the
  version they stored and the text they wrote; Undo restores exactly that version and
  refuses (409, nothing undone) when the file changed meanwhile. A restore
  is validated like an import (a text that does not parse or carries the password
  placeholder: 400, nothing written), the
  text before becomes a version again, restart-only keys (`web.listen`, `web.auth`, the
  web user and password, `log.*`, the profile) are written and reported as *applies after
  restart*; it is accepted during full cooling. `password_hash` never appears in the API,
  the CLI or a diff (`"<redacted>"`, `"<redacted, changed>"`). Recording a version never
  blocks the config write. API (scope `admin`): `GET /api/config/versions`, `GET
  /api/config/versions/{id}`, `POST /api/config/versions/{id}/restore`; CLI `n5-fangov
  config versions | diff ID | restore ID` (list and diff also without the daemon); event
  `restore` (group Operation); `config restore` asks y/N (`--yes`; refused without it when
  standard input is no terminal) and, like the Settings card, restores only the file its
  summary described (409 otherwise). Diff: a line diff in Go
  with the common head and tail cut and a bounded table (a huge config counts as
  replaced instead of exhausting memory), no new dependency
  ([Dashboard](docs/04-dashboard.md#config-versions), [API](docs/12-api.md#config-versions)).
- **Overview tiles: hover on the sparkline.** Moving the pointer over the 2 h line (a tap
  on a phone) shows a vertical line, a dot on the curve and a tooltip with the nearest
  point of the already loaded history: `Sun 16:16 · 40.0 °C · duty 103 (40 %) · +45
  assist` (the assist part only while it adds). No extra request. The tile's `title`
  "temperature, last 2 h" is gone; the canvas keeps its `aria-label`.
- **`GET /api/state`: `start` and `full` per assist source** (°C, from the config,
  read-only, signed in only like `sources[]`). Additive.
- **"What is this?"** links in the Assist block and the preview, to the sections Assist
  ([Configuration](docs/06-configuration.md#assist)) and Preview
  ([Dashboard](docs/04-dashboard.md#preview)) of the repository named by `/api/about`.

### Changed

- **Assist block on the Fans page:** the sentence *Raises this fan when other parts get
  hot (amdgpu, nvme:max).* and a value line with the sources and their thresholds —
  `now +0 — amdgpu 45.0 °C (starts at 50 °C), nvme:max 43.0 °C (starts at 46 °C)`, under a boost
  `now +45 — amdgpu 59.0 °C (full at 58 °C)` — thresholds in the display unit like the temperatures. The button below names the comparison and
  follows the switch: *Compare without assist* / *Compare with assist* (was *Preview*).
- **Preview:** the header names the comparison (*Preview hdd: recorded vs. assist off*,
  *… vs. preset "quiet"*, *… vs. unsaved curve*); a legend per chart names what is drawn
  (*recorded*, *with the change*, *assist boost (duty points)* — the last only when the
  change carries a boost); the chart draws lines only, no filled areas (new `chart()`
  option, the other charts unchanged); the summary is a table *recorded / with the
  change* with the rows mean duty, P95 / max, ≥ 200 and assist active instead of an arrow
  chain. The wrong hint "assist share as the filled area" is gone.
- **Dashboard modules on demand (DESIGN 11a):** the preview moved out of `app.js` into
  `pv.js` (own budget 24 KiB), which `app.js` inserts on the first preview (same origin,
  CSP-safe, the way `mock.js` is loaded) and calls directly afterwards; a failed load
  shows *Preview unavailable* in place of the panel. The config versions card and the Undo
  toast are the second module, `cv.js` (24 KiB). `app.js` stays at its 152 KiB budget;
  further growth is split the same way instead of raising it.

### Fixed

- **A new `[[assist]]` table added to `config.toml` by hand needed a daemon restart
  (BACKLOG #63).** `n5-fangov assist <ch> on` / `PUT /api/assist/{ch}` wrote `enabled =
  true` and answered HTTP 500 "config written, not applied". The switch now hands all
  `[[assist]]` tables of the file to the daemon (`Controller.ApplyAssists`), checked
  against the running channels: a table added, changed or removed by hand takes effect
  on the next cycle together with the switch; an unchanged table keeps its readers and
  its `min_on` hold, a removed one is dropped. A table that does not fit the running
  channel set (channels edited by hand too) answers 500 and **nothing is applied**: the
  running tables and holds stay, the file keeps the switch, a restart takes it. Tables of
  other channels that do not fit are left out with a log line.

## [0.7.0-rc1] — 2026-11-22

Five of the six 0.7.0 points: the #54 fix, assist, the curve preview, event markers and
full cooling. Config versions with undo follow in a later release candidate. Without an
`[[assist]]` table and without a full-cooling start the regulation behaves as in 0.6.0: the
rules moved into pure functions that the loop and the preview share, the outputs are
unchanged (replay of the reference measurement of 2026-11-16). Release candidate: 0.7.0
follows when all points ran on the reference host.

### Added

- **Assist: raise a channel by the heat of other sources.** A new top-level
  `[[assist]]` table per channel (beside `[[channel]]`, so presets, the curve editor and
  *Apply to daemon* leave it alone) with 1..4 `[[assist.source]]` entries: per source a
  boost from 0 at `start` to `boost` at `full` (°C, at a hysteresis-held reading), the
  channel gets the maximum, held for `min_on` after a rise; target = min(255, curve +
  boost), mode `auto` only — override, critical, ceiling, stall, failsafe and a sensor
  error of the channel win. Default off. An unreadable source adds 0 (log line, no
  alert); an invalid table is dropped with a warning. Switch: the Fans page (a switch
  and one line under *Live & override*, only for a channel with a table), `n5-fangov
  assist <ch> on|off`, `PUT /api/assist/{name}` (scope `control`); it rewrites only the
  `enabled` line and takes effect on the next cycle. Visible in the status line
  (`hdd=40.0C->pwm3=150(auto +45 amdgpu)`), the `assist` column of `status`, `assist{}`
  per channel in `GET /api/state`, `+N` on the Overview tile, one `check` line per table,
  and the history (`assist{}` per point, absent at 0; the source readings in `extra`
  without listing them in `[dashboard] sensors`). The history file format is unchanged:
  a 0.6 file loads, 0.6 ignores the new member. Example with the values of the
  measurement of 16.11.2026 (HDD fans ≈ 150 instead of ≈ 106 under AI load, NVMe 2–3 K
  cooler, idle unchanged) in `config.example.toml`, commented out
  ([Configuration](docs/06-configuration.md#assist)).
- **Curve preview: what a curve, a preset or assist would have done over the recorded
  24 h or 7 d.** `POST /api/preview` (scope `read`, writes nothing, one at a time — 429
  for a second) takes draft channel tables (validated like a preset body), a preset or
  assist switches and returns per channel the recorded duty, the preview target and
  the assist share per point, with mean, P95, max, minutes ≥ 200 and assist minutes
  for both lines. The preview runs the daemon's own rules (curve, hysteresis, min_on,
  assist with its hold, critical, ceiling), extracted into pure functions the loop
  calls too; gaps stay gaps, a draft sensor is read from the recorded extra sensors.
  It shows no feedback (rather too much duty), no ramp and no past overrides — the
  answer says so. With assist on for an HDD channel it carries the effect measured on
  16.11.2026, labelled as measured. CLI: `n5-fangov preview [--preset NAME] [--assist
  CH=on|off]... [--span 24h|7d] [--json]` through the daemon socket
  ([API](docs/12-api.md#preview), [CLI](docs/05-cli.md#preview)). Dashboard:
  *Preview 24 h* in a changed curve editor, *Preview* in each preset's menu and next to
  the Assist switch; a chart under the card (recorded grey, preview in colour, assist
  share as an area), a 24 h / 7 d toggle, the summary and the notes; recomputed 1 s
  after an edit while open ([Dashboard](docs/04-dashboard.md)).
- **Event markers in the charts.** A new event log, `<state dir>/events.json` (0600,
  7 days, at most 2000), records preset switches (dashboard, API, CLI, schedule),
  override set and cleared, the assist switch, every alert — also one the cooldown
  suppressed, once per window —, critical and ceiling entered and left, the write-error
  failsafe and the stop failsafe of `ExecStopPost`, daemon starts and config reloads,
  each once on its edge with the cause (`user:<name>`, `token:<name>`, `schedule`,
  `cli`, `daemon`) and a short text without paths, alert messages or secrets. At start
  the daemon ends the spans of the previous run (an override restored from its run file
  stays open); its own stop ends the critical and ceiling spans. The controller records
  through a non-blocking queue: a slow disk or a failed write never reaches the loop.
  A clock step corrected before the next event drops nothing from the log;
  `serve --dry-run` keeps its events in memory. Daemon and CLI share the file the way
  `alerts.json` does since #54; that mechanism moved into one package both rings use.
  API: `GET /api/events?minutes=&since=` (scope `read`; anonymous callers get time, kind,
  channel and end only). CLI: `n5-fangov events [--since 24h|7d|DURATION] [--kind K]...
  [--json]` (socket, else the file, read-only). Dashboard: markers in the temperature,
  fan and preview charts — a line and a symbol per event, a band per span, colour and
  shape per group (*Operation* ●, *Protection* ▲, *System* ■), events closer than 6 px
  merged with a count, listed in the tooltip; filter chips per group, kept per browser;
  the last 20 on the Health page ([Dashboard](docs/04-dashboard.md#event-markers),
  [Events and alerts](docs/07-alerts.md#events-and-alerts), [API](docs/12-api.md#events),
  [CLI](docs/05-cli.md#events)).
- **Full cooling ("panic button"): every fan at maximum for 10 minutes.** *Full cooling*
  in the dashboard header (signed in, every page, one click), `POST /api/panic`
  `{"action":"start"|"stop"}` (scope `control`, answer `{active, until}`), `n5-fangov
  panic [stop|status]` (socket only). 255 at once without the `step_up` ramp — the
  daemon runs a cycle immediately —, over curve, assist, override, hysteresis and
  `min_on`; critical, the ceiling and a sensor error stay at 255, the write-error
  failsafe stays first. An overlay only: the daemon keeps computing everything
  underneath, so afterwards each channel runs what it would run now (an override set
  before or during it, a preset, schedule or assist change made meanwhile), down with
  `step_down`. Starting again sets 10 minutes from now; starts within 5 s count as one.
  Survives a daemon restart (`/run/n5-fangov/panic.until`), not a reboot. Refused with
  409 and the reason under profile `monitor` or with a read-only driver (the button is
  greyed out). Visible as mode `panic`, `panic {until, by}` in `/api/state`, `(panic)`
  in the status line, a Health line, events `panic`/`panic-end`/`panic-extend`; no
  alert, `/healthz` stays `ok`. The dashboard shows the time left, *+10 min* and *Stop*,
  marks deferred changes (*applies after full cooling ends*) and tells every open
  session when it ends. A Home Assistant `rest_command` example is in the API docs
  ([Dashboard](docs/04-dashboard.md#full-cooling), [API](docs/12-api.md#full-cooling),
  [CLI](docs/05-cli.md#panic), [precedence](docs/06-configuration.md#which-rule-wins)).

### Changed

- **`app.js` budget 136 → 152 KiB** for the 0.7.0 dashboard parts (assist, preview,
  event marks, panic button; config versions still to come), a decided raise
  (operator 2026-11-21). The next growth beyond it splits `app.js` into modules loaded
  on demand instead of raising the limit again.

### Fixed

- **Alerts from command line runs no longer vanish from the list** (#54, since 0.3).
  The apt hook's `check --after-update` and the onfailure unit's `alert` record into
  `alerts.json` through their own ring; the daemon did not read the file again, so its
  next alert or acknowledgement overwrote the record and handed out the same id again
  (measured on the reference host with 0.6.0: CLI alert #10, then the daemon's test
  alert #10, the CLI one gone; both mails were delivered). Every writer now takes an
  flock on `alerts.json.lock` (at most 2 s, then it writes without the lock and logs
  once), reads the file, merges it by id and writes it back; a read of the list
  (`/api/alerts`, the open count, `alerts status`) merges a file changed since. Same
  id with the same time, kind and message is one record and keeps an acknowledgement
  from either side; same id with other content keeps the record of the writing ring
  and renumbers the one from the file after the highest (or drops it when a full list
  holds only newer ones). File format unchanged.

## [0.6.0] — 2026-11-21

Code equals 0.6.0-rc1, which ran on the reference host from 2026-11-02 (driver
0.2.1+sr2, from 2026-11-09 0.2.1+sr3) without a restart or warning; release-gate update
re-test in `docs/RELEASE-GATE.md`. Hardware status of the N5 Pro
stays `experimental`; the embedded hardware-status table is unchanged (driver
`befunde/RESULTS.md`, table sha256 `8a5a63e7…`, the same at `v0.2.1-sr3`).

### Security

- Toolchain pinned to **Go 1.26.11** (`go.mod`): fixes GO-2026-6859, an HTTP/1 server
  crash through a header race in `net/http` `MaxBytesReader`, reachable through the
  dashboard listener. govulncheck on the 0.6.0-rc1 code built with 1.26.10 reported it;
  built with 1.26.11 it reports nothing. No change to the code.

### Changed

- Docs: a test alert is kept under the recent alerts like any other (alerts page said
  it went to the sink directly); kernel driver page names the tested combination with
  driver 0.2.1+sr3.

## [0.6.0-rc1] — 2026-11-02

Operating features on the reference host's wish list (operator 2026-09-28 and 2026-11-02):
acknowledging alerts, `/healthz`, a Health page and the loaded fan driver in the header.
No change to the regulation: curves, slew, critical, stall, ceiling and failsafe behave as
in 0.5.0. Release candidate: the 0.6.0 release follows after the reference host ran it.

### Added

- **Acknowledging alerts.** Every recent alert carries an `id` (arrival order, kept across
  restarts); `POST /api/alerts/ack` (scope `control`) acknowledges by id or, with
  `{"all":true,"up_to":N}`, every open one up to the newest the client has seen, so an
  alert arriving meanwhile stays open. The record keeps `ack_ts` and `ack_by`
  (`user:<name>`, `token:<name>`, `cli`). A new alert is always open. Display only:
  delivery, cooldown and failsafe do not read it. `GET /api/alerts` adds `open`. Alerts
  page: open alerts first with *Ack*, *Acknowledge all*, acknowledged ones folded; the
  Alerts navigation entry counts the open ones. CLI `n5-fangov alerts ack ID...|--all`;
  `alerts status` lists ids and the acknowledgement; without an answering socket `ack`
  writes `alerts.json` only while the unit is inactive. `alerts.json` stays an array of
  records; 0.5.0 reads the new file and ignores the new fields.
- **`GET /healthz`** (public, also with `auth = "basic"`): 200 `ok`/`starting`, 503
  `degraded` (write or sensor error, stall), `failsafe`, `stuck` (no finished cycle within
  three intervals, at the start or later). No readings, versions or channel names.
- **Health page** (`GET /api/health`, scope `read`): the checks of `n5-fangov check` run
  in the daemon (cached 15 s, one build at a time), the kernel gate, the driver, daemon
  start and the last restart/failed/emergency/kernel/driver alert. The unit hides
  `/lib/modules` from the daemon, so `check --after-update` (apt hook) now stores its
  result in `<state dir>/kernel-gate.json` and the page shows that, with its time.
- **Driver chip** in the page header (`GET /api/driver`, scope `read`): the loaded fan
  driver's version; yellow *reload pending* while the loaded module is not the build the
  installed driver package expects (the state between `apt install` and the module
  reload), and while the driver cannot write.

### Changed

- Unit comment: the driver module is loaded by udev through its DMI alias (driver
  package 0.2.1+sr2 dropped its `modules-load.d` file).
- About credits name the driver package `SirRenix/minisforum-n5pro-fan-proxmox` (DKMS
  package with the downstream patches and the test kit) first, `ltdstudio/minisforum-n5-it5571`
  as the upstream it is based on.
- Hardware-status table regenerated from the driver repository's `befunde/RESULTS.md` at
  `v0.2.1-sr2` (table sha256 `8a5a63e7…`): the N5 PRO / F8NAB note says the driver binds
  there read-only from 0.2.1+sr2.

## [0.5.0] — 2026-11-02

0.5.0 is the validation release (operator decision 2026-10-08): the 0.4.3–0.4.6 roadmap
is on hold, feature ideas move to 0.6. Code equals 0.5.0-rc4 (running on the reference host
since 2026-11-01) plus the regenerated hardware-status table (`befunde/RESULTS.md` of the
driver repository, 2026-11-01: maintenance window 2a). Built with Go 1.26.10. Hardware status
of the N5 Pro stays `experimental`.

### Changed

- `validate` is frozen and moves to **n5-ectest**, the test toolset of the driver
  repository (`ectest/`, operator decision 2026-10-10). The shared packages `n5driver`,
  `hwstatus` and the writer lock live there as module `go/n5`. n5-fangov switches to
  that module and drops `validate` (prints "moved to n5-ectest", exit 2) once n5-ectest
  has passed on the reference host; until then `validate` gets no new features beyond
  what a TESTSPEC version requires (0.4 in rc4: it is the second implementation of the D4
  cross-check). `identify` and `test` stay.
- `check` sends its start alert (`driver`/`profile`) only when
  `N5FANGOV_UNIT_START=1` is set, which the unit sets with `Environment=` for its
  `ExecStartPre` (`serve` removes it from its own environment); `--unit-start` does the
  same for a manual run. It no longer keys on `INVOCATION_ID`, which systemd sets for
  every process it starts, other units and their scripts included (audit G6). The unit
  passes no new flag, so a [rollback](docs/09-updates.md#rollback) that puts back only an
  older binary still starts (the older binary ignores the variable). A unit file older
  than this binary starts `check` without the variable: no start alert from `check`, the
  onfailure alert after the start limit stays.
- Hardware status table: `tools/gen-hwstatus.sh` hashes only the table between the
  `hwstatus` markers of `RESULTS.md` (the lines between the marker lines, a trailing CR
  removed, each terminated by LF), not the whole file. The header field is now `source-table-sha256`, `identify --json`
  reports it as `hw_status_table.source_table_sha256`. A text change outside the table no longer
  makes `results.tsv` stale; the driver repository's generator (`go/n5`) uses the same
  definition.

### Added

- `internal/debver`: differential test against `dpkg --compare-versions` (every pair of
  74 real and edge-case versions; skipped where dpkg is missing, runs in the Debian
  build container).

### Fixed

- The N5 Pro HDD channel is no longer described as "EC regulation after the hand-back
  is unproven" (profile notes, `stop=auto` correction note, code comments, presets, the
  example config, the dashboard mock, the docs). Measured 2026-10-17: after `0x2b` the EC
  steps DCR3/DCR4 down from the written value; according to EC firmware 0.14 (derived) it
  regulates to a target speed from an EC table keyed on EC 0x06. Open is whether that follows
  the disk temperature, so the fixed HDD stop duty (140) stays, with that reason.

### Still open, no version

- pwm4 `stop = "auto"` stays as it is (keeps the last written duty, documented in DESIGN §6
  and the configuration page); re-measured only if a use case for pwm4 comes up (operator
  decision 2026-09-18). Measured 2026-09-17 on the reference host: the driver refuses a
  `pwm4` write while `pwm4_enable = 2` (EBUSY); after `enable = 1`, duty 100 and
  `enable = 2` again the EC left 100 in place for 90 s. Whether `auto` on pwm4 should be
  forced to a fixed stop like pwm3 is an open operator decision. The restore of
  `validate`/`test` on pwm4 also writes `pwm4_enable = 2`; 255 results only from driver
  `0.2.1+sr1~rc2` and later (PCIe hand-back at 255, operator decision 2026-10-16), with an
  older driver DCR5 keeps the last test duty. `validate` is frozen, so this stays
  documented, not changed (rc2 review R3).

**Not planned**: MQTT/discovery (REST + token is enough and smaller), a German UI
(audience is GitHub), multi-host management, a frontend framework.

## [0.5.0-rc4] — 2026-10-17

`validate` on TESTSPEC 0.4 (operator approval 2026-10-17, every open point as
recommended), package and test fixes. Not yet run on the reference host.

### Changed

- `validate` implements TESTSPEC **0.4**; `spec_version` in every bundle is `0.4` and
  `spec_deviations` stays empty: the two deviations #27 (a) names for a `validate` frozen
  at 0.3 (G4, settle time) are not needed. `meta.json` → `result_role` states that the
  bundle is the second implementation of the D4 cross-check (§1 rule 4, §9); the tool of
  record is n5-ectest.
  - **G4 (#20 a):** stable over 5 min are EC 0x04, EC 0x06 and HDD (each < 1 °C); Tctl is
    no stability criterion any more (a limit of §4 only), its span is reported. Under 0.3
    G4 failed on the reference host with a Tctl span of 13.5 °C at EC/HDD 0.0 °C
    (maintenance window 1, D1).
  - **Settle time (#21 a):** a DCR sample due less than 10 s (pwm1–pwm3) or 1 s (pwm4)
    after a write is recorded, not judged; T1 lists such samples per step
    (`verdict.json` → `not_judged`); T2 hold-phase samples after the settle time that
    differ from the written value are listed (`hold_deviations`), not judged; a restore is
    read back until the same settle time has passed. `meta.json` → `settle_time_s`.
  - **5-s grid (#11 a):** samples are due at anchor + k·5 s (anchor: the start of the
    phase, the write of a T1 step, the auto command of T2/T3); a read within ±0.5 s is
    judged at its due time (`samples.csv` → `t_s` = due time, `t_iso` = real time), one
    further off and a slot skipped after an overrun are gaps (`events.log`,
    `meta.json` → `grid.gaps`), not judged.
  - **Table-input crossings (#17, #24):** T1 records the table inputs of the other
    channels (EC 0x09, EC 0x05, EC 0x06); another tach that follows is `FAIL` only without
    a crossing (≥ 2 °C beyond a step), with one `INCONCLUSIVE` ("table input of pwmN
    crossed a step"). T2/T3: a sub-run whose own table input crosses a step between the
    write and the end of its log is `INCONCLUSIVE`, every sub-run when it crosses in the
    window of A.
  - **G7 (#7, #12):** board in the driver's write table with the measured `sys_vendor`,
    module loaded and not with `force`; a failed G7 makes the writing tests
    `INCONCLUSIVE` ("not run: gate G7"), G3/G4 `SKIPPED`, nothing written.
  - **G1 (#5):** besides the systemd state, processes of the known regulators by
    `comm`/`argv[0]` (`n5-fangov` only as `serve`), open file descriptors on the driver's
    `pwm*` files, the pwm cache against what the run left there and the writer-lock inode,
    at the gate and at every sample.
  - **G6 (#9):** with the driver's debugfs `ecram` (0.2.1+sr2) the curve tables are read
    and recorded (`meta.json` → `ec_ram_tables`), G6 `PASS`; without it `PARTIAL`. C1 stays
    `INCONCLUSIVE`: decided with f8a mode A (§5.3), `ecram` is no C1 path before the
    byte-compare (#9-C1 a).
  - **Third refusal (#10 a):** `validate` writes `/run/n5-fangov/validate-restore.json`
    before its first write and removes it when every channel is restored; a file still
    there, an open `/run/n5-ectest/restore.json` of n5-ectest, or one that cannot be read
    refuses the next run without a bundle.
  - **Restore after a temperature abort (#13):** in a run that wrote, the channel of the
    sensor that tripped (Tctl → pwm1, NVMe → pwm2, HDD → pwm3) is set to 255 and left
    there; `restore_values` names it. `--restore pwmN=auto|D` (D ≥ 100) overrides the
    configured stop values (§4).
  - **Redaction (#8 a):** every bundle file is redacted before it is hashed: host name →
    `n5host`, DMI serials and UUID, MAC/IPv4/IPv6/mail addresses, user names, `SSH_*`
    values; the rule set is in `meta.json` → `redaction`.
  - **Output directory (#23):** checked before any gate (rc3: before the gates, after G1).
  - T0 includes `sys_vendor`; T4/T5 say they are evaluated by `n5-ectest report` (§5.5).
- postinst: a new install after `apt remove` enables the unit again like a first install;
  only an upgrade keeps the previous enable state (BACKLOG #40, operator 2026-10-17). A
  new `preinst` marks dpkg's `install` case; the maintainer scripts take `DPKG_ROOT` and
  are tested against a temporary root with a stub `systemctl`.
- Hardware-status table regenerated from `befunde/RESULTS.md` of 2026-10-17 (BACKLOG
  #43).

### Added

- `TestStallAlarmChainSimulated`: TESTSPEC 0.4 §5a stall detection (b), the alarm chain
  with a simulated sensor — the real daemon against a fake sysfs tree
  (`N5FANGOV_SYSFS`) with `fan2_input` = 0 must write 255 and deliver the `stall` alert
  through the configured webhook. Not a hardware result (docs/07-alerts.md).

### Fixed

- Data race in `TestHistoryCSV` (`internal/web`): the test set `time.Local` while server
  goroutines ran; the export zone is now injected (BACKLOG #39).
- gofmt of `internal/control/controller.go` and `fakes_test.go` (rc3 left two struct
  blocks unaligned).

## [0.5.0-rc3] — 2026-10-17

Fixes for the findings of rc2 on the reference host (maintenance window 1, 2026-10-17).
No new features.

### Fixed

- `validate` creates `--out` with its parents and checks that it is writable before the
  gates; when it cannot, the run stops there with exit 1 and nothing written. rc2 created
  the bundle directory only after the run, without parents, and lost the bundle
  ("mkdir … no such file or directory", maintenance window 1, D1).
- EC register comparison (`debug_regs=1`) after the EC had time to take the value: the
  register lags behind a write (PCIe within 0.22 s, the HDD channel ramps DCR3 and DCR4 one
  after the other over about 4.6 s, CPU/SSD read 116 instead of 188 right after the write;
  maintenance window 1, C6/E3/Z1/Z2). rc2 read it right after the write and warned
  `EC register deviation` for every channel in the first cycle. The daemon now compares in a
  later cycle, 5 s (pwm3) or 2 s (other channels) after the write, without waiting in the
  write path; the `failsafe` command and `validate`'s restore read the register after all
  writes until it matches or the settle time has passed; `test` compares after each hold.
- postinst: an upgrade keeps the enable state of `n5-fangov.service`; only a fresh install
  enables it. rc2 ran `systemctl enable` on every configure and re-enabled a unit disabled
  for the maintenance window (maintenance window 1, C1).
- onfailure alert: a failed `ExecStartPre` (`check`) is named as such ("start check failed:
  ExecStartPre … (exited with code 1)"); rc2 said "process exited with code 0" because it
  only read `ExecMainStatus` of the main process that never ran (maintenance window 1, C4).

## [0.5.0-rc2] — 2026-10-16

**Validation release, candidate.** The hardware status of a board replaces the
"verified" flag, the false statement about the HDD channel is corrected everywhere, the
N5 Pro driver's state is checked instead of assumed, and two new commands identify the
machine and run the test specification. Not yet tested on the reference host. rc1
(2026-10-09) was not published; rc2 adds the fixes of the code audit of 2026-10-16
(signal handling of `validate`/`test`, register deviation, read-only boards, writer lock,
hardware-status warning).

### Added

- `n5-fangov identify [--json]`: DMI product, board, board version, vendor, BIOS and
  date, EC firmware (`/sys/class/dmi/id/ec_firmware_release`), kernel, taint, boot id,
  uptime, driver version/srcversion/taint/parameters, hwmon attributes, the driver's
  register dump when present, detected profile, hardware status. Read-only.
- `n5-fangov validate <pwmN>`: TESTSPEC 0.3 of the driver repository — gates G1–G6,
  T0, T6, T1 (mapping), T2/T3 (hand-back and settling, H and M sub-runs, 3 runs); C1,
  T4, T5 report `INCONCLUSIVE` with the reason (T4/T5 are run by hand; pwm3 "HDD input
  EC 0x06 below 34 C"). pwm3 is judged on DCR3 and DCR4, a disagreement is reported and
  never PASS; pwm4 T2–T5 are `N/A` (no EC automatic on DCR5), so on pwm4 only T1 is a
  writing test (`pwm4 --tests T2,T3` asks no confirmation and samples no gate window). G4: Tctl span < 5 °C,
  EC system and HDD < 1 °C. Refuses while the daemon runs or is
  (re)starting, while another writer holds the writer lock, when standard input is not a
  terminal, in a remote session (`SSH_*` or an `sshd`/`termproxy`/… ancestor, so also
  through `sudo`) or without a local console in the process chain unless
  `--i-am-at-the-console` is given, and without the typed confirmation. G1 is checked at
  every sample; G4 needs every limit sensor (Tctl, NVMe, HDD). Aborts at the limits of
  TESTSPEC §4 and when a limit sensor stays unreadable; never writes a duty below 100,
  also not when restoring (a stop duty below 100 is restored as 100); restores every
  touched channel on exit, abort, signal and panic before any further output, also with
  a closed stdout pipe. SIGINT, SIGTERM, SIGHUP and SIGQUIT (Ctrl-\) end the run with a
  restore and a bundle; SIGTSTP/SIGTTIN/SIGTTOU (Ctrl-Z) and SIGPIPE are ignored. The same
  signal handling applies to `test`. T2/T3 sub-runs log 1020 s after the auto
  command (15 min plus the 120-s T3 window), so T3 can reach FAIL; a sub-run within 16
  counts of A is `INCONCLUSIVE`. Exit 1 also when a gate kept the writing tests from
  running or a channel could not be restored (printed on stdout and stderr). Writes
  `meta.json` (with `spec_deviations`, `restore_values`, `restore_failed`,
  `limit_sensors`, `session`), `samples.csv`, `events.log`, `verdict.json`,
  `SHA256SUMS`. `--dry-run` runs the procedure against a built-in EC
  model; `--replay` evaluates raw logs of the pre-TESTSPEC script.
- Hardware status `validated` / `tested` / `experimental` / `unknown` per product,
  board, BIOS and EC firmware, from `befunde/RESULTS.md` of the driver repository
  (embedded as `internal/hwstatus/results.tsv`, generated by `tools/gen-hwstatus.sh`).
- `check`: `hardware status` line (warning below `tested`) and `driver` lines for the N5
  Pro (loaded version against the installed package, `force`, `debug_regs`).
- Alert `driver`: on a board the driver writes on (N5 PRO/F8NAA, N5/F8NAA), the driver is
  loaded read-only (pwm nodes hidden) or missing (not installed, not built for this kernel,
  not loaded). Under the unit `check` (`ExecStartPre`)
  sends it, because `serve` never starts then; the 30-min start-alert cooldown is shared.
- Writer lock `/run/n5-fangov/writer.lock`: `serve`, `test` and `validate` write pwm only
  while they hold it; `failsafe` writes nothing while `validate` or `test` holds it. `serve`
  refuses to start only next to a running `validate`/`test`; any other lock error lets it
  start without the lock, with a journal warning and the alert `start`.
- Journal warning `driver read error: <source>: <errno>` for `ETIMEDOUT`, `EAGAIN`,
  `ENODATA`, `ENODEV` on temperature and tach reads, one per source per 5 minutes with
  the count of the suppressed ones; when the errors stop, `driver read recovered` logs
  the count still pending.
- With driver `0.2.1+sr1` and `debug_regs=1` a duty write is also checked against the
  EC duty register (optional; without the register dump nothing changes). In the daemon a
  difference is the journal warning `EC register deviation: <channel>`, at most one per
  channel per 5 minutes, not a write error (no failsafe, no `write` alert, no pause in the
  write path); `validate` records it and reads a differing restore once more after 1 s.
  A read of the register dump is abandoned after 5 s.

### Changed

- `GET /api/state` and `GET /api/profiles` carry `hw_status`; `verified` stays for
  compatibility and is true for `validated` and `tested` only, which need a TESTSPEC
  result of this project (origin `eigen`); the table refuses them for an upstream
  statement or a user report, so N5/F8NAA (validated by the driver author) is
  `experimental`. The reference N5 Pro is `experimental` until its TESTSPEC run, so
  `verified` is now `false` there. `status`,
  `detect`, `setup`, `test`, the start log line and the dashboard (profile tooltip,
  Compatibility card) show the hardware status. `serve` logs a status below `tested` as a
  journal warning only on the first start and when it changed since the last start (record
  `hwstatus.last` in the state directory), otherwise at info level, so a restart adds no
  warning line.
- `profile = "auto"` on a board the driver writes on (N5 PRO/F8NAA, N5/F8NAA, each with
  the DMI `sys_vendor` the driver compares exactly) with the driver loaded but its pwm
  nodes hidden, or without the driver, no longer falls back to `monitor`: `check` fails
  with the reason and alerts `driver`. Boards the driver keeps read-only (N5 Air,
  N5 PRO/F8NAB, another vendor string) run as `monitor` as in 0.4.2. An explicit
  `profile = "monitor"` still runs sensors only.
- Kernel gate (`check --after-update`): compares the `modinfo` version of each kernel's
  module with the version the installed driver package builds; an old build on a
  bootable kernel is an alert like a missing module. The OK line names a version only when
  at least one module version was read and compared.
- The repair hint of the kernel gate and of `check` is `apt install --reinstall
  minisforum-n5-it5571-dkms` (or installing the `.deb`), not `dkms install <version>`.
- Debian package: `Suggests: minisforum-n5-it5571-dkms (>= 0.2.1+sr1~rc1)`; not a
  dependency, other boards never pull it in.
- `n5-fangov test` no longer calls a tach mismatch after 20 s a failed hand-back proof;
  it takes the writer lock (`--force` skips only the daemon check) and counts a unit in
  `activating`/`deactivating` as running.

### Fixed

- The HDD channel of the N5 Pro was described as "the EC does not resume regulation
  after a write" in profile notes, code comments, presets, the example config, the
  dashboard mock, `uninstall.sh` and the docs. After the hand-back the channel leaves
  the written value; whether the EC curve then regulates it is unproven. The fixed HDD
  stop duty stays, with that reason.
- Version comparison follows dpkg (`0.2.1+sr1~rc1` < `0.2.1+sr1` < `0.2.1+sr2~rc1`);
  `0.2.1+sr1` sorted below `0.2.1` before.
- The read-back after a pwm write is documented as what it is on the N5 Pro: the
  driver's cache, not the EC register.
- A held driver package (`dpkg` status `hi`) counts as installed: the hint says
  `reinstall`, not `install`.
- Flags after a positional argument are accepted: `test pwm3 --force` stopped at the
  channel and exited with a usage error. The same applies to `log`, `alerts`, `cert`
  (also `--config` after the subcommand), `export`, `import` and `token create`, as in
  `validate`; `--` ends the flags.

### Security

- Writes only on checked boards: the suggested driver package `0.2.1+sr1~rc1` enables
  PWM writes only on boards in its allowlist (N5 PRO / F8NAA, measured DMI vendor) and
  never on a force-loaded system; n5-fangov reports such a read-only driver instead of
  running silently without regulation.

### Docs

- Kernel driver: installed from the DKMS package `minisforum-n5-it5571-dkms` (release
  asset of the sibling repository): `apt install`, it pulls `dkms` and the header
  meta-package, builds for every kernel with headers, takes over a hand installation.
  Options and autoload live under `/usr/lib/modprobe.d/` and `/usr/lib/modules-load.d/`;
  removal is `apt remove`. The prerequisites no longer list `dkms` and headers
  separately. Tested on the reference host on 2026-09-26 with 0.2.1-1.
- The installers' hint for removing `n5-fand` points to the sibling repository's
  `legacy/uninstall.sh`.
- Kernel driver: hardware status and validation, driver parameters (`experimental_write`
  allowlist, `force` read-only, `debug_regs` validation only), the pwm cache, version
  check of the gate, reinstall instead of `dkms install`. CLI: `identify`, `validate`.
  Alerts: `driver`, read-error warnings. Troubleshooting: read-only driver, old module,
  hardware-status warning, read errors. README: hardware status instead of "tested
  hardware". Release gate: both components, F8a/F8b, rows for 0.5.0.

## [0.4.3] — 2026-11-01

Security release from the 0.4.2 code; only the toolchain changed. 0.5.0 carries the same
pin (`toolchain go1.26.10`).

### Security

- Built with Go 1.26.10 (`toolchain go1.26.10` in `go.mod`). The 0.4.2 binaries were
  built with Go 1.26.8; `govulncheck -mode=binary` reports 13 standard-library
  vulnerabilities fixed in Go 1.26.9/1.26.10 (crypto/tls handshake, crypto/x509 verify,
  net/http header handling and ServeContent, net/textproto, html/template: the paths of the
  dashboard's HTTPS server). `govulncheck` on the 0.4.3 source and binary: no findings.

### Changed

- CI and release run on `ubuntu-24.04` instead of `ubuntu-latest` (now Ubuntu 26), so the
  package is built with the same `dpkg-deb` as before.
- Ships the DKMS documentation listed under 0.5.0-rc2 → Docs (written after 0.4.2).

## [0.4.2] — 2026-09-25

**Operations and polish.** `setup` keeps your settings when it rewrites an existing config
and lists what it keeps; `check` no longer says `all good` over warnings; `curve` shows
the live config without false warnings. Dashboard: the rail no longer jumps at 1100 px,
the Schedules card shows host time, `app.css` is 4 kB smaller. The update re-test in the
release gate is a standing checklist.

### Background

**Release gate.** Update re-test on the reference host on 2026-09-25, package update
over 0.4.1: A1, U1–U6 and Z1–Z3 of `docs/RELEASE-GATE.md` passed — `setup` on a copy of
the live config kept `[alert] webhook_url`, `[dashboard] sensors` and the HDD channel's
hysteresis and `min_on`, `--fresh` kept nothing; `check` over an appended `[web` ended
with `passed with 4 warning(s)` and exit 0; the rail, the Schedules card and the pages
checked in the dashboard by the operator. The rc1 draft went through a code review
(findings `R1`…`R7`, folded in below); R7 — a TOML syntax error quoting an unquoted
`password_hash` — dates back before 0.4.2.

### Changed

- **`setup` keeps your settings.** Run over an existing config, setup writes the
  profile, the profile's channel set and the web settings it asked for, and carries the
  rest over: `[alert]`, `[dashboard]`, `[log]`, `[[schedule]]`, the other `[daemon]`
  keys, `hysteresis` / `min_on` (and `ceiling` with an unchanged sensor) of a channel with
  the same name and pwm, channels on other pwm outputs (same profile), `allowed_hosts`,
  `behind_tls_proxy`, `tls = "file"`. Before the question: one `kept:` line per item and
  one `not carried over:` line per invalid or unknown key of the old file (names only);
  `--fresh` keeps nothing, as does an old file with a syntax error. The 0.4.0 release gate lost the HDD
  hysteresis this way. Contract: DESIGN §3 "Setup over an existing file".
- `n5-fangov check` ends with `check: passed with N warning(s), serve starts — read the
  [warn] lines` when advisory findings are left; `all good` only without any. Exit code
  unchanged (0). 0.4.1 said `all good` over a config with a TOML syntax error, while
  the daemon started on the defaults — web UI on `127.0.0.1` without login.
- `n5-fangov curve` shows `hysteresis`, `min_on` and `ceiling` of a channel where set.

### Fixed

- `n5-fangov curve` printed `warning: web.password_hash: not a 64-char sha256 hex digest
  …` and `web.listen: auth misconfigured — web bound to loopback` for every running
  daemon with a login: it parsed the redacted text of `GET /api/config`. The placeholder
  is replaced by a valid stand-in before parsing; the daemon was never affected.
- A TOML syntax error on an unquoted `password_hash` quoted the hash in the error text —
  in `check`, `setup`, the journal and the dashboard. The quoted excerpts of such an
  error are now `"<redacted>"`; line and key stay.
- Dashboard: between 700 and 1099 px (rail forced) the sidebar showed the text `null`
  where the toggle sits, and the entries jumped by 12 px when the window crossed
  1100 px with `nav: rail`. An empty slot of the toggle's size keeps them in place.
- Schedules status card: *next switch* and the hover of *last switch* are in the host's
  zone with its abbreviation (`… 7:00:00 AM CEST`), like the card's clock; they were in
  the browser's zone. Known limit: the card uses the zone offset of *now*, so a switch
  on the other side of a DST change reads 1 h off until the change has passed.

### Internal

- `app.css` 48.2 → 44.2 kB (budget 48 KiB): two dead selectors, rules a base rule
  already covers, the tinted badges and mode pills on one rule with `--tc`, shorter
  comments. Computed styles identical in 134 views (every page, both themes, three
  widths, dialogs, warning states); hover and focus states are covered by the base
  rules.

### Docs

- Release gate: the update re-test is a standing checklist — rows for every update
  (A1 package update with config backup, Z1–Z3 `check` / `status` / `curve`, journal,
  config diff) around the rows of the release.

- `drivetemp` is a prerequisite for every `drivetemp:max` / `disk:<dev>` channel and
  nothing loads it by default — now in [Prerequisites](docs/01-install.md#prerequisites),
  a *Drive temperatures* section on the [kernel driver page](docs/02-kernel-driver.md#drive-temperatures)
  (`modprobe` + `modules-load.d`), the verify block and the `sensor-error` row in
  troubleshooting. Reported by the first external N5 Pro user: the `hdd` channel sat in
  `sensor-error` at 140 until the module was loaded by hand.

## [0.4.1] — 2026-09-19

**Safety.** Every channel now has a hard temperature ceiling that no configuration can
raise (HDD 65, NVMe/SSD 85, CPU 100 °C): at the ceiling the fan goes to full speed and an
alert is raised, whatever curve, override or `critical` say. Optional emergency hook for a
failed fan — a root-owned script at `/etc/n5-fangov/emergency.sh`, never writable through
the API. `webhook_url` is cleared when you switch the transport away from webhook; `apt
purge` backs up `tokens.json`. Tested on the reference host (update re-test U1–U5).

### Background
**Release gate.** The update re-test U1–U5 (`docs/RELEASE-GATE.md`) passed on the
reference host on 2026-09-19: package update over 0.4.0 (U1), `check` advisory with
`critical = 70` (U2), live `ceiling = 30` on the HDD channel → 255, mode `critical`,
alert `ceiling` within one cycle (U3), emergency hook in the `logger` form fired after 6
cycles from inside the unit's sandbox — `logger` reached the journal, hook exit 0 — (U4),
values reverted (U5). Two findings fixed in the release: the transport log lines were
indistinguishable from the raise line, so every daemon alert appeared twice in the log
since 0.2 — the sink now logs `ALERT[kind] sent via <transport>: …` next to the daemon's
`ALERT[kind]: …`; and gate row U3 named the reload path imprecisely (corrected in the
gate). The `systemctl poweroff` form of the hook and the tokens backup on purge remain
unexercised on the host.

Safety: the guard chain gets a floor that no configuration can raise, an optional
emergency hook for the case where a fan has failed, and two hardening fixes. Contract:
DESIGN §6 "Ceilings and emergency" (cycle order, state, alert texts), §3 (keys), §5
(composite parts), §9 (state fields, `ceiling_min`), §11 (dashboard), §12 (sandbox,
why the hook is a file, tokens backup). Verified in the Docker builder (`gofmt`, `go
vet`, `go test`, `-race` on the controller and cmd); the host re-test is the "Update
re-test" section of `docs/RELEASE-GATE.md`. The rc1 draft went through a code review
before the host re-test; its findings `S01`…`S21` are folded in below (the review named
`emergency_command` — a command string in the config, writable through the API — as
root code execution for an admin token: fixed by design, "Security").

### Added

- **Hard ceilings.** Every channel has a ceiling temperature derived from its sensor
  kind, independent of `critical`: CPU 100 °C (`k10temp`, `coretemp`, `ec:cpu`,
  `hwmon:…cpu…`), SSD 85 °C (`nvme:max`, `disk:<dev>` of kind ssd), HDD 65 °C
  (`drivetemp:max`, `disk:<dev>` of kind hdd), everything else 100 °C. A **composite is
  judged per part** (`sensor.PartCeilings`, `PartsReader`): each part against its own
  kind's ceiling, so `["nvme:max", "disk:sda"]` holds the NVMe to 85 and the HDD to 65
  — the rc1 draft compared the composite's maximum with its lowest ceiling, which put
  an NVMe at 65 °C on 255 (review S02); the channel reports the lowest part ceiling as
  `ceiling`, the alert names the part. `[[channel]] ceiling = N` may only lower it
  (30..built-in, an explicit 0 = built-in without a warning — S10; on a composite every
  part; above → warning + built-in value, strict write → 400). Rule in the cycle after
  critical and before the stall check: a part at/above its ceiling → 255 immediately,
  mode `critical`, whatever curve, override, hysteresis, `min_on` or `critical` say; the
  channel stays there until every part is 3 °C below its ceiling. A sensor that fails
  inside the episode keeps the channel at 255 (mode `sensor-error`) instead of dropping
  it to the safe duty (S07). The ceiling is recomputed whenever the sensor is resolved
  again, so a `disk:<dev>` that appears after start gets its kind without a reload
  (S03). Alert kind `ceiling` on the transition (part, reading, ceiling and the
  configured critical in the text; cooldown as every kind). `n5-fangov check` prints an
  advisory `channel hdd: critical 70 above the built-in ceiling 65 — the ceiling acts
  first` (`configured ceiling 50` when the operator's own ceiling is the lower one —
  S16, the dashboard says the same) when `critical` is above the ceiling and still
  passes. `GET /api/state` channels carry `ceiling` (°C) and `ceiling_hit`; `GET
  /api/version` limits carry `ceiling_min` (30); OpenAPI schemas updated. Controller
  tests: ceiling forces 255 with a higher critical, override ignored at the ceiling,
  recovery hysteresis, 255 through a sensor error, composite per part (NVMe next to an
  HDD, the alert names the part, exit needs every part below), configured ceiling lowers
  but cannot raise, `disk:<dev>` kinds through the resolver and after a late resolve;
  sensor tests for the parts and the per-part ceilings; config tests for the key; web
  tests for the state fields and the strict 400.
- **Emergency hook.** `[daemon] emergency = true` (default `false`) and
  `emergency_cycles = 6` (1..60): when a channel has been in the ceiling state for
  `emergency_cycles` consecutive cycles and the stall detection reports its fan as
  stopped (`stall_cycles` zero readings at a duty it should turn at — never a single
  0 RPM sample, S04), or for 3 × as many cycles regardless of RPM, the daemon runs the
  hook `/etc/n5-fangov/emergency.sh` once per episode — directly, no shell — with
  `N5_CHANNEL`, `N5_SENSOR`, `N5_PART`, `N5_TEMP`, `N5_CEILING`, `N5_RPM`, `N5_CYCLES`
  in the environment, bounded to 60 s (the hook's process group is killed at the
  timeout, S08), the first 4 KiB of output to the log (S09), on its own goroutine;
  alert kind `emergency` with the reason and the exit status; re-armed only after the
  channel has left the ceiling state; with `emergency = false` nothing runs and no alert
  is raised. The hook runs only when the file is root's, executable and neither group-
  nor world-writable (`control.HookStatus`); otherwise one log line per episode and no
  run. `n5-fangov check` prints `emergency hook   /etc/n5-fangov/emergency.sh (ok|absent|refused: …)`.
  `deploy/emergency.example.sh` (installed to `/usr/share/doc/n5-fangov/examples/`,
  S20) is the template (`install -m 0750 -o root -g root … /etc/n5-fangov/emergency.sh`):
  `set -eu`, exits with the status of its last command (S12), logs through `logger -t
  n5-fangov-emergency` and carries a commented `systemctl poweroff` line. Tests: fires
  after N cycles with a stalled fan (not on one sample), after 3 N without, once,
  re-arms after leaving, refused and absent hooks log and do not run, output cap, exit
  status and timeout (incl. a backgrounded child) through the real exec, `HookStatus`
  file rules, `check` line, `emergency = false` does nothing.
- Dashboard: the curve editor draws the ceiling as a second dashed line (`--crit` at
  reduced opacity, label `ceiling`); the channel card's `pwmN · sensor` line names it in
  its tooltip; the Overview tiles and the live block colour by `min(critical, ceiling)`
  and the unit tooltip names both; the mode badge says "ceiling reached" while
  `ceiling_hit`; the Fans notice after *Apply* repeats the "critical above ceiling"
  warning (no block); the glossary sentence. The mock reports the ceilings (cpu 100,
  ssd 85, hdd 65), honours `&ceiling=1` (hdd above its ceiling: 255, mode `critical`,
  alert `ceiling` in the recent list) and validates a `ceiling` key like the daemon.
  `config.example.toml`, the configuration page (new section "Ceilings and the
  emergency action"), the alerts page (guard chain, kinds), the troubleshooting page
  (row "255 although below critical") and the API page document it.

### Changed

- Switching the alert transport to anything but `webhook` clears `webhook_url` in the
  config file and in effect (`PUT /api/alerts`, Settings → Alert transport): a receiver
  key does not linger after the switch. A request that leaves the transport alone keeps
  the URL. There is no `alerts set` CLI; `PUT /api/config` and an import write the text
  they are given.
- `[[channel]] ceiling` travels through the curve editor's *Apply* (no editor field, the
  value is kept as configured) and survives a preset apply (a preset without a ceiling
  keeps the host's, like hysteresis/min_on); `GET /api/config` carries `ceiling`,
  `emergency` and `emergency_cycles`.
- The emergency hook's run closes orphaned pipes 2 s after the kill (`WaitDelay`) and
  kills the hook's whole process group at the timeout, so a script that backgrounds
  something can neither hold the run open nor outlive it.
- `postrm`: a failing `mkdir` of `/var/backups/n5-fangov` no longer aborts the script
  under `set -e` (the copy fails and the WARNING line says so; S11).
- Review leftovers of the rc1 draft: mojibake (double-encoded UTF-8 of the degree sign,
  the dashes and the multiplication sign, written through an ANSI path) in the Fans
  glossary and four documentation pages rewritten as UTF-8, with a test on `index.html`
  (S05); the
  mock clears `webhook_url` when the transport leaves `webhook`, like the daemon (S06);
  DESIGN names the alert text `timeout after 1m0s` as the daemon prints it (S13); the
  `limits` list on the configuration page names `ceiling_min` (S14); the ceiling of a
  reloaded channel is computed outside the hardware lock (S19); the configuration page
  says that the `emergency` alert cannot leave before a poweroff, that the counter runs
  in the hysteresis zone (S18), that the cooldown is per kind (S17) and what the sandbox
  hides from the hook (S21).

### Security

- **The emergency hook is a root-owned file, never an API-writable value.** The rc1
  draft had `[daemon] emergency_command`, a shell command in the config that
  `PUT /api/config` and the bundle import could set and a reload would run as root
  inside the sandbox — review finding S01: an admin token or the dashboard password was
  root code execution on the host, and the very instance the ceilings guard against
  could pin the fans at 0 through the hook. The key is gone (an unknown key now, a
  warning); the daemon runs exactly one file, `/etc/n5-fangov/emergency.sh`, only when
  `[daemon] emergency = true` **and** the file is a regular file (no symlink) owned by
  root, executable and neither group- nor world-writable. No API path writes that file:
  the API reaches `config.toml`, `presets/<validated name>.toml`, the daemon's TLS pair
  under `tls/`, the state directory and the PVE template pair — nothing else (DESIGN
  §12 lists them; the security page says so under "What no token can do").
- `apt remove`/`apt purge` (postrm, both branches — `apt purge` runs `remove` first and
  the state directory goes with it) and `uninstall.sh` back up
  `/var/lib/n5-fangov/tokens.json` to `/var/backups/n5-fangov/tokens.json.<timestamp>`
  (0600, root) and print one line naming the copy before the state directory is removed;
  the updates page says how to put it back. Not exercised on the host by the update
  re-test (no purge there).
- What is known about `systemctl poweroff` from inside the unit's sandbox is written down
  in DESIGN §12 and the configuration page (AF_UNIX and `@system-service` allowed, PID 1
  does the work, empty capability set is not in the way); the **`logger` form was
  executed from inside the sandbox on the reference host** by the update re-test (U4,
  2026-09-19: hook exit 0, journal line present); **the poweroff form has not been run**
  and is to be verified deliberately on a host that may go down.
  Measured by the rc1 review on a Debian 13 / systemd 257 box with the unit's property
  set: `/dev/log` exists, `logger` writes to the journal, `systemctl` reaches PID 1 —
  an indication, not the host proof.

## [0.4.0] — 2026-09-19

**Dashboard redesign — first public release.** Sidebar with eight pages instead of nine
tabs, a Fans page per channel with curve editor, manual override switch and presets, an
editable Schedules page, one Settings page, sparklines, new screenshots. One backend change:
`PUT /api/presets/{name}` takes the preset's values as JSON. Tested on the reference host
(release gate rc1–rc5).

### Background
The dashboard redesign: a sidebar shell with eight pages instead of nine tabs, a
channel-centric Fans page with an explicit override switch and a preset editor, an
editable Schedules page, one Settings page in place of the gear popover and the two
dialogs, SVG icons, sparklines, a new screenshot set — and the one backend change it
needs, the optional body of `PUT /api/presets/{name}`. Concept and decisions:
[`docs/design/REDESIGN-CONCEPT.md`](docs/design/REDESIGN-CONCEPT.md); the running
dashboard is DESIGN §11, the decisions and rules §11a. **The repository is public since
0.4.0** — the first public release; 0.1.0 … 0.3.1 below were private. Verified in the
Docker builder (`go vet`, `go test`) and through the release gate on the reference host
(paragraph at the end of this section).

### Added

- **Shell**: a sidebar (220 px; icon rail 56 px, stored in this browser, forced between
  700 and 1099 px) with the pages in five groups — Monitor: Overview, System; Control:
  Fans, Schedules; Operate: Alerts, Log; Settings; Info: About —, hash routing (`#fans`,
  `#settings/st-cert`, `#about/compat`; Back/Forward follow the hash), a page header with
  title, profile, status chip, uptime, version, a **certificate warning chip** shown only
  while the certificate is in fallback, expires within 30 days, is expired or the
  listener is plain HTTP off loopback (click → Settings → Certificate), live indicator
  and user. Below 700 px a fixed bottom bar (Overview · Fans · Alerts · Settings · *More*
  sheet). Skip link; a user page switch focuses the heading. `TestNavHasPages` pins page
  sections, `PAGES` and the dispatch map to each other.
- **Sidebar toggle — the admin-tool pattern** (GitHub / Linear / VS Code / shadcn): a
  **panel-left icon** (sprite symbol `i-panel`) as a 32 px ghost icon button at the right
  end of the brand row, tooltip *Collapse sidebar · [* / *Expand sidebar · [*,
  `aria-label`, `aria-expanded`, `aria-keyshortcuts="["`; the **`[` key** toggles when the
  focus is not in a field or a dialog. In the icon rail the brand row holds the logo
  alone — the logo expands the sidebar (tooltip, `aria-label`) — and the same icon sits
  directly under it as the first item behind the group separator; the trigger lives in
  the sidebar in both states and nowhere else (operator decision: as in Proxmox, UniFi
  and Portainer). Settings → Display → *Navigation* switches the same state.
- **Overview**: channel tiles with a 2 h **sparkline** each (temperature 32/700, mode and
  hold badges, duty bar with target marker, rpm); the extra-sensors chart as a third
  chart of the same kind (three columns from 1500 px); the **Sensors card as collapsible
  groups** — one `<details>` per group with the summary `EC · board · 7 · max 35.4 °C`
  (name, count, live maximum), every disk under its group; a group opens by default when
  it holds a channel's sensor (composite parts included) or a charted id, a group the
  operator toggles keeps its state in `localStorage` (`n5-fangov.sensors`); empty states
  name the next step.
- **Fans page** (Curves + Manual + Presets): one card per channel — the curve editor on
  the left (sensor, critical, stop, hysteresis, min on, canvas, point table, *+ add
  point* as an inline row, the N5 Pro duty→RPM reference) and **Live & override** on the
  right: reading → running duty, rpm, curve target / held value, and the **Manual
  override switch** (`role="switch"`): on holds the duty the channel runs at that moment
  (`PUT /api/override` with the snapshot duty, raised to the HDD minimum), slider +
  number + *Set* change it, off is the `DELETE`; slider and *Set* are disabled while off;
  the switch keeps the client's state through one daemon cycle and stays switchable off
  under `critical`/`stall`; after *Set* the field and the slider keep the operator's
  value until the snapshot agrees; the HDD minimum follows the daemon's `hddLike` rule
  (fixed stop duty or pwm3 on the N5 Pro). Below 700 px a channel selector shows one
  card at a time.
- **Preset badge per channel lists every match**: the badge names **all** presets whose
  channel values the daemon runs (the merge-aware comparison: what *Apply* would merge —
  a preset without hysteresis/min_on keeps the host's post-processing, names follow the
  config by pwm), `✓ alternative · n5pro-balanced`, user presets first in the row order,
  the names one per line in the tooltip, `custom` when none matches. The Presets card
  opens with the **active set**: *Active set: alternative — the daemon runs exactly
  these values* when every channel matches one preset (several are all named), *Active
  set: custom (matches no preset)* otherwise. The rule is documented on the Dashboard
  page: a channel can belong to several presets; *Apply* switches only channels whose
  values differ. `TestPresetApplySharedChannelsByteIdentical` pins that a shared
  `[[channel]]` table stays byte-identical in the file, `TestOverrideSurvivesReload`
  (internal/control) that a reload — a preset apply, an Apply — leaves a manual override
  in place.
- **Sticky action bar** with the dirty indicator, *Revert*, *Apply to daemon* and — while
  the editor is dirty — **Save as preset…** (icon plus): opens the preset editor with
  *Start from* locked to *the editor (unsaved values)*; saving stores the preset and
  leaves the editor dirty, nothing is applied (toast *Preset X saved — the editor still
  has unsaved changes; Apply to daemon writes them*).
- **Fans page refresh**: while the page is current, config and presets are re-read every
  30 s — a preset applied from another browser, the CLI or the scheduler shows in the
  badges, the active set and the Presets row within that time; a clean editor follows
  the daemon's curves, a dirty one keeps its edits; the row is only rebuilt when
  something changed.
- **Presets row** under the channel cards: chips with active dot, ★ recommended,
  built-in badge, description, *Apply* (confirm), *Details* (built-in, read-only) /
  *Edit*, *Delete*; the hint *Apply writes a preset into the daemon · New preset… saves a
  set without applying it*. **New preset…** (icon plus) opens the **preset editor**
  dialog — *Start from* the daemon's running curves (default), the editor's unsaved
  values or any preset; name; per channel critical / stop / hysteresis / min on and an
  editable point table, validated with the curve editor's rules; *Save* stores exactly
  the values shown and applies nothing; rename in the editor's name field (saved under
  the old name first, then `POST …/rename`); overwrite and discard confirmations.
- **`PUT /api/presets/{name}` with an optional JSON body** `{channels: [{name, pwm,
  sensor, curve, critical, stop?, hysteresis?, min_on?}]}` (≤ 256 KiB; OpenAPI schema
  `PresetSave`): the body is rendered as `[[channel]]` TOML and parsed with the config's
  channel rules — every warning the lenient parser would replace by a default is a
  `400 {error, errors[]}`, a malformed point or trailing data after the object too —,
  the channel set must be the running config's (`name@pwmN`), a built-in name is 409,
  the store without `PresetChannelSaver` 501; an empty body saves the running tables as
  before. Tests `TestPresetSaveBody` and a SaveChannels → Detail → Apply round trip.
- **Schedules page**: the `[[schedule]]` tables as an editor — one row per entry with
  the preset select (a missing name stays selectable as `<name> (missing)` and is
  flagged), *From* / *To* time inputs, seven day toggles (none = every day), fallback row
  with *make fallback* / *add window*, ACTIVE, remove; *Add entry*, *Revert*, *Save*
  (client validation: preset set, both times on a windowed entry, from ≠ to, one
  fallback, ≤ 16; then the `[[schedule]]` tables are spliced into the config the way
  *Apply* splices `[[channel]]` and written with `PUT /api/config?strict=1`; the daemon
  takes them without a restart; `TestScheduleEditorKeepsOtherTables`). Status card
  with the active entry, next switch, last switch with its error, and **`now`** — the
  daemon's clock `HH:MM:SS · <timezone>` ticking every second, derived from the `ts` of
  `/api/state` (browser time plus the measured offset) and the zone of `GET
  /api/schedules`, `browser time` before the first snapshot — so a window can be compared
  against the clock the scheduler uses. Leave-page, sign-out and `beforeunload` guards;
  unsaved schedule edits are stashed on a session loss and restored after the next
  sign-in, like curve edits.
- **Settings page** with a sub-navigation: *Display* (unit, interval, theme,
  navigation), *Account & sessions*, *API tokens*, *Certificate* (incl. *How to trust*),
  *Alert transport* (form, PVE template card, test button), *Backup* (export / import),
  *Danger zone* (clear log, regenerate with new key, back to auto). Deep link
  `#settings/<section>`. The Alerts page keeps delivery status, kinds, recent alerts and
  *Send test alert* and links to the transport section.
- **About** carries the Compatibility card (`#about/compat`, signed in).
- One inline SVG sprite (26 symbols, 16 px, `currentColor`) replaces the ⚙ 🔒 × glyphs
  and the text badges where an icon is clearer; new tokens `--nav-w`, `--rail-w`,
  `--bottom-h`, `--subnav-w`, `--spark-h`, `--fs-20`, `--fs-32`, `--z-nav`,
  `--nav-active`, `--ic`, `--ic-stroke`; inline SVG favicon.
- Mock flags `&lag=1` (an override shows in `/api/state` two polls later — the daemon's
  next-cycle lag) and `&down=1` (state, history and sensors unreachable from 2 s after
  the boot — the connection banner); the mock stores the preset body, checks curves,
  stop and min_on with the daemon's rules, answers 404 for a rename of a missing preset
  and 400 for a manual duty below the HDD minimum; `&schedfail=1` also points the first
  entry at a missing preset; the user preset `alternative` (cpu and ssd from
  `n5pro-balanced`, its own hdd curve) for the shared-channel case; `timezone` in the
  daemon's form (`CEST +02:00`).
- **Scenario matrix of the Fans control logic**: `tools/fans-matrix.mjs` (documented on
  the development page next to `shots.mjs`) drives the mock (`?mock=1&user=1&lag=1`)
  through 18 scenarios — apply built-in / user preset with shared channels, edit →
  Revert / Apply / Save as preset…, New preset… from the daemon, override on → Set → off
  with the lag, override kept across a preset apply and an Apply, the HDD minimum,
  client validation, sign-out and session loss with dirty edits, the 375 px selector,
  delete and rename of the active preset, `&restart=1`, a preset applied elsewhere —
  and prints PASS/FAIL per scenario (all 18 PASS).
- **Certificate walkthrough** (G3): `docs/08-https-security.md` → *Windows walkthrough*
  — the eight dialogs of the import as screenshots (`docs/screenshots/cert-windows-01…08`,
  German Windows 11, English labels in every caption, host names anonymised), listed as
  static assets in the screenshots README.
- Screenshot set `docs/screenshots/01–28` from the new `shots.mjs` (hash routing,
  full-page captures for the pages, viewport clips for dialogs, header crops and
  toasts); the Home Assistant tiles image is `28-home-assistant-tiles.png`.
- Documentation: the dashboard page rewritten for the pages, the preset body on the API
  page, schedules editable on the dashboard or in the file on the configuration page,
  every other page follows the new structure (Settings sections instead of gear, lock,
  Account and Certificate dialogs); release-gate row 6 walks the new pages. HTTPS page
  (G2): the automatic certificate is issued to the **host** (`CN=<host name>,
  O=n5-fangov`, `n5host` on the reference host) — that is the store entry's name, not
  "n5-fangov"; a section *A new certificate with the same name* with the per-OS removal
  of the old entry (Windows `certlm.msc`, Firefox Authorities, macOS Keychain *System*,
  Android *Trusted credentials → User*, Linux `ca-certificates`); the in-app *How to
  trust* text carries the same two facts; troubleshooting rows for a certificate that
  stays untrusted although the store holds an entry named like the host and for "cannot
  find the certificate in the store". Install and update pages (G12): the third closing
  line of the package postinst, `daemon is running (…), restarting it so the new binary
  takes over`, with what the bracket carries. README *Tested hardware* names the measured
  combination of the 0.4.0 gate (kernel 7.0.14-17-pve running, 7.0.12-1-pve fallback,
  PVE 9.2.20 / Debian 13.7, driver 0.2.0, lm-sensors 3.6.2, Go 1.26) and states plainly
  that this is a one-person project whose text and code can contain mistakes despite
  the gate; the kernel-driver page carries the same verified combination.

### Changed

- Budgets: `app.js` ≤ 136 KiB (96 KB in 0.3.1; the pages, the badge lists, the active
  set, *Save as preset…* and the toggle pattern), `mock.js` ≤ 48 KiB (40 KB), `app.css`
  ≤ 48 KiB (`web_test.go`); `index.html` carries the sprite and has no budget.
- Settings in `localStorage` (`n5-fangov`) gain the key `nav` (`side` | `rail`),
  whitelisted like the others.
- The sign-in dialog, Confirm and the preset editor are the only `<dialog>`s besides the
  phone's *More* sheet; the page header no longer carries a lock button — the transport
  and certificate state appear as the warning chip only when something is wrong, the
  full state is Settings → Certificate.
- Saving a preset never stores the daemon's running curves unasked: *New preset…* and
  *Save as preset…* open the preset editor, and *Save* writes what the editor shows.
- The "active" preset and the per-channel preset badge compare against what *Apply*
  would merge, not against the raw preset file; preset details are re-read on every
  load and cleared on sign-out.
- Presets write a fixed stop duty as a TOML integer (`stop = 140`, the form of the
  example config, the built-in presets and the dashboard); only `"auto"` stays quoted
  (`config.Marshal`, `MarshalChannels`, `numericStop`); the parser keeps accepting both
  (`TestMarshalStopNumeric`, the quoted-number cases in `TestStopBounds`). Both preset
  save paths (*New preset…* with the composed channels, the empty-body `PUT` with the
  running tables) and the config writer go through these two functions; a settings
  import stores preset text as exported (G10 — until then a saved preset carried
  `stop = "140"`).
- Light theme `--info` is `#1a5fb4` (contrast of nav text, active entry, primary
  buttons); switch track, day toggles and the preset dot at 3:1; sparkline stroke
  checked per series.
- Log page: *Clear* moved to Settings → Danger zone (disabled with the journal as source).
- Alerts: the transport form and the PVE template card moved to Settings → Alert
  transport; the Alerts page shows delivery status, kinds and recent alerts.
- Toasts are lifted above the sticky action bar (`--actbar-h`); the rpm chart autoscales
  like the temperature chart instead of a 0-based axis.
- Mock: every answer is a JSON copy of the mock's state, as a `fetch` would deliver —
  the page never holds the mock's live objects; version string `0.4.0`.
- `install.sh` closing hint (G1) names the 0.4.0 pages (Overview anonymous; Fans with
  curves, override switch and presets, Schedules, Alerts, Log, Settings) instead of the
  Alerts and Presets tabs, and ends with `run: n5-fangov check && systemctl start
  n5-fangov` when a config already exists (update, reinstall) instead of always
  suggesting `setup`.

### Fixed

- *Apply to daemon* (curves) and *Save* (schedules) rewrote the config from the copy the
  page had read at sign-in: a `[dashboard]`, `[alert]` or `[[schedule]]` change made in
  the meantime — by the other editor, the transport form, the CLI or a second browser —
  was overwritten. Both re-read the file right before the splice, and the dashboard and
  alert `PUT`s refresh the page's copy (review C01).
- The boot and a fallback route pushed a history entry, so Back returned to the page
  that had just redirected (trap); both use `replaceState` (C06).
- Unsaved schedule edits were lost on a session expiry; they are stashed and restored
  like curve edits (C07). Protected content stayed in the DOM after sign-out (hidden
  only); it is cleared (C09).
- Override switch: the snapshot trails a PUT/DELETE by one cycle, so the switch flicked
  back to Auto for one poll; a snapshot duty of `-1` (write failed) would have held 0;
  `critical`/`stall` hid the switch state; the manual block was dimmed but still
  focusable — all fixed (client flag through one cycle, target instead of 0, flag
  untouched by the guards, `disabled` while off, `aria-busy` instead of `disabled`
  during the call).
- Curve validation accepted non-integers (the daemon decodes int64: `45.5` was a 400
  after the round trip) and a critical equal to the last point; integers only, critical
  ≥ last point + 1, empty or case-insensitive `auto` for stop.
- The preset editor saved a renamed preset under the new name first, so a failed rename
  left two files; it saves under the old name, then renames. A new preset silently
  overwrote a user preset of the same name; it asks. Escape in the editor closed the
  editor and the confirm beneath it at once; each dialog answers its own Escape.
- Sign-in / Sign-out buttons had no accessible name at phone width (icon only); the
  settings sub-navigation marked the wrong section when the page was entered scrolled;
  the phone's *More* sheet had no initial focus; the sparkline's range label overlapped
  the line end; the status chip was rewritten on every poll (screen readers announced
  it); table headers lacked `scope`; the actions column of the token table had no
  header; the `.sr` helper widened the phone viewport; the charts stayed empty until
  the second poll; the hidden username fields of the password forms were missing (browser
  password managers).
- `stripChannels` / `stripSchedules` are extracted from `app.js` and run in Go against
  sample TOML (C17), so the "other tables survive the rewrite" rule is a test on both
  editors.

### Removed

- The tab bar and the nine tabs (Overview, Curves, Manual, Presets, Alerts, System, Log,
  Compatibility, About); `TestTabsHaveHandlers`.
- The settings gear popover, the Account dialog and the Certificate dialog (their
  content is the Settings page); the lock button (`🔒 TLS` / `🔓 HTTP`) in the header.
- The Manual tab's *Set* / *Back to auto* pair as the only way into `MANUAL`; the
  read-only Schedules card on the Presets tab.
- Six unused sprite symbols (C18), the chevron symbol `chev-l` (`chev-r` stays for the
  *Details* links) and dead CSS rules.
- The dashboard prototype `docs/design/proto/` (the mock-only shell the operator decided
  on; the concept page keeps the decisions).
- The private-phase download recipe (assets copied from a signed-in client with `scp`)
  from the install page and the release-gate preconditions; the public `curl` path is the
  path.

### Release gate

Checklist [`docs/RELEASE-GATE.md`](docs/RELEASE-GATE.md), operator on the reference
host, documentation only (preconditions — docs split, kernel-driver page, repository
hardening, history rewrite — done 2026-09-16). Rows 1–7, 9 and 10 passed on 0.4.0-rc1
on 2026-09-18; row 8 (reboot) skipped — nothing in the boot chain (unit, DKMS gate,
failsafe, kernel pin) changed since 0.3.1, whose reboot proof stands. Every finding
(`G1`…`G12`) was documentation or dashboard polish except the preset stop format
(G10). rc2 … rc5 (2026-09-19) are the operator's findings on the dashboard — sidebar
toggle placement, unambiguous preset badges, the Fans control paths — each re-tested on
the host; 0.4.0 is rc5 without the suffix. The public `curl` install path is exercised
once after publication.

## [0.3.1] — 2026-09-18

**The 0.3.x feature set.** API tokens with scopes, OpenAPI, webhook alerts, hysteresis and
minimum on-time per channel, composite and per-disk sensors, optional pwm4, schedules,
7-day history with CSV, and the dashboard for all of it. First release that went through
the manual release gate on the reference host (all ten rows, including the reboot proof).

### Background
The 0.3.x feature set as a release: API tokens, OpenAPI, webhook alerts, curve
post-processing, composite and per-disk sensors, pwm4, schedules, tiered history with CSV,
the dashboard for all of it, the maintenance debt from the audit, and the findings of the
review rounds and of the release gate. **Release gate** (`docs/RELEASE-GATE.md`, operator on
the reference host, documentation only): all ten rows passed on 0.3.1-rc1 on 2026-09-18
(including the reboot proof), the documentation and packaging findings were fixed in rc2
(rows 3, 4, 6 and 10 re-run) and rc3 (row 5 re-run); 0.3.1 is rc3 without the suffix.
Verified in the Docker builder (`go vet`, `go test`, `-race`).

### Added

- **API tokens** for scripts, Home Assistant and agents: `Authorization: Bearer n5t_…`
  next to the session cookie and Basic auth. A token has a name (unique,
  `^[A-Za-z0-9][A-Za-z0-9 ._-]{0,31}$`), a cumulative **scope** — `read` (state, history,
  system, sensors, profiles, presets, alerts, dashboard, tls info), `control` (read +
  overrides, preset apply, dashboard sensors), `admin` (everything the dashboard can do) —
  and an optional expiry (default 90 days, `0` = never with a warning). Stored like the
  sessions: `sha256(secret) → {id, name, scope, created, expires, last_used, last_ip}` in
  `/var/lib/n5-fangov/tokens.json` (0600, atomic, cap 50); last use and address refreshed
  at most once a minute; a password change or "sign out other sessions" leaves tokens
  valid, revocation is explicit. Endpoints `GET/POST /api/tokens`, `DELETE
  /api/tokens/{id}` and the CLI `n5-fangov token create NAME [--scope S] [--ttl DAYS] |
  list | revoke ID` (over the socket; the secret alone on stdout). Rules: a token never
  reaches `/api/tokens*`, `/api/account/*`, `/api/login`, `/api/logout` (403, so a leaked
  admin token cannot mint tokens or change the password); out of scope → 403 with
  `scope` and `required`; a bearer caller needs no CSRF header (cookie and Basic callers
  still do); a rejected token is counted and logged like a wrong password
  (`web: bearer token rejected from <ip>: unknown|expired`) without touching the PBKDF2
  semaphore; 20 req/s sustained, burst 40 per token (429 `token rate limit`); with
  `auth = "none"` a Bearer header is ignored. `GET /api/session` reports `via: "bearer"`,
  `scope`, `token_id` and the token name as `user`.
- **OpenAPI** `GET /api/openapi.json` (public, `Cache-Control: no-store`, ETag = sha256 of
  the body, 304 on `If-None-Match`): an OpenAPI 3.1 document rendered once at start from
  the route table in `internal/web/openapi.go` — the only place a route is declared;
  `routes()` registers from it and the guard takes visibility and scope from it.
  Security schemes `bearer`/`basic`/`cookie`, per operation summary, parameters,
  request body schema, responses (error codes reference `Error`), `x-class`, `x-scope`;
  component schemas `Error, State, Channel, HistoryPoint, Override, Version, Session,
  Token, TokenCreate, TokenCreated, Alerts, AlertsUpdate, Schedules, Dashboard`.
  `TestOpenAPICoversRoutes` pins the table to the document in both directions.
- **Webhook alert transport** `[alert] transport = "webhook"` with `webhook_url` (absolute
  http/https, host, no userinfo, ≤ 2048; without a valid URL the transport falls back to
  `auto` with a warning) and `webhook_format = "json" | "text"`: one POST per alert,
  `User-Agent: n5-fangov/<version>`, headers `X-N5-Fangov-Kind` and `Title`, JSON body
  `{type, kind, severity, hostname, title, message, ts}` (Gotify, Home Assistant) or the
  bare message as `text/plain` (ntfy); 30 s bound, redirects not followed, 2xx = delivered,
  anything else the delivery error `webhook: …`. Never chosen by `auto`. `PUT /api/alerts`
  takes `webhook_url` and `webhook_format` (omitted keys keep their value), `GET
  /api/alerts` carries the full URL for the operator's cookie, Basic and socket callers
  (redacted for a token caller); log lines, `check` and `n5-fangov alerts status` show it
  as scheme, host and first path segment only.
- **Hysteresis and minimum on-time per channel** (`[[channel]] hysteresis = 0..10`,
  `min_on = "0s".."1h"`, both off by default): the curve is evaluated at a held temperature
  that follows the reading only on a move of `hysteresis` degrees or more, and a rise of
  the curve target is held for `min_on` (a further rise above the held value restarts the
  timer). Only the curve output is touched — override, critical (judged on the raw
  reading), stall, failsafe, slew and the safe duty are unchanged and the safety tests pin
  that. Both keys reload live; a reduced `min_on` shortens a running hold. The snapshot
  carries `held_temp` (when it differs from `temp`) and `hold_until` (unix time) per
  channel; `GET /api/version` `limits` gains `hysteresis_max` and `min_on_max_s`; preset
  details and `GET /api/config` carry the two keys per channel.
- **Several sensors per channel**: `sensor = ["drivetemp:max", "ec:hdd"]` (1..4 ids, also
  accepted as `"a,b"`) regulates on the maximum of the parts; a part whose device is absent
  is skipped as long as one resolves (picked up at the next re-resolve). The stored id is
  the comma-joined form; a composite that contains `drivetemp:max` defaults to `stop = 140`
  like the plain id.
- **Per-disk sensors** `disk:<dev>` (`disk:sda`, `disk:nvme0n1`): the temperature of one
  block device from its hwmon (`/sys/block/<dev>/device/hwmon/hwmonN` for SATA/SAS,
  `/sys/block/<dev>/device/hwmonN` for NVMe). `GET /api/sensors` lists one per disk with
  the model, the hwmon name and `kind` (`ssd`/`hdd`); `GET /api/system` reports the live
  `temp_c` (null without a sensor) and the matching `sensor` id per disk, re-read on every
  call. The dashboard groups them by `kind`; the System tab shows the column.
- **pwm4** on the N5 Pro (PCIe header, no tachometer) as an optional fourth channel: a
  `[[channel]] pwm = 4` is managed as configured (`rpm = -1`, never in the stall check,
  `stop = "auto"` hands it back to the EC); `SanitizeChannels` neither adds nor corrects it
  and a built-in preset keeps it (see the merge rule below). `test`, `detect` and `check`
  treat it as a channel without tach.
- **Schedules**: `[[schedule]] preset = "n5pro-quiet" from = "22:00" to = "07:00"
  days = ["fri", "sat"]` switches presets by local time; an entry without `from`/`to` is
  the fallback outside every window (at most 16 entries, one fallback, invalid entries
  dropped with a warning). The scheduler (`cmd/n5-fangov/scheduler.go`, `internal/schedule`)
  evaluates every 30 s and once after READY, applies the preset on transitions only (a
  manual apply or curve edit inside a window stands until the next switch) through the same
  merge-by-pwm apply the API uses, and raises the new `schedule` alert (cooled 30 min) when a
  switch fails — the previous curves stay, the retry happens at the next transition. Every
  reload (config PUT, import, preset apply) hands the list to the scheduler. New endpoint
  `GET /api/schedules` (`{entries, active, next, last, timezone}`), `GET /api/config` carries
  `schedule[]`. The Presets tab shows the Schedules card (below).
- **Longer history**: the chart history is a tiered store (`internal/history`):
  raw points for 2 h, 1-minute means for 24 h, 5-minute means for 7 days, persisted to
  `/var/lib/n5-fangov/history.json` (0600, every 10 min and on stop; an unwritable state dir
  keeps it in memory) and reloaded at start. `GET /api/history?minutes=N` accepts up to 10080
  and answers from the tier that matches the span; `GET /api/history.csv?minutes=N`
  (protected) exports it as CSV (`ts,time,<ch>_temp,<ch>_duty,<ch>_rpm,…,<extra id>…`,
  `time` RFC 3339 local). The Overview has the range selector and the CSV button (below).

- Dashboard, Overview: a **range selector** `2 h · 24 h · 7 d` for the temperature, fan and
  extra-sensor charts (persisted in `localStorage`; 2 h keeps the incremental `since`
  poll every 30 s, 24 h and 7 d reload the averaged tier every 60 s; grid and axis labels
  per range — `HH:MM`, `Www HH:MM`, `dd.mm HH:MM` — aligned to local time) and a **CSV**
  button (`GET /api/history.csv?minutes=…`, signed in). Channel cards show the
  hysteresis-held temperature (`held …`) and a `hold` badge with the remaining `min_on`
  time; a channel without tachometer reads `no tach`. The Sensors card groups `disk:*`
  ids into SSD · NVMe or HDD by the catalogue's `kind`.
- Dashboard, Curves: **hysteresis** (0..`hysteresis_max`) and **min on** (`off · 30 s · 1 min
  · 2 min · 5 min · 10 min · 30 min · 1 h`, Go duration strings both ways) next to
  critical/stop; a composite sensor is one option `a,b (max of 2)`; the written
  `[[channel]]` tables carry `sensor = ["a", "b"]`, `hysteresis` and `min_on` (omitted at
  their defaults); client validation covers hysteresis. **Keyboard**: every curve point is
  focusable (`role="slider"`, value text) and moves with the arrow keys by 1 °C / 5 duty,
  Shift × 5. Preset details list hysteresis and min on.
- Dashboard, Presets: a read-only **Schedules card** (`GET /api/schedules`, polled every
  60 s while the tab is current): preset, window or *fallback*, days, ACTIVE, next switch
  (relative, absolute on hover), last switch with a failed one as warn notice, timezone,
  the hint that `[[schedule]]` is edited in the config; 501 → `schedules: unavailable`.
- Dashboard, Alerts: transport **webhook** with URL (required) and format (`json` / `text`);
  `mail_to` is shown for auto/mail only; the status lists the configured webhook URL.
- Dashboard, System: the storage table has a **temperature** column (`temp_c`, unit aware,
  `—` without a sensor).
- Dashboard, Account dialog: **API tokens** section (cookie/basic sessions only): table
  name · scope · created · expires · last used · last address, *Revoke* with confirm,
  *Create token…* with scope explanations and expiry `30 d · 90 d · 1 y · never`
  (`ttl_days` 30/90/365/0, warn notice for never); the secret appears once in a read-only
  field with *Copy* (clipboard, fallback selects the text).
- Mock flags `&schedfail=1` (last schedule switch failed) and `&pwm4=1` (fourth channel
  `pcie` without tachometer); the mock implements tokens, schedules, history tiers with a
  day/night shape, CSV, webhook alerts, `openapi.json`, `disk:*` sensors with `kind`,
  storage `temp_c`, `hysteresis`/`min_on` and the new `/api/version` limits.
- Documentation for the 0.3.x features: new page [`docs/12-api.md`](docs/12-api.md)
  (authentication and tokens, scopes, OpenAPI, endpoint overview, history/CSV, the
  Home Assistant recipe with the YAML in `docs/openapi/`); tokens, webhook, hysteresis
  and `min_on`, sensor arrays and `disk:<dev>`, pwm4, `[[schedule]]`, history ranges and
  the new state files on the existing pages; `deploy/config.example.toml` carries every
  new key with a commented pwm4 channel and schedule pair.

### Changed

- Preset apply **merges by pwm** instead of replacing every `[[channel]]` table: a preset
  channel replaces the config channel with the same pwm (the config channel's name is
  kept), config channels the preset does not name stay, a pwm the config lacks is added
  (that case still answers 202). The scheduler uses the same path.
- Dashboard: the mock is split out of the production bundle into `mock.js` (fourth static
  file, `window.n5mock`), inserted by `app.js` only behind `?mock=1`; `index.html` never
  references it. Budgets: `app.js` ≤ 96 KB, `mock.js` ≤ 40 KB (`web_test.go`). Settings in
  `localStorage` are whitelisted per key (unit, interval, theme, range).
- Dashboard: at most three toasts per live region; the oldest is dropped when a fourth
  arrives (DESIGN-AUDIT B30).

- Files are named by topic, never by version or review round. cmd: `wiring_v2.go` →
  `wiring_tls.go`; `wiring_v3.go` → `wiring_presets.go` (with the `dirPresetStore` parts
  of `wiring.go`), `wiring_alerts.go`, `wiring_account.go`, `wiring_dashboard.go`,
  `about.go`. web: `v3.go` → `session_api.go`, `account_api.go`, `alerts_api.go`,
  `dashboard_api.go`, `presets_api.go` (`decodeJSON` joins the helpers in `web.go`);
  `v3_types.go` → `types.go`. Tests: `v2_test`, `v3_test`, `v3_fix_test`, `v4_test`,
  `v4_fix_test`, `tlsmgr_fix_test` in cmd, alert, config, control, logfile, sysinfo and
  web are regrouped into files named after the file or topic they test (cmd: `bundle`,
  `setup`, `cert`, `cli`, `wiring`, `wiring_account`, `wiring_alerts`, `wiring_dashboard`,
  `wiring_presets`, `about`, merged into `check`, `common`, `alert_cooldown`, `tlsmgr`;
  web: `session`, `account`, `alerts`, `dashboard`, `presets`, `ratelimit`, `config_api`,
  `errlog`, `log_api`, `bundle`, merged into `web`, `tls`; alert: `template`, `ring`,
  merged into `alert`; config: `presets`, merged into `config`; control: `alert`, merged
  into `controller`; logfile and sysinfo merged into their existing test files). Test
  bodies are unchanged.
- `cmdServe` is split into the stages `serveConfig` (config, warnings, run dir, state dir,
  alert manager, log file), `serveDevice` (profile detection, controller), `serveWeb`
  (TLS manager, listener decision, stores, web server) and `serveRun` (goroutines,
  watchdog ticker, READY, wait, stop), sharing a `serveState`; same log lines, exit codes
  and order of side effects.
- The controller `cycle` is split into `readSensors`, `computeTargets`, `checkStall` and
  `writeAndFinish`, called in that order; the regulation logic is unchanged (the safety
  tests pin it).
- Review tags (`H1`…`H4`, `M1`…`M7`, `L1`…`L9`, `R-M1`…`R-M3`, `R-L4`…`R-L11`, `R-U8`)
  are gone from code comments and test names; the comments keep the reason, the legend
  is [`docs/REVIEW-TAGS.md`](docs/REVIEW-TAGS.md) (tag, finding, where fixed, release,
  per package). The safety tests are named after what they pin
  (`TestN5ProMissingChannelsAdded`, `TestDeviceLostEndsRun`, …).
- Unit: `ReadWritePaths` carries `-/sys/devices/platform` instead of `-/sys/devices` —
  the pwm files of it5571, nct6775 and it87 live under
  `/sys/devices/platform/<driver>/hwmon/hwmonN`, `/sys/class/hwmon` holds the symlinks;
  the rest of `/sys` (sensors, DMI, disk temperatures) is read-only. To be verified on the
  reference host with the next install test (release gate).

- `make deb` = `build`, then `deb-only`; the package carries `DEBIAN/md5sums` (`dpkg -V` works).
- Sensor error texts use `mdegC` instead of `m°C`; the tls start alert uses a plain dash.

- **`setup` writes the recommended preset.** On the N5 Pro `config.N5ProChannels()` — the
  set `setup` writes and `SanitizeChannels` adds for a missing channel — is now the built-in
  preset `n5pro-balanced`, parsed from the embedded TOML (one source, pinned by
  `TestN5ProChannelsAreBalanced`). Before, it was a separate literal set (the n5-fand values
  of 2026-09-14: `hdd [[36,105],[46,255]] critical 56`) that matched none of the three
  presets, so a fresh setup ran the HDD fan at 76 % at 42 °C until someone applied a preset
  (release-gate finding 5b; operator decision 2026-09-18). Existing configs are untouched.

### Fixed

- `GET`/`PUT /api/alerts` handed the full webhook URL — with the receiver's key in its
  query or path — to any API token, even a `read` one; a token caller now gets it
  redacted, the operator's cookie, Basic and socket callers still see it in full.
- A valid API token reset the auth limiter's delay counter of its address, so a
  password guesser with one working token could clear its delay between attempts; bearer
  failures live in buckets of their own now, a token success resets only those (and a
  password success only the password bucket); the concurrency cap stays shared.
- The config warning about an invalid `webhook_url` quoted the value into the journal and
  the dashboard, userinfo and key included; it names scheme and host only.
- Preset apply (dashboard and scheduler) rewrote the whole config from the parsed struct,
  losing every comment and reordering the file; the merged `[[channel]]` tables are now
  spliced into the file text in place, everything else stays byte-identical (fallback to
  the full rewrite only for an inline `channel = [{…}]` table the splice cannot replace).
- The merge by pwm reset a channel's `hysteresis` and `min_on` to the defaults whenever the
  preset did not carry them (every preset written before 0.3.1, every built-in); the config
  channel's values are kept unless the preset table sets the keys explicitly.
- The collision rename of an added preset channel (`pwm<N>`) could itself collide; it
  counts on (`pwm<N>_2`, …) until the name is free.
- `RedactURL` kept the whole path, so a Home Assistant webhook id (`/api/webhook/<id>`)
  reached the log and the CLI; only the first path segment stays, and a URL that does not
  parse is cut by the same rules — never with its userinfo.
- `PUT /api/alerts` merged the request onto the section in effect, not the file: a URL or
  recipient that `PUT /api/config` (answered 202) or a hand edit had put into the file was
  overwritten or missed. The merge basis is now the file's `[alert]` section read under
  the file lock, and only the keys the request sets are written.
- A reload that returned `ErrRestartRequired` skipped the alert manager and the scheduler,
  so the file's `[alert]` and `[[schedule]]` were not in effect until the restart; both are
  taken from the written file on 202 as well.
- `GET /api/schedules` `last.error` carried the full apply error (file paths, parser
  text); it carries the class (`preset missing`, `preset invalid`, `write failed`,
  `reload failed`, `restart required`), the full text goes to the log.
- The scheduler's first evaluation with no entries, or outside every window without a
  fallback, counted as a transition and logged "no window active"; it is no transition.
  A scheduler wired without a preset applier logs the wiring error instead of panicking.
- A `[[schedule]]` entry whose `from`/`to` were TOML time literals instead of strings
  read as absent and became the fallback; the entry is dropped with a warning. A fallback
  with `days` keeps the days silently; they are cleared with a warning.
- `schedule.Equal` compared the day lists by position, so a reordered `days` counted as a
  new entry and re-applied the preset on the next tick; the days compare as a set.
- The 1-minute and 5-minute history means took the controller's `-1` ("duty unknown after
  a failed write") as a value and pulled the mean below every real duty; the marker stays
  in the raw point and is skipped by the means.
- `Stop` saved the history file while holding the hardware mutex; the save runs after the
  safe-state writes have released it.
- `POST /api/tokens` minted tokens with `auth = "none"`, where anyone reaching the listener
  could and the guard ignored them anyway; it answers 409 `auth is none` like the account
  changes (list and revoke stay).
- The OpenAPI `Version.limits` schema lacked `hysteresis_max` and `min_on_max_s`; the
  shape test now pins the schema's properties to the JSON keys of `GET /api/version`.
- The pre-commit hook used the deprecated `gitleaks protect --staged`; it probes for `git
  --staged` (gitleaks 8.19+) and falls back to the old spelling.
- The settings bundle keeps the webhook URL in full (a setting the bundle exists to carry;
  only the password hash is redacted) — stated in DESIGN §12 rather than changed.
- Curve editor: *Apply* dropped every `[[schedule]]` table that followed a `[[channel]]`
  table — the rewrite ended a channel block at `[section]` headers only, so the next
  header `[[schedule]]` was swallowed with the channel and the daemon ran without
  schedules after the first apply. The block now ends at any table header; a multi-line
  `curve` array no longer leaks its element lines either. The mock parses the
  `[[schedule]]` tables back on `PUT /api/config`, so a dropped table is visible there
  (`TestCurveEditorKeepsOtherTables`).
- Curve editor: the *restart required* notice and the warnings of an apply were cleared
  by the editor reload right after the answer; they now stay until *Revert*, the next
  apply or a session change. Screenshot 09 is taken through a real 202 (mock flag
  `&restart=1`).
- Overview: the 2 h history kept at most 720 points, which assumed a 10 s interval — with
  `interval = "2s"` the chart showed 24 minutes. The cap follows `[daemon] interval` from
  the config (anonymous: the window alone trims).
- About: *built with* appears after signing in and disappears after signing out; the page
  was fetched once at boot only.
- About: the mock hint lists `&restart=1`.
- DESIGN §11: curve edits persist across tab changes (no dialog), *Sign out* asks, a
  session loss stashes them; gear and lock are toggled by the id list in `applyAuth`,
  not by `data-auth`.
- Docs: `limits` in `GET /api/version` lists its real keys (configuration); the webhook
  URL is redacted for token callers and shown in full to a browser session only (alerts,
  security, API); `starting` in the `/api/state` status list (API); behind a reverse proxy
  the throttling buckets, the per-address cap, `last_ip` and the log see the proxy's
  address — rate-limit at the proxy (security); a preset apply or scheduled switch
  rewrites the `[[channel]]` tables only and keeps `hysteresis`/`min_on` the preset does
  not set, the scheduler applies the active entry once after every start, `days` on the
  fallback is ignored with a warning (configuration); mock flags listed completely
  (development).

- **The `.deb` shipped a different binary than the release asset.** The workflow called
  `make deb VERSION=<tag>` — with the leading `v` — and `deb` rebuilt, so the package's
  binary printed `v0.3.1-rc1` in `n5-fangov version`, the webhook `User-Agent` and every
  alert text. The workflow now packages the file it built (`make deb-only`), asserts the
  sha256 of the `.deb`'s binary equals the uploaded asset, checks for `md5sums` and refuses
  a version literal with a prefix; `internal/version` strips a leading `v` at init as a
  second guard. Contract: DESIGN §12 "One release, one binary".
- **Installer unit copies survived `apt remove` and shadowed the package.** `install.sh`
  puts the units under `/etc/systemd/system/`, the package under `/lib/systemd/system/`;
  after "install.sh, then .deb" the `/etc` copy took precedence for every later package
  update and stayed behind on `apt remove`. The postinst now removes a copy that is
  byte-identical to the packaged unit (and re-links the enable symlink); a differing copy
  is named in a warning and kept. A running daemon is restarted on every package install
  over a running deployment, not only on an upgrade, so the packaged binary takes over.
  `install.sh` and `uninstall.sh` refuse on a host where the package is installed (apt
  maintains it; the installer would overwrite package-owned files).
- **Alert texts reached mail clients with mojibake** (`â€”` for the em dash via the PVE
  notification path, which carries no charset). Every sink now delivers ASCII
  (`alert.ASCII`: dashes, ellipsis, degree sign, quotes, umlauts mapped; anything else
  `?`); the test alert, the kernel-gate line and the schedule window use plain dashes.
- **CSV export file name was stamped in UTC** while its `time` column is local time
  (`…-000837.csv` for an 02:08 export). Now local time, as are the log export and the
  settings bundle names.
- Login dialog: the recovery hint *Forgot the password? On the host, as root:
  `n5-fangov passwd`* — root on the box is the only recovery path, by design; the
  troubleshooting page has the matching row.

### Documentation (release-gate findings)

- Private-phase download without `gh` on the host: assets and source tarball fetched on a
  signed-in client and copied with `scp`; the two renames the sha256 line needs
  (install page, release-gate preconditions).
- Reference outputs on the pages the gate walks through: `uninstall.sh --purge`, the
  installer, the `.deb` postinst lines (fresh / config present) and the apt-hook line,
  the `setup` dialog, `check` and `status`, the test alert as delivered, the webhook JSON
  and headers as received.
- `.deb` is a release asset (no `make deb` needed); switching from the installer to the
  package; `uninstall.sh` runs from the checkout, `apt remove` for the package;
  `scope (local|lan)` in the dialog, `HOST:PORT` as `--listen`; the hwmon number is not
  stable across boots (find the device by name); the good line of the kernel-gate hook
  and how to exercise it with any package reinstall; row 1 of the troubleshooting table
  ends with the start; Windows certificate import: choose the store explicitly (the
  wizard's default *Automatically select* puts it in the wrong store), close the browser;
  the first visit goes through the warning page, then sign in, then download; token
  placeholder without brackets; CSV file name; Manual and Presets behaviour with the
  0.4.0 items (preset editor, editable schedules, manual toggle) recorded in
  `docs/design/REDESIGN-CONCEPT.md`; release-gate checklist row 7 uses a small package
  reinstall instead of the kernel.

## [0.3.0-rc1] — 2026-09-16

Pre-release hardening after the acceptance audit of `v0.3.0-beta.4` (16 September 2026).

### Added

- `[web] behind_tls_proxy = true`: the session cookie gets the `Secure` flag although the
  daemon itself serves plain HTTP behind a TLS-terminating reverse proxy.
- `PUT /api/config?strict=1`: values the daemon would otherwise replace by defaults are
  rejected with `400` and the warning list; the curve editor uses it, so an operator's
  curve is never silently swapped for the built-in default.
- `GET /api/version` carries `limits` — the validation bounds (curve points, temperatures,
  critical, stop, HDD override minimum, password length, preset/user name rules, dashboard
  sensor cap) the UI validates against instead of hard-coding them.
- Alert kinds `device` (fan controller unreachable, daemon restarts), `profile` (no fan
  controller detected at start), `start` (controller could not start) and `web` (listener
  or TLS set-up failed) are listed in the Alerts tab and `n5-fangov alerts status`; they
  were raised before but had no description and no "last" row.
- `internal/fsutil`: one atomic write helper (temp file in the target directory, sync,
  chmod, rename, clean-up on failure) for every file the daemon writes.
- `deploy/debian/copyright` in DEP-5 form with the GPL-2.0 reference and the MIT text of
  `github.com/BurntSushi/toml`.
- Dashboard: design tokens (colours, spacing, radii, type scale) in one `:root` block and a
  JS constant block; own confirm/prompt dialogs in the theme instead of `confirm()` /
  `prompt()`; sticky tab bar and a one-line header below 700 px; a dirty indicator on the
  curve editor and a warning before unsaved edits are dropped (tab change, session loss);
  the editor checks duty monotonicity, `critical` above the last curve point and
  `stop ≥ 60` before it sends anything.
- `CHANGELOG.md`, `CONTRIBUTING.md`, `SECURITY.md`, `docs/screenshots/` (dashboard views
  from the mock, with the driver script to regenerate them).
- README: Dashboard (one paragraph per tab), CLI reference (all 18 subcommands, exit codes,
  environment), configuration reference table, alerts table, troubleshooting.
- `make test-race` and `tools/remote-go.ps1 -Image` for a race-detector run in a cgo-capable
  builder; end-to-end `TestServeSmoke` (real `cmdServe` against the fake sysfs, dry-run,
  TCP + socket, override, SIGTERM).

### Changed

- Toolchain Go 1.26 (`go.mod`, builder image `golang:1.26-alpine`), `BurntSushi/toml`
  1.6.0.
- `setup`/`passwd`: the password comes from `--password-file F` or `--password -` (stdin)
  only; the literal form is gone (it was visible in `ps` and the shell history). Minimum
  length 8 in the CLI, as in the dashboard.
- `web.Deps.Log` is typed `LogStore`; the pre-v0.2 log function adapter and its `501`
  fallback are removed.
- `DESIGN.md` is one consolidated contract per package (rules, layout, config, profile,
  sensor, control, alert, tlscert, web/API, sysinfo, UI, deploy, testing); the release
  history moved here.
- `LICENSE` carries the full GPL-2.0 text behind the copyright header.
- Version literals live in `internal/version/version.go` only; README and DESIGN refer to
  the current pre-release without spelling it out.

### Fixed

- Manual tab: switching to it threw a `TypeError` (missing dispatch entry) and `?tab=manual`
  never started polling; every tab now has a handler and a test checks the list.
- Primary buttons in the dark theme were below WCAG AA contrast.
- Web tests called `t.Fatal` from goroutines; the concurrency-cap test waits bounded.
- README: install path from a GitHub release (binary + sha256 into `dist/`, `install.sh`),
  prerequisites (DKMS driver package, headers, `experimental_write=1`, `pciutils`),
  rollback and uninstall.
- Deploy README: the kernel gate covers the kernels the box can boot into, not every
  directory under `/lib/modules` (the README already said so).
- `PUT /api/config?strict=1` refuses only warnings on the `[[channel]]` tables (what the
  curve editor writes); a pre-existing warning elsewhere in the file (an unknown key in
  `[web]`, say) no longer blocks the editor and comes back under `warnings` as before.
- Auth limiter: the concurrency cap (four delayed attempts in flight, then `429`) is
  counted per address, not per IPv6 /64 — one misbehaving host no longer locks its whole
  LAN prefix out; the delay counter stays per /64. A link-local zone (`fe80::1%vmbr0`)
  is stripped before bucketing.
- A legacy `sha256` hash hit by two successful verifications at the same time was
  rewritten twice; the upgrade is serialised.
- The cooldown stamp of a start-up alert is written before the delivery goroutine
  starts, so an early exit of `serve` cannot lose it.
- Bundle import and `PUT /api/config` refuse a config whose `password_hash` placeholder
  sits in an inline `web = { … }` table (the restore does not reach it; the placeholder
  would have become the stored hash).
- Preset apply: a preset that was written but not taken by the daemon answers `500`
  "preset written, reload failed" instead of `400`.
- `tools/remote-go.ps1` picks `golang:1.26-bookworm` on its own when `-Cmd` contains
  `-race` (the race detector needs cgo and glibc) unless `-Image` is given.
- Curve editor: a rejected apply no longer announces twice to screen readers (the
  `role="alert"` notice stays, the assertive toast is gone).

## [0.3.0-beta.4] — 2026-09-16

### Added

- System inventory: `internal/sysinfo` reads machine/board/BIOS (`/sys/class/dmi/id`), CPU
  (`/proc/cpuinfo`, cpufreq), memory (live from `/proc/meminfo`, installed modules from
  the SMBIOS table in `/sys/firmware/dmi/tables/DMI` — size, type, speed, ECC, manufacturer,
  part number; no `dmidecode`, no `/dev/mem`), GPU and NPU with driver versions, physical
  NICs (model, driver, speed, state, MAC, MTU), storage controllers and disks, OS, kernel,
  uptime, load, fan-controller module. Every source failure is one `errors` line, never
  fatal; static parts cached for 10 minutes.
- `GET /api/system` (protected), `n5-fangov system [--json]` (socket first, local
  collection without a daemon), a *System* card on the signed-in Overview and a *System*
  tab with the full tables (`&syserr=1` in the mock shows the notice for a missing `lspci`).
- Verified from inside the unit's sandbox on the reference host (DMI tables readable as
  uid 0 without capabilities, `lspci -mm -D` runs).

### Changed

- JS budget 84 KB.

## [0.3.0-beta.3] — 2026-09-16

### Added

- Presets tab: *Details* shows a preset's channel tables (sensor, curve points, critical,
  stop) for built-in and user presets; *Rename* for user presets (never over an existing
  or built-in name).
- `GET /api/presets/{name}`, `POST /api/presets/{name}/rename` (optional store interfaces
  `web.PresetDetailer`, `web.PresetRenamer`).
- `make release`: GitHub release from a clean tag with the static binary and its sha256.

## [0.3.0-beta.2] — 2026-09-16

### Changed

- About tab credits `Sl0thC0der/proxfansx` for the generic NCT67xx/IT87xx chip handling
  the untested profiles follow, and links the releases page.
- README: tested platform row (Proxmox VE 9.2 / Debian 13, kernel 7.0.12-1-pve, driver
  `minisforum-n5-it5571` 0.2.0, N5 Pro BIOS 1.05).

## [0.3.0-beta.1] — 2026-09-16

First pre-release of the 0.3 line, after the operator's first multi-hour review of the
dashboard. Two adversarial reviews (0 high, 5 medium, 18 low) fixed with regression tests
(`R-M1`…`R-M3`, `R-L4`…`R-L11`); verified live on the reference host.

### Added

- Visibility model enforced by the server: with `auth = "basic"` an anonymous visitor gets
  the channel cards, the two charts (reduced `GET /api/state` / `/api/history`: no hwmon
  path, EC temperatures, alert stamps or extra sensors) and the About tab; everything else
  answers `401`.
- Cookie sessions: `POST /api/login` (*Remember me* = 30 days, else 12 h), `POST /api/logout`,
  `GET /api/session`; sessions persisted hashed in `/var/lib/n5-fangov/sessions.json` (at
  most 50), survive a daemon restart, dropped when the credential epoch changes (password
  or user changed outside the dashboard).
- Account panel: change password, change user (both write the config file in place, keep
  the caller's session, sign every other session out), session list, *Sign out other
  sessions*. `GET /api/account`, `POST /api/account/{password,user,sessions/revoke}`.
- `[alert]` section (`transport = auto|pve|mail|log|off`, `mail_to`), swappable alert sink
  applied without restart; Alerts tab with transport form, effective transport, tool
  availability, PVE template state with *Install / Update template* (writes the two
  `.hbs` files into `/etc/pve/notification-templates/default/` from inside the sandbox),
  *Send test alert*, cooldown, kind list with last delivery, recent alerts (ring of 50,
  persisted in `/var/lib/n5-fangov/alerts.json`). `GET/PUT /api/alerts`,
  `POST /api/alerts/{test,template}`; CLI `n5-fangov alerts status|test|template`.
- `[dashboard] sensors` (0..8 ids): extra sensors read once per cycle, recorded as
  `history[].extra` and `snapshot.watched`, charted in the *Extra sensors* card; the
  Sensors card on the Overview lists every readable temperature grouped CPU / SSD / HDD /
  GPU / NIC / EC / other with a *chart* toggle. `GET/PUT /api/dashboard`.
- Built-in N5 Pro presets `n5pro-quiet`, `n5pro-balanced` (recommended), `n5pro-cool`
  (embedded, listed for the `n5pro` profile only, never overwritten or deleted);
  `DELETE /api/presets/{name}` for user presets.
- About tab (public): name, version with pre-release badge, licence GPL-2.0-only,
  repository, author, credits. `GET /api/about`; `GET /api/version` adds `prerelease` and
  `auth`.
- Curve editor: *+ add point* inserts at the middle of the widest temperature gap and keeps
  the table sorted.
- Unit: `StateDirectory=n5-fangov` (0700), `ReadWritePaths` gains
  `/etc/pve/notification-templates`; `serve --state-dir`, `N5FANGOV_STATE_DIR`.
- `config.SetKey` handles the dotted `web.user = …` layout; inline tables are refused with
  a message (`R-L11`).

### Changed

- Version string carries the pre-release suffix; the header shows a `beta` badge.
- Alert delivery is context-bounded (30 s + wait delay); the test alert is single-flight
  (`409 test in progress`) and bounded to 20 s; the template probe is cached for 10 minutes
  (`R-M2`); `mail_to` never starts with `-` and is passed after `--` (`R-M3`).
- All config read-modify-write paths in `cmd` serialise on one mutex.

## [0.2.1] — 2026-09-16

### Added

- Certificate management in the dashboard (lock icon and *Settings → Certificate…*):
  subject, issuer, SANs, validity, key type, fingerprint with copy, *Download .crt/.cer*,
  *Regenerate…* (key kept by default, so imported trust survives), *Upload own
  certificate…* (PEM pair validated: key matches, not expired, key type the server can
  sign with, one test handshake; HSTS lock-out guard with *install anyway*), *Back to
  auto*, collapsible "How to trust this certificate".
- `GET /api/tls`, `GET /api/tls/cert.{crt,cer}`, `POST /api/tls/{regenerate,upload,reset}`;
  hot swap through `tlscert.Store` (no restart, no session tickets); fallback to the
  automatic certificate with a `tls` alert when a configured pair is unreadable.
- CLI `n5-fangov cert info|export [--der]|regen [--new-key]|upload CERT KEY|reset` — via
  the socket when the daemon runs, on the files otherwise.
- The daemon owns `[web] tls`, `cert_file`, `key_file` while it runs: every config write
  through the API gets the three keys re-applied.

### Fixed

- Review findings `M1`–`M4`, `L1`–`L9` of the certificate UI (P-224 refused, name
  constraints, key-file permission warning, fingerprint rounding, …).

## [0.2.0] — 2026-09-16

### Added

- `n5-fangov setup` (profile detection, scope `local`/`lan`/`HOST:PORT`, admin user and
  password, backup of an existing config) and `n5-fangov passwd`.
- Built-in HTTPS: `[web] tls = auto|off|file`; automatic ECDSA P-256 certificate (10 years,
  CA flag with name constraints and `pathlen 0`, regenerated with the same key when the
  SANs change); a non-loopback listener never runs plain HTTP; TLS 1.2+, HSTS.
- PBKDF2-HMAC-SHA256 password hashes (`pbkdf2$210000$…`); the legacy `sha256("user:password")`
  form keeps working. Failed logins throttled per IP (5 free, then 250 ms doubling to 2 s),
  at most 4 delayed attempts in flight per IP (`429` beyond).
- Sandboxed unit: `ProtectSystem=strict` with explicit `ReadWritePaths`, empty capability
  set, `PrivateDevices`, `RestrictAddressFamilies`, `SystemCallFilter=@system-service`,
  `UMask=0077`, `LogsDirectory`.
- Rotating log file `[log] file/max_size_mb/max_files` under `/var/log/` only; Log tab with
  export and clear; `n5-fangov log [-n N] [--export FILE] [--clear]`.
- Settings bundle: `n5-fangov export|import`, `GET /api/config/export`,
  `POST /api/config/import` (everything validated before anything is written; password hash
  redacted to `<unchanged>`).
- apt hook `/etc/apt/apt.conf.d/90n5-fangov` → `n5-fangov check --after-update`: the DKMS
  fan module must exist for every kernel the box can boot into (running kernel plus the
  `proxmox-boot-tool` selection); missing → `kernel` alert, the apt run never fails.
- Debian package (`make deb`, no conffile), `make verify-deploy`.

### Fixed

- 20 findings of the v0.2 security review (`H1`–`H4`, `M1`–`M7`, `L1`–`L9`): fail-closed
  auth (misconfigured `auth = basic` binds to loopback), log path confined to `/var/log/`,
  `O_NOFOLLOW`, netlink only for the interface list, hash redaction in every output, …

## [0.1.0] — 2026-09-15

Port of the Bash regulator `n5-fand` to Go (developed as `pvefand`, then `ventula`, renamed
`n5-fangov` before the first tag). Not released as a GitHub release; the code is the base
of `v0.2.0`.

### Added

- Regulation loop with curve interpolation, slew (`step_up`/`step_down`), manual override,
  critical temperature (255 at once, also under override), stall detection (0 RPM at duty ≥
  `stall_min_duty` for `stall_cycles`), sensor plausibility and frozen-sensor check,
  read-back verification, per-channel safe duty, failsafe (all channels 255), profile-defined
  stop (N5 Pro: CPU/SSD back to EC automatic, HDD at a fixed duty because the EC does not
  regulate that channel after a write — measured 14 September 2026).
- Profiles `n5pro` (hardware-verified), `nct67xx`, `it87xx`, `monitor`; sensor sources
  `k10temp`, `coretemp`, `nvme:max`, `drivetemp:max`, `hwmon:<name>:tempN`, `ec:<label>`.
- TOML config with rule 8 (invalid values → defaults + warning + alert, never a failed
  start); presets as `[[channel]]` files.
- HTTP API and embedded dashboard (Overview, Curves, Manual, Presets, Log, Compatibility);
  unix socket for the CLI; Host-header guard (421), CSRF header, basic auth.
- systemd unit with `Type=notify`, watchdog, `ExecStartPre=check`, `ExecStopPost=failsafe`,
  onfailure unit with real cause and 30-min cooldown; PVE notification template pair.
- Fake sysfs fixture `testdata/sysfs/n5pro`; Docker build helper `tools/remote-go.ps1`.

### Fixed

- Safety review `H1`, `H2`, `M1`–`M4`, `L1`–`L7` (pwm3 never `auto`, missing N5 Pro
  channels added, device-lost restart, watchdog only while the loop is alive, …) and
  security review `H1`–`H3`, `M1`–`M4`, `L1`–`L6` (Host header, CSRF, socket mode 0750,
  body limits, …).

[Unreleased]: https://github.com/SirRenix/n5-fangov/compare/v0.7.2...HEAD
[0.7.2]: https://github.com/SirRenix/n5-fangov/releases/tag/v0.7.2
[0.7.1]: https://github.com/SirRenix/n5-fangov/releases/tag/v0.7.1
[0.7.0]: https://github.com/SirRenix/n5-fangov/releases/tag/v0.7.0
[0.7.0-rc3]: https://github.com/SirRenix/n5-fangov/releases/tag/v0.7.0-rc3
[0.7.0-rc2]: https://github.com/SirRenix/n5-fangov/releases/tag/v0.7.0-rc2
[0.7.0-rc1]: https://github.com/SirRenix/n5-fangov/releases/tag/v0.7.0-rc1
[0.6.0]: https://github.com/SirRenix/n5-fangov/releases/tag/v0.6.0
[0.6.0-rc1]: https://github.com/SirRenix/n5-fangov/releases/tag/v0.6.0-rc1
[0.4.1]: https://github.com/SirRenix/n5-fangov/releases/tag/v0.4.1
[0.4.0]: https://github.com/SirRenix/n5-fangov/releases/tag/v0.4.0
[0.3.1]: https://github.com/SirRenix/n5-fangov/releases/tag/v0.3.1

Releases before 0.3.1 (0.1.0 – 0.3.0-rc1) were removed from GitHub on 2026-09-19 together
with their tags; their history stays in this file. 0.3.1 is the last 0.3.x release, every
0.4.x tag stays. The release candidates have no release page any more since 0.7.1; their tags
and their sections here stay.
