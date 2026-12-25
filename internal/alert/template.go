package alert

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"

	"github.com/SirRenix/n5-fangov/internal/fsutil"
)

// The PVE notification template pair (subject + body) is embedded here so
// the daemon and the CLI can install and compare it without any file from
// the package. deploy/pve-notification/ holds the same two files for
// install.sh (shell cannot read the binary's embed); `make verify-deploy`
// diffs the two copies.
//
//go:embed templates/*.hbs
var templateFS embed.FS

// QueuePath is where PVE::Notify puts a notification since Proxmox VE 9.3
// (pve-notify-worker sends it); the unit's sandbox must leave it writable.
const QueuePath = "/var/lib/pve-manager/notifications/queue"

// QueueWritable reports why this process cannot put a notification into the
// queue at path (QueuePath); nil when it can, or when there is none (before
// Proxmox VE 9.3). The answer holds for the caller only: a CLI run outside
// the unit's sandbox can write where the daemon cannot.
func QueueWritable(path string) error {
	if st, err := os.Stat(path); err != nil || !st.IsDir() {
		return nil
	}
	return accessWrite(path)
}

// TemplatePath is the PVE override directory for notification templates:
// files there take precedence over /usr/share/pve-manager/templates/default
// and live on pmxcfs (cluster-wide, modes ignored).
const TemplatePath = "/etc/pve/notification-templates/default"

// TemplateFiles returns the embedded template files by name
// (n5-fangov-subject.txt.hbs, n5-fangov-body.txt.hbs).
func TemplateFiles() map[string][]byte {
	out := map[string][]byte{}
	entries, err := templateFS.ReadDir("templates")
	if err != nil {
		return out
	}
	for _, e := range entries {
		if b, err := templateFS.ReadFile(path.Join("templates", e.Name())); err == nil {
			out[e.Name()] = b
		}
	}
	return out
}

// templateNames lists the embedded template file names, sorted.
func templateNames() []string {
	files := TemplateFiles()
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// TemplateStatus compares the installed template pair in TemplatePath with
// the embedded one: installed = both files exist, current = both equal
// the embedded text, writable = a temp file can be created and removed in
// the directory (pmxcfs, sandbox ReadWritePaths). reason explains a
// false writable (no PVE, directory missing, permission).
func TemplateStatus() (installed, current, writable bool, reason string) {
	return templateStatusIn(TemplatePath, pveNotifyPM)
}

func templateStatusIn(dir, notifyPM string) (installed, current, writable bool, reason string) {
	files := TemplateFiles()
	installed, current = true, true
	for name, want := range files {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			installed, current = false, false
			continue
		}
		if !bytes.Equal(got, want) {
			current = false
		}
	}
	if _, err := os.Stat(notifyPM); err != nil {
		return installed, current, false, "not a Proxmox VE host (PVE::Notify absent)"
	}
	st, err := os.Stat(dir)
	switch {
	case err != nil:
		return installed, current, false, dir + " does not exist; create it as root: mkdir -p " + dir + " (or run: n5-fangov alerts template)"
	case !st.IsDir():
		return installed, current, false, dir + " is not a directory"
	}
	f, err := os.CreateTemp(dir, ".n5-fangov-probe-*")
	if err != nil {
		return installed, current, false, fmt.Sprintf("%s not writable: %v", dir, err)
	}
	name := f.Name()
	f.Close()
	if err := os.Remove(name); err != nil {
		return installed, current, false, fmt.Sprintf("%s: probe file could not be removed: %v", dir, err)
	}
	return installed, current, true, ""
}

// InstallTemplate writes the embedded template pair into TemplatePath
// (temp file + rename per file, mode 0640 — pmxcfs ignores modes anyway)
// and returns the directory. errors.ErrUnsupported when PVE::Notify is
// absent (not a Proxmox host). The directory is created when missing;
// inside the daemon's sandbox that fails on a fresh box (ProtectSystem=
// strict) and the error says to run `n5-fangov alerts template` as root.
func InstallTemplate() (string, error) {
	return installTemplateIn(TemplatePath, pveNotifyPM)
}

func installTemplateIn(dir, notifyPM string) (string, error) {
	if _, err := os.Stat(notifyPM); err != nil {
		return "", fmt.Errorf("PVE notification templates: not a Proxmox VE host (%s absent): %w", notifyPM, errors.ErrUnsupported)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create %s: %w (run `n5-fangov alerts template` as root outside the service sandbox)", dir, err)
	}
	files := TemplateFiles()
	for _, name := range templateNames() {
		if err := writeTemplate(filepath.Join(dir, name), files[name]); err != nil {
			return "", err
		}
	}
	return dir, nil
}

// writeTemplate writes data to path atomically inside its directory. The
// mode is left as created (0600) and widened to 0640 best effort after
// the rename: pmxcfs reports every file as 0640 root:www-data and refuses
// chmod, so a strict chmod would fail exactly where the templates live.
func writeTemplate(path string, data []byte) error {
	if err := fsutil.WriteAtomic(path, data, fsutil.ModeKeep); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	_ = os.Chmod(path, 0o640)
	return nil
}
