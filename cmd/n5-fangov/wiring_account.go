// wiring_account.go holds the state directory (/var/lib/n5-fangov), the
// account store behind /api/account and editConfig, the read-modify-write
// every single-key store (account, alerts, dashboard) goes through.
package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/SirRenix/n5-fangov/internal/config"
	"github.com/SirRenix/n5-fangov/internal/web"
)

// ---------------------------------------------------------------------------
// State directory (/var/lib/n5-fangov: sessions.json, tokens.json, alerts.json).

const (
	defaultStateDir  = "/var/lib/n5-fangov"
	stateDirEnv      = "N5FANGOV_STATE_DIR"
	sessionsFileName = "sessions.json"
	tokensFileName   = "tokens.json"
	alertsFileName   = "alerts.json"
	historyFileName  = "history.json"
	eventsFileName   = "events.json"
)

// stateDir returns the state directory: N5FANGOV_STATE_DIR, else the
// unit's $STATE_DIRECTORY (first entry), else /var/lib/n5-fangov.
func stateDir() string {
	if d := os.Getenv(stateDirEnv); d != "" {
		return d
	}
	if d := os.Getenv("STATE_DIRECTORY"); d != "" {
		if i := strings.IndexByte(d, ':'); i >= 0 {
			d = d[:i]
		}
		return d
	}
	return defaultStateDir
}

// ensureStateDir creates dir (0700) and probes that a file can be written
// there. On failure it logs once and returns "": the daemon then runs
// without persistence (sessions, tokens and alert history in memory only).
func ensureStateDir(dir string) string {
	if dir == "" {
		return ""
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Printf("state-dir %s: %v (sessions, tokens and alert history kept in memory only)", dir, err)
		return ""
	}
	probe, err := os.CreateTemp(dir, ".probe-*")
	if err != nil {
		log.Printf("state-dir %s not writable: %v (sessions, tokens and alert history kept in memory only)", dir, err)
		return ""
	}
	probe.Close()
	_ = os.Remove(probe.Name())
	return dir
}

func sessionsPath(dir string) string {
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, sessionsFileName)
}

func tokensPath(dir string) string {
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, tokensFileName)
}

func alertsPath(dir string) string {
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, alertsFileName)
}

// historyPath is <state dir>/history.json, the persisted chart history.
func historyPath(dir string) string {
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, historyFileName)
}

// eventsPath is <state dir>/events.json, the event log behind the chart
// markers (internal/events).
func eventsPath(dir string) string {
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, eventsFileName)
}

// readConfigRaw reads the config file; a missing file reads as empty
// text (SetKey then appends the section).
func readConfigRaw(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return raw, nil
}

// editConfig is the read-modify-write behind the single-key stores: read
// the file under configFileMu, let edit rewrite the text with
// SetKey, verify that the result parses and that the parsed values are
// the ones asked for — a layout SetKey cannot edit, above all an inline
// table `section = { … }`, is refused with a clear message instead of
// leaving the file inconsistent — then pin and save. edit sees
// the file text as read, so a store that keeps the untouched value takes
// it from there; an edit that returns nil declines (its own validation
// failed on the file's values) and nothing is written.
func editConfig(path string, pin func([]byte) []byte, section string, edit func([]byte) []byte, verify func(config.Config) bool) error {
	return editConfigThen(path, pin, section, configReason(section), edit, verify, nil)
}

// configReason names a single-key store's write in the config versions.
func configReason(section string) string {
	switch section {
	case "web":
		return "account"
	case "alert":
		return "alerts"
	}
	return section
}

