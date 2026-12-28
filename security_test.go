package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
)

func securityRequest(t *testing.T, owner int, path string, payload any, want int) []byte {
	t.Helper()
	method := "GET"
	if payload != nil {
		method = "POST"
	}
	b, e := json.Marshal(payload)
	if e != nil {
		t.Fatal(e)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(b))
	req.Header.Set("X-Prompt", "1")
	req.Header.Set("X-Owner", fmt.Sprint(owner))
	if owner != 0 {
		token := fmt.Sprintf("policy-fixture-%d", owner)
		req.AddCookie(&http.Cookie{Name: "__Host-prompt", Value: token})
		if _, e := db.Exec(`INSERT OR REPLACE INTO sessions VALUES(?,?,5000000000)`, digest(token), owner); e != nil {
			t.Fatal(e)
		}
	}
	w := httptest.NewRecorder()
	serve(w, req)
	if w.Code != want || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("%s %s: got %d want %d", method, path, w.Code, want)
	}
	return w.Body.Bytes()
}

const policyPass = "fixture-only-not-used-elsewhere"

func policyAdmin(t *testing.T) {
	t.Helper()
	s := random(16)
	if _, err := db.Exec(`UPDATE users SET name='policy-admin',admin=1,salt=?,hash=? WHERE id=2`, s, key(policyPass, s)); err != nil {
		t.Fatal(err)
	}
}
func TestPrivateModeRevokesPublicAccessAndRetainsAlbums(t *testing.T) {
	communityFixture(t)
	policyAdmin(t)
	own(t, changeCommunity{Action: "album", Title: "Private collection", Works: []string{recordID}, WorkRev: 1}, 200)
	var albumID, token string
	if db.QueryRow(`SELECT id FROM albums`).Scan(&albumID) != nil {
		t.Fatal("no album")
	}
	own(t, changeCommunity{Action: "submit", Work: recordID, Rev: 1, WorkRev: 1}, 200)
	id := postID(t)
	adminReview(t, id, "approve", 200)
	own(t, changeCommunity{Action: "shareAlbum", ID: albumID, Rev: 2, WorkRev: 1}, 200)
	if db.QueryRow(`SELECT token FROM albums`).Scan(&token) != nil {
		t.Fatal("album not shared")
	}
	var grant map[string]any
	if json.Unmarshal(securityRequest(t, 1, "/api/shares", map[string]any{"id": recordID, "hours": 1, "rev": 1}, 200), &grant) != nil {
		t.Fatal("no grant")
	}
	link := map[string]any{"token": grant["token"]}
	securityRequest(t, 0, "/api/shared", link, 200)
	if !strings.Contains(getPublic(t, "/", 200), "免登录浏览作品广场") {
		t.Fatal("legacy entry missing")
	}
	cfg := map[string]any{"private": true, "recipient": "", "rev": 0, "password": policyPass, "revoke": true}
	securityRequest(t, 2, "/api/admin/security", cfg, 200)
	for _, route := range []string{"/share/", "/share.js", "/explore/", "/explore.js", "/api/explore", "/api/preview", "/api/shares", "/api/admin/review", "/api/admin/preview"} {
		securityRequest(t, 2, route, nil, 404)
	}
	securityRequest(t, 0, "/api/shared", link, 404)
	securityRequest(t, 1, "/api/shares", map[string]any{}, 404)
	securityRequest(t, 1, "/api/social", map[string]any{}, 404)
	if strings.Contains(getPublic(t, "/", 200), "免登录浏览作品广场") {
		t.Fatal("public link still present")
	}
	own(t, changeCommunity{Action: "shareAlbum", ID: albumID, Rev: 3, WorkRev: 1}, 403)
	own(t, changeCommunity{Action: "submit", Work: recordID, Rev: 3, WorkRev: 1}, 403)
	own(t, changeCommunity{Action: "album", ID: albumID, Title: "Renamed", Works: []string{recordID}, Rev: 3, WorkRev: 1}, 200)
	for _, table := range []string{"works", "albums", "media"} {
		countTest(t, table, 1, 1)
	}
	countTest(t, "showcase", 1, 0)
	countTest(t, "shares", 1, 0)
	state := securityRequest(t, 1, "/api/state", nil, 200)
	if !bytes.Contains(state, []byte(`"private":true`)) || !bytes.Contains(state, []byte(recordID)) {
		t.Fatal("private library unavailable")
	}
	cfg["rev"] = 1
	cfg["private"] = false
	securityRequest(t, 2, "/api/admin/security", cfg, 200)
	securityRequest(t, 0, "/api/shared", link, 404)
	getPublic(t, "/api/explore?album="+token, 404)
	getPublic(t, "/api/preview?post="+id+"&i=0", 404)
}
func TestPolicyRequiresAdminCurrentPasswordRevisionAndConfirmation(t *testing.T) {
	communityFixture(t)
	policyAdmin(t)
	for _, owner := range []int{0, 1} {
		status := 404
		if owner == 0 {
			status = 401
		}
		securityRequest(t, owner, "/api/admin/security", nil, status)
		securityRequest(t, owner, "/api/admin/backup-key", map[string]any{}, status)
	}
	const endpoint = "/api/admin/security"
	cfg := map[string]any{"private": true, "recipient": "", "rev": 0, "password": "wrong"}
	securityRequest(t, 2, endpoint, cfg, 403)
	cfg["password"] = policyPass
	securityRequest(t, 2, endpoint, cfg, 400)
	cfg["revoke"] = true
	cfg["recipient"] = "invalid"
	securityRequest(t, 2, endpoint, cfg, 400)
	var file map[string]string
	if json.Unmarshal(securityRequest(t, 2, "/api/admin/backup-key", map[string]any{}, 200), &file) != nil || !strings.Contains(file["file"], "AGE-SECRET-KEY-") {
		t.Fatal("missing key file")
	}
	cfg["recipient"] = file["recipient"]
	securityRequest(t, 2, endpoint, cfg, 200)
	securityRequest(t, 2, endpoint, cfg, 409)
	v := securityRequest(t, 2, endpoint, nil, 200)
	if !bytes.Contains(v, []byte(file["recipient"])) || bytes.Contains(v, []byte("SECRET-KEY")) {
		t.Fatal("expected public key only")
	}
	cfg["rev"] = 1
	cfg["recipient"] = ""
	securityRequest(t, 2, endpoint, cfg, 400)
	cfg["plain"] = true
	securityRequest(t, 2, endpoint, cfg, 200)
}
func testRecipient(t *testing.T) *age.X25519Identity {
	t.Helper()
	k, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`UPDATE security_settings SET recipient=?,rev=rev+1`, k.Recipient().String()); err != nil {
		t.Fatal(err)
	}
	return k
}
func TestEncryptedRemoteCopiesAndRecovery(t *testing.T) {
	f, d := davSetup(t)
	id := testRecipient(t)
	cfg := storageConfig{Endpoint: "https://storage.example.invalid", Bucket: "private-art", Access: "example", Secret: "test-fixture-only", Region: "auto", Remote: true, Originals: true, Keep: 2, WebDAV: d}
	if e := savePrivate("storage.json", cfg); e != nil {
		t.Fatal(e)
	}
	raw := bytes.Repeat([]byte("private artwork data"), 12000)
	mediaID := strings.Repeat("a", 32)
	if e := storeOriginal(t.Context(), 1, mediaID, "image/png", raw, []byte("small thumb"), 42); e != nil {
		t.Fatal(e)
	}
	v := performBackup(cfg)
	if !v.Encrypted || !strings.HasSuffix(v.File, ".db.age") || v.WebDAV != "verified" {
		t.Fatal(v.Message)
	}
	path := filepath.Join(privateDir, "snapshots", v.File)
	local, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(local, []byte("age-encryption.org/v1")) || bytes.Contains(local, raw) || !bytes.Equal(local, f.files[v.File]) || !bytes.Equal(local, f.s3["/private-art/prompt/v1/backups/"+v.File]) || checksum(local) != v.SHA256 {
		t.Fatalf("snapshot copies disagree: age header=%t, contains raw=%t, WebDAV=%t S3=%t SHA=%t; status %s", bytes.HasPrefix(local, []byte("age-encryption.org/v1")), bytes.Contains(local, raw), bytes.Equal(local, f.files[v.File]), bytes.Equal(local, f.s3["/private-art/prompt/v1/backups/"+v.File]), checksum(local) == v.SHA256, v.Message)
	}
	dest := filepath.Join(t.TempDir(), "restored.db")
	if err := recoverSnapshot(path, dest, strings.NewReader("# age key\n"+id.String()+"\n")); err != nil {
		t.Fatal(err)
	}
	if err := recoverSnapshot(path, dest, strings.NewReader(id.String())); err == nil {
		t.Fatal("overwrote destination")
	}
	restored, e := sql.Open("sqlite", filepath.ToSlash(dest))
	if e != nil {
		t.Fatal(e)
	}
	defer restored.Close()
	var got []byte
	var live int
	if restored.QueryRow(`SELECT original FROM media WHERE id=?`, mediaID).Scan(&got) != nil || !bytes.Equal(got, raw) {
		t.Fatal("missing cloud original")
	}
	if restored.QueryRow(`SELECT (SELECT count(*) FROM sessions)+(SELECT count(*) FROM shares)+(SELECT count(*) FROM cloud_media)`).Scan(&live) != nil || live != 0 {
		t.Fatal("unexpected restored grants")
	}
	b, _ := os.ReadFile(dest)
	if bytes.Contains(b, []byte(id.String())) || bytes.Contains(b, []byte(d.Password)) {
		t.Fatal("unexpected credential")
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Fatal("leftover files")
	}
}
func TestEncryptedSnapshotsFailClosedAndRotate(t *testing.T) {
	cloudFixture(t)
	dir := t.TempDir()
	key := testRecipient(t)
	a, err := makeSnapshot(filepath.Join(dir, "one.db"))
	if err != nil {
		t.Fatal(err)
	}
	newKey := testRecipient(t)
	b, err := makeSnapshot(filepath.Join(dir, "two.db"))
	if err != nil {
		t.Fatal(err)
	}
	if checkSnapshot(a, strings.NewReader(key.String())) != nil || checkSnapshot(b, strings.NewReader(newKey.String())) != nil {
		t.Fatal("matching recovery failed")
	}
	dest := filepath.Join(dir, "must-not-exist.db")
	if recoverSnapshot(a, dest, strings.NewReader(newKey.String())) == nil {
		t.Fatal("wrong recovery file accepted")
	}
	data, err := os.ReadFile(b)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(b, data[:len(data)-1], 0600); err != nil {
		t.Fatal(err)
	}
	if recoverSnapshot(b, dest, strings.NewReader(newKey.String())) == nil {
		t.Fatal("incomplete input accepted")
	}
	if _, err = db.Exec(`UPDATE security_settings SET recipient='broken'`); err != nil {
		t.Fatal(err)
	}
	if _, err = makeSnapshot(dest); err == nil {
		t.Fatal("invalid policy must not create a plaintext backup")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 {
		t.Fatal("failed operation left a snapshot")
	}
}
func TestScheduledEncryptedBackupAndMixedRetention(t *testing.T) {
	f, d := davSetup(t)
	old := performBackup(storageConfig{Keep: 1})
	if old.File == "" || old.Encrypted {
		t.Fatal("legacy snapshot")
	}
	testRecipient(t)
	cfg := storageConfig{Keep: 1, WebDAV: d, Hours: 6, Since: time.Now().Unix() - 22000}
	if err := savePrivate("storage.json", cfg); err != nil {
		t.Fatal(err)
	}
	if !launchBackup(false, 0) {
		t.Fatal("not launched")
	}
	for i := 0; i < 500 && backupBusy.Load(); i++ {
		time.Sleep(20 * time.Millisecond)
	}
	v := backupStatus(cfg)
	if v.Running || !v.Encrypted || v.WebDAV != "verified" || len(f.files[v.File]) == 0 || launchBackup(false, 0) {
		t.Fatal("unexpected scheduled result")
	}
	entries, _ := os.ReadDir(filepath.Join(privateDir, "snapshots"))
	if len(entries) != 1 || entries[0].Name() != v.File {
		t.Fatal("retention should count both file types")
	}
}
func TestLegacyRestoreKeepsPrivacyAndRecipient(t *testing.T) {
	cloudFixture(t)
	legacy := filepath.Join(t.TempDir(), "old.db")
	if err := writeSnapshot(legacy); err != nil {
		t.Fatal(err)
	}
	d, _ := sql.Open("sqlite", filepath.ToSlash(legacy))
	if _, e := d.Exec(`DROP TABLE security_settings`); e != nil {
		t.Fatal(e)
	}
	d.Close()
	id := testRecipient(t)
	if _, e := db.Exec(`UPDATE security_settings SET private=1`); e != nil {
		t.Fatal(e)
	}
	if e := os.MkdirAll(privateDir, 0700); e != nil {
		t.Fatal(e)
	}
	if _, e := db.Exec(`VACUUM INTO ?`, filepath.ToSlash(filepath.Join(privateDir, "prompt.db"))); e != nil {
		t.Fatal(e)
	}
	if err := prepareRestore(legacy); err != nil {
		t.Fatal(err)
	}
	d, _ = sql.Open("sqlite", filepath.ToSlash(legacy))
	defer d.Close()
	p, e := readPolicy(d)
	if e != nil || !p.Private || p.Recipient != id.Recipient().String() {
		t.Fatal("security settings downgraded")
	}
}
