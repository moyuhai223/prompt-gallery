package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestChannelPreflight(t *testing.T) {
	sha := "sha256:" + strings.Repeat("1", 64)
	archive := "prompt-linux-" + runtime.GOARCH + ".tar.gz"
	var assets []releaseAsset
	for _, n := range []string{"install.sh", "SHA256SUMS.txt", "SHA256SUMS.txt.sig", archive, archive + ".sig"} {
		assets = append(assets, releaseAsset{Name: n, State: "uploaded", Digest: sha})
	}
	rc := releaseDetails{releaseInfo: releaseInfo{Tag: "v99.2.0-rc.10", Prerelease: true}, Body: "<b>RC</b>", Assets: assets}
	stable := releaseDetails{releaseInfo: releaseInfo{Tag: "v99.1.0"}, Body: strings.Repeat("测", 3100), Assets: assets}
	bad := rc
	bad.Tag = "v100.0.0" // prerelease flag inconsistent
	draft := rc
	draft.Tag = "v100.0.0-rc.1"
	draft.Draft = true
	older := rc
	older.Tag = "v99.2.0-rc.2"
	older.Body = "old"
	now := time.Unix(1800000000, 0)
	v, e := releaseSummary([]releaseDetails{bad, rc, draft, stable, older}, now)
	if e != nil || v["preview"] != rc.Tag || v["stable"] != stable.Tag || v["previewNotes"] != rc.Body || len([]rune(v["notes"])) != 2601 || v["checkedAt"] != now.UTC().Format(time.RFC3339) || v["stableReady"] != "1" || v["previewReady"] != "1" || v["previewURL"] != projectURL+"/releases/tag/"+rc.Tag {
		t.Fatal("selected wrong release or notes", e)
	}
	if _, e = releaseSummary([]releaseDetails{rc, rc}, now); e == nil {
		t.Fatal("ambiguous tag")
	}
	if _, e = releaseSummary([]releaseDetails{bad, draft}, now); e == nil {
		t.Fatal("empty channel")
	}
	rc.Assets = assets[:4]
	v, e = releaseSummary([]releaseDetails{rc, older, stable}, now)
	if e != nil || v["previewReady"] != "" || v["preview"] != rc.Tag || v["stableReady"] != "1" {
		t.Fatal("incomplete release selected")
	}
	if releaseReady(append(assets, assets[2])) {
		t.Fatal("duplicate signature asset")
	}
	stable.Tag = "v99.2.0"
	v, e = releaseSummary([]releaseDetails{rc, stable}, now)
	if e != nil || v["previewURL"] != "" || v["previewSuperseded"] != "1" {
		t.Fatal("obsolete RC selected")
	}
}

func TestPreviewConsentAndCache(t *testing.T) {
	setupLoginTest(t)
	prev, until, cache := submitUpgrade, releaseCache.until, releaseCache.data
	t.Cleanup(func() {
		submitUpgrade = prev
		releaseCache.until = until
		releaseCache.data = cache
		backupBusy.Store(false)
	})
	var sent []string
	submitUpgrade = func(tag string) (string, error) { sent = append(sent, tag); return "1800000000.21", nil }
	const rc = "v99.2.0-rc.8"
	const stable = "v99.1.0"
	releaseCache.until = time.Now().Add(time.Minute)
	releaseCache.data = map[string]string{"stable": stable, "stableReady": "1", "preview": rc, "previewReady": "1"}
	req := map[string]any{"target": rc, "password": policyPass, "backedUp": true}
	post := func(want int) string { return postLoginTest(t, upgradePath, loginToken, req, want).Body.String() }
	post(400)
	req["channel"] = "preview"
	post(400)
	req["previewRisk"] = true
	req["target"] = stable
	post(400)
	req["target"] = rc
	req["channel"] = "latest"
	post(400)
	req["channel"] = "preview"
	req["backedUp"] = false
	post(400)
	req["backedUp"] = true
	req["target"] = "v99.2.0-rc.7"
	post(409)
	req["target"] = rc
	releaseCache.data["stable"] = "v99.2.0"
	post(409)
	releaseCache.data["stable"] = stable
	releaseCache.data["previewReady"] = ""
	post(409)
	releaseCache.data["previewReady"] = "1"
	backupBusy.Store(true)
	post(409)
	backupBusy.Store(false)
	req["password"] = "wrong"
	post(403)
	req["password"] = policyPass
	if len(sent) != 0 {
		t.Fatal("rejected request sent to worker")
	}
	if !strings.Contains(post(200), `"channel":"preview"`) {
		t.Fatal("wrong channel")
	}
	req["target"] = stable
	req["channel"] = "stable"
	post(400)
	req["previewRisk"] = false
	post(200)
	if len(sent) != 2 || sent[0] != rc || sent[1] != stable {
		t.Fatal(sent)
	}
}