// editConfigThen is editConfig with then run after a successful write,
// still under configFileMu: a store that hands its value to the daemon
// (dashboard sensors, the assist switch, the alert transport) does it
// inside the same critical section, so a concurrent writer's reload —
// which re-reads the file under the lock (hookedService) — can never apply
// an older file text after it. then's error is returned as is.
func editConfigThen(path string, pin func([]byte) []byte, section, why string, edit func([]byte) []byte, verify func(config.Config) bool, then func() error) error {
	configFileMu.Lock()
	defer configFileMu.Unlock()
	raw, err := readConfigRaw(path)
	if err != nil {
		return err
	}
	_, _, beforeErr := config.Parse(raw)
	if raw = edit(raw); raw == nil {
		return nil
	}
	cfg, _, err := config.Parse(raw)
	switch {
	case err != nil && beforeErr == nil:
		return fmt.Errorf("config uses an inline [%s] table or a layout the in-place editor cannot handle; edit the file by hand (%w)", section, err)
	case err != nil:
		return fmt.Errorf("config would not parse after the edit: %w", err)
	case !verify(cfg):
		return fmt.Errorf("config uses an inline [%s] table or a layout the in-place editor cannot handle; edit the file by hand", section)
	}
	if pin != nil {
		raw = pin(raw)
	}
	if err := saveConfigWhy(path, raw, why); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if then != nil {
		return then()
	}
	return nil
}

// ---------------------------------------------------------------------------
// Account store (web.AccountStore): [web] user / password_hash.

type accountStore struct {
	mu      sync.Mutex
	cfgPath string
	pin     func([]byte) []byte
	cur     web.AuthConfig
}

func newAccountStore(cfgPath string, w webSpec, pin func([]byte) []byte) *accountStore {
	return &accountStore{cfgPath: cfgPath, pin: pin,
		cur: web.AuthConfig{Mode: w.Auth, User: w.User, PasswordHash: w.PasswordHash}}
}

func (s *accountStore) Current() web.AuthConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cur
}

// Update rewrites [web] user and/or password_hash ("" keeps the current
// value) with config.SetKey, so comments and the other keys stay, and
// returns the credentials now in effect. The kept value is the one in the
// file at that moment, not s.cur: a PUT /api/config or an import
// may have changed [web] since the last Update; s.cur becomes what was
// written. The mode is not touched: the web layer refuses account changes
// while auth is "none".
func (s *accountStore) Update(user, passwordHash string) (web.AuthConfig, error) {
	cfg, _, err := s.update(nil, user, passwordHash)
	return cfg, err
}

// Rehash writes passwordHash only while the file holds the credentials was.
func (s *accountStore) Rehash(was web.AuthConfig, passwordHash string) (web.AuthConfig, bool, error) {
	return s.update(&was, "", passwordHash)
}

// update is Update; with was it writes only while the file's user and hash
// are was's, else it reports false and s.cur stays.
func (s *accountStore) update(was *web.AuthConfig, user, passwordHash string) (web.AuthConfig, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if user == "" && passwordHash == "" {
		return s.cur, false, nil
	}
	if passwordHash != "" {
		if _, err := config.ParsePasswordHash(passwordHash); err != nil {
			return s.cur, false, fmt.Errorf("password hash: %w", err)
		}
	}
	var next web.AuthConfig
	declined := false
	err := editConfig(s.cfgPath, s.pin, "web", func(raw []byte) []byte {
		next = s.cur
		if cur, _, err := config.Parse(raw); err == nil {
			next.User, next.PasswordHash = cur.Web.User, cur.Web.PasswordHash
		}
		if was != nil && (next.User != was.User || next.PasswordHash != was.PasswordHash) {
			declined = true
			return nil
		}
		if user != "" {
			next.User = user
		}
		if passwordHash != "" {
			next.PasswordHash = passwordHash
		}
		raw = setConfigKey(raw, "web", "user", tomlString(next.User))
		return setConfigKey(raw, "web", "password_hash", tomlString(next.PasswordHash))
	}, func(cfg config.Config) bool {
		return cfg.Web.User == next.User && cfg.Web.PasswordHash == next.PasswordHash
	})
	if err != nil || declined {
		return s.cur, false, err
	}
	s.cur = next
	return s.cur, true, nil
}

// orMemory names a state file path or says that the data stays in memory.
func orMemory(path string) string {
	if path == "" {
		return "in memory only"
	}
	return path
}
