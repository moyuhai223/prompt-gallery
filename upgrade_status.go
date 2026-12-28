package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

type updateEnvironment struct {
	Platform  string   `json:"platform"`
	Systemd   bool     `json:"systemd"`
	Socket    bool     `json:"socket"`
	Helper    bool     `json:"helper"`
	BackupDir bool     `json:"backupDir"`
	Missing   []string `json:"missing"`
}

// Read-only preflight. Do not connect to an activation socket, execute a
// helper, or expose environment variables and local paths in the response.
func upgradeEnvironment() updateEnvironment {
	e := updateEnvironment{Platform: runtime.GOOS + "/" + runtime.GOARCH, Missing: []string{}}
	if s, err := os.Lstat("/run/systemd/system"); err == nil {
		e.Systemd = runtime.GOOS == "linux" && s.IsDir()
	}
	if s, err := os.Lstat(upgradeSocket); err == nil {
		e.Socket = s.Mode()&os.ModeSocket != 0 && s.Mode().Perm()&0020 != 0
	}
	if s, err := os.Lstat("/opt/prompt/manage.sh"); err == nil {
		e.Helper = s.Mode().IsRegular() && s.Mode().Perm()&0111 != 0 && s.Mode().Perm()&0022 == 0
	}
	if s, err := os.Lstat("backups"); err == nil {
		e.BackupDir = s.IsDir()
	}
	for _, name := range []string{"curl", "openssl", "flock", "sha256sum", "base64", "tar", "gzip"} {
		if _, err := exec.LookPath(name); err != nil {
			e.Missing = append(e.Missing, name)
		}
	}
	return e
}

type upgradeBackup struct {
	At        int64  `json:"at"`
	Source    string `json:"source"`
	State     string `json:"state"`
	Encrypted bool   `json:"encrypted"`
	Running   bool   `json:"running"`
}

var localBackupName = regexp.MustCompile(`^prompt-\d{8}T\d{6}Z-[0-9]+\.db(?:\.age)?$`)

// The CLI (including pre-upgrade snapshots) and scheduled/manual web backup
// use different locations. A matching file is NOT proof of restorability.
func recentUpgradeBackup(dir string, v backupInfo) upgradeBackup {
	r := upgradeBackup{State: "none", Running: v.Running}
	if v.At > 0 {
		r.At = v.At
		r.Source = "web"
		r.State = "failed"
		if autoName.MatchString(v.File) {
			r.State = "missing"
			r.Encrypted = v.Encrypted
			if f, err := os.Lstat(filepath.Join(privateDir, "snapshots", v.File)); err == nil && f.Mode().IsRegular() && f.Size() > 0 && f.Size() == v.Bytes {
				r.State = "checked"
				if strings.Contains(v.Message, "失败") || (v.WebDAV != "" && v.WebDAV != "verified") {
					r.State = "partial"
				}
			}
		}
	}
	if d, err := os.Lstat(dir); err != nil || !d.IsDir() {
		return r
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return r
	}
	for _, f := range entries {
		if !localBackupName.MatchString(f.Name()) || !f.Type().IsRegular() {
			continue
		}
		info, err := f.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.ModTime().Unix() <= r.At {
			continue
		}
		r = upgradeBackup{At: info.ModTime().Unix(), Source: "local", State: "present", Encrypted: strings.HasSuffix(f.Name(), ".age"), Running: v.Running}
	}
	return r
}