func TestPreviewSocketAndHistory(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	ch := make(chan string, 1)
	go func() {
		defer b.Close()
		s, _ := bufio.NewReader(b).ReadString('\n')
		ch <- s
		fmt.Fprintln(b, "1800000000.21")
	}()
	if _, err := sendUpgrade(a, "v3.0.0-rc.1"); err != nil || <-ch != "preview v3.0.0-rc.1\n" {
		t.Fatal(err)
	}
	if _, err := sendUpgrade(a, "v3.0.0-rc.1\n"); err == nil {
		t.Fatal("invalid tag")
	}
	rows := upgradeRows(strings.NewReader("1800000000.21 v3.0.0-rc.1 v3.0.0 done\n1800000000.11 v2.9.2 v3.0.0-rc.1 done\n1800000000.01 v2.9.2 v3.0.0-rc.0 done\n"), time.Unix(1800000005, 0))
	if len(rows) != 2 || rows[1].Target != "v3.0.0-rc.1" {
		t.Fatal(rows)
	}
}

func TestUpgradeBackupSummary(t *testing.T) {
	setupLoginTest(t)
	dir := t.TempDir()
	if recentUpgradeBackup(dir, backupInfo{}).State != "none" {
		t.Fatal("unexpected backup")
	}
	f := filepath.Join(dir, "prompt-20261228T000000Z-1.db.age")
	if err := os.WriteFile(f, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "unrelated.db"), []byte("ignore"), 0600); err != nil {
		t.Fatal(err)
	}
	local := recentUpgradeBackup(dir, backupInfo{Running: true})
	if !local.Encrypted || local.Source != "local" || local.State != "present" || !local.Running {
		t.Fatal(local)
	}
	v := backupInfo{At: local.At + 5, Message: "never echo details", Bytes: 3}
	if recentUpgradeBackup(dir, v).State != "failed" {
		t.Fatal("failed attempt hidden")
	}
	v.File = "auto-20261228T000000Z-1234567812345678.db"
	if recentUpgradeBackup(dir, v).State != "missing" {
		t.Fatal("missing file reported ready")
	}
	if err := os.Mkdir(filepath.Join(privateDir, "snapshots"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(privateDir, "snapshots", v.File), []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	if recentUpgradeBackup(dir, v).State != "checked" {
		t.Fatal("checked summary")
	}
	v.WebDAV = "unverified"
	if recentUpgradeBackup(dir, v).State != "partial" {
		t.Fatal("partial summary")
	}
	if savePrivate(statusFile, v) != nil {
		t.Fatal("fixture")
	}
	w := pwaGET(t, upgradePath, loginToken, "1", 200)
	var result map[string]any
	if json.Unmarshal(w.Body.Bytes(), &result) != nil || result["backup"] == nil || result["environment"] == nil || strings.Contains(w.Body.String(), v.File) || strings.Contains(w.Body.String(), v.Message) {
		t.Fatal("missing status or information leak")
	}
}
