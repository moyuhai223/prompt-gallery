package main

import (
	"bytes"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func deviceFixture(t *testing.T, owner int64, token, agent string, now int64) string {
	t.Helper()
	req := httptest.NewRequest("POST", "/api/login", nil)
	req.Header.Set("User-Agent", agent)
	if err := startSession(req, owner, digest(token), now); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := db.QueryRow(`SELECT id FROM session_devices WHERE token=?`, digest(token)).Scan(&id); err != nil || !deviceID.MatchString(id) {
		t.Fatal("missing session reference", err)
	}
	return id
}
func deviceList(t *testing.T, token string) []deviceView {
	t.Helper()
	rec := pwaGET(t, "/api/sessions", token, "1", 200)
	body := rec.Body.String()
	for _, s := range []string{token, hex.EncodeToString(digest(token)), "token", "User-Agent", "raw-device-details", "192.0.2.1"} {
		if strings.Contains(body, s) {
			t.Fatal("unexpected private metadata")
		}
	}
	var result struct{ Sessions []deviceView }
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result.Sessions
}
func changeDevice(t *testing.T, token, action, current, id string, want int) int {
	t.Helper()
	b, err := json.Marshal(map[string]string{"action": action, "current": current, "id": id})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/api/sessions", bytes.NewReader(b))
	r.Header.Set("X-Owner", "1")
	r.Header.Set("X-Prompt", "1")
	r.AddCookie(&http.Cookie{Name: "__Host-prompt", Value: token})
	w := httptest.NewRecorder()
	serve(w, r)
	if w.Code != want || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("session action %s: got %d, want %d", action, w.Code, want)
	}
	if want != 200 {
		return 0
	}
	var out struct{ Revoked int }
	if err = json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Revoked
}
func TestDeviceListIsPrivateAndOrdered(t *testing.T) {
	archiveSetup(t)
	now := time.Now().Unix()
	a := deviceFixture(t, 1, "local-cookie", "Windows Chrome/122.0 Edg/120.0 raw-device-details", now-30)
	deviceFixture(t, 1, "earlier-cookie", "Android Mobile Chrome/120.0", now-20)
	b := deviceFixture(t, 1, "newer-cookie", "iPhone Version/18.0 Safari/605.1", now-10)
	deviceFixture(t, 1, "expired-cookie", "Windows Firefox/138.0", now-loginLifetime-1)
	deviceFixture(t, 2, "other-owner", "iPad Safari/12.0", now)
	pwaGET(t, "/api/sessions", "", "1", 401)
	pwaGET(t, "/api/sessions", "local-cookie", "2", 409)
	pwaGET(t, "/api/sessions", "local-cookie", "", 409)
	list := deviceList(t, "local-cookie")
	if len(list) != 3 || !list[0].Current || list[0].ID != a || list[0].Label != "Edge · Windows" || list[0].Kind != "desktop" || list[1].Current || list[1].ID != b || list[1].Label != "Safari · iOS" || list[1].Kind != "phone" || list[2].Label != "Chrome · Android" || list[0].LoggedIn != now-30 || list[0].Expires != now-30+loginLifetime {
		t.Fatal("wrong order, account, label or time")
	}
	// A UI reference is never a session credential.
	pwaGET(t, "/api/state", a, "1", 401)
	pwaGET(t, "/api/session", "expired-cookie", "1", 401)
}
func TestDeviceLogoutScopedAndCurrentPreserved(t *testing.T) {
	archiveSetup(t)
	now := time.Now().Unix()
	me := deviceFixture(t, 1, "caller-key", "Windows Chrome/140", now)
	other := deviceFixture(t, 1, "another-key", "Android Mobile Chrome/140", now)
	deviceFixture(t, 1, "third-key", "Linux Firefox/140", now)
	foreign := deviceFixture(t, 2, "foreign-key", "Macintosh Safari/18", now)
	changeDevice(t, "caller-key", "revoke", me, me, 400)
	changeDevice(t, "caller-key", "revoke", me, foreign, 409)
	changeDevice(t, "caller-key", "revoke", me, "", 400)
	changeDevice(t, "caller-key", "others", me, foreign, 400)
	changeDevice(t, "caller-key", "others", other, "", 409)
	changeDevice(t, "caller-key", "all", me, "", 400)
	if len(deviceList(t, "caller-key")) != 3 {
		t.Fatal("invalid request changed state")
	}
	if changeDevice(t, "caller-key", "revoke", me, other, 200) != 1 {
		t.Fatal("wrong revoke count")
	}
	changeDevice(t, "caller-key", "revoke", me, other, 409)
	for _, p := range []string{"/api/state", "/media/" + imgID, "/media/" + imgID + "?thumb=1"} {
		pwaGET(t, p, "another-key", "1", 401)
		pwaGET(t, p, "caller-key", "1", 200)
		pwaGET(t, p, "third-key", "1", 200)
	}
	if changeDevice(t, "caller-key", "others", me, "", 200) != 1 || changeDevice(t, "caller-key", "others", me, "", 200) != 0 {
		t.Fatal("non-idempotent bulk operation")
	}
	pwaGET(t, "/api/session", "third-key", "1", 401)
	pwaGET(t, "/api/session", "caller-key", "1", 204)
	pwaGET(t, "/api/session", "foreign-key", "2", 204)
	if len(deviceList(t, "caller-key")) != 1 {
		t.Fatal("wrong device count")
	}
}
func TestDeviceActivityThrottledAndReadOnlyCheck(t *testing.T) {
	archiveSetup(t)
	now := time.Now().Unix()
	start := now - 500
	deviceFixture(t, 1, "active-key", "Linux Firefox/130", start)
	pwaGET(t, "/api/session", "active-key", "1", 204)
	var seen int64
	readSeen := func() int64 {
		t.Helper()
		if err := db.QueryRow("SELECT seen FROM session_devices").Scan(&seen); err != nil {
			t.Fatal(err)
		}
		return seen
	}
	if readSeen() != start {
		t.Fatal("probe must not count as use")
	}
	pwaGET(t, "/api/state", "active-key", "1", 200)
	if readSeen() < now {
		t.Fatal("activity not updated")
	}
	if _, err := db.Exec("UPDATE session_devices SET seen=?", now-5); err != nil {
		t.Fatal(err)
	}
	list := deviceList(t, "active-key")
	if len(list) != 1 || list[0].Seen != now-5 || list[0].Expires != start+loginLifetime || list[0].Label != "Firefox · Linux" {
		t.Fatal("write throttling or absolute lifetime changed")
	}
}
func TestDeviceOldSessionMigrationAndRestart(t *testing.T) {
	file := filepath.Join(t.TempDir(), "old.db")
	legacy, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = legacy.Exec(schema+`INSERT INTO users(id,name,salt,hash) VALUES(1,'owner',x'00',x'00'); INSERT INTO sessions VALUES(?,1,5000000000),(?,1,5000000000);`, digest("migrating-key"), digest("old-other-key")); err != nil {
		t.Fatal(err)
	}
	legacy.Close()
	if err = setup(file); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	list := deviceList(t, "migrating-key")
	if len(list) != 2 || list[0].LoggedIn != 0 || list[0].Seen <= 0 || list[1].LoggedIn != 0 || list[1].Seen != 0 || list[1].Label != "升级前的登录" {
		t.Fatal("migration lost login or invented history")
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if err = setup(file); err != nil {
		t.Fatal(err)
	}
	after := deviceList(t, "migrating-key")
	if len(after) != 2 || list[0].ID != after[0].ID || list[1].ID != after[1].ID {
		t.Fatal("unstable device ID")
	}
	changeDevice(t, "migrating-key", "revoke", after[0].ID, after[1].ID, 200)
	pwaGET(t, "/api/session", "old-other-key", "1", 401)
}
func TestDeviceCleanupAndPortableSnapshot(t *testing.T) {
	archiveSetup(t)
	now := time.Now().Unix()
	deviceFixture(t, 1, "cleanup-key", "Android Mobile Chrome/128", now)
	deviceFixture(t, 2, "other-key", "Windows Firefox/140", now)
	if _, err := db.Exec(`UPDATE users SET admin=1 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "portable.db")
	if err := writeSnapshot(path); err != nil {
		t.Fatal(err)
	}
	snapshot, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	count := func(d *sql.DB, want int) {
		t.Helper()
		var n int
		if err := d.QueryRow(`SELECT (SELECT COUNT(*) FROM sessions)+(SELECT COUNT(*) FROM session_devices)`).Scan(&n); err != nil || n != want {
			t.Fatalf("login and device rows: %d, want %d: %v", n, want, err)
		}
	}
	count(snapshot, 0)
	count(db, 4)
	if _, err = db.Exec(`DELETE FROM sessions WHERE owner=2`); err != nil {
		t.Fatal(err)
	}
	count(db, 2)
	r := httptest.NewRequest("POST", "/api/logout", strings.NewReader("{}"))
	r.AddCookie(&http.Cookie{Name: "__Host-prompt", Value: "cleanup-key"})
	r.Header.Set("X-Prompt", "1")
	r.Header.Set("X-Owner", "1")
	w := httptest.NewRecorder()
	serve(w, r)
	if w.Code != 200 {
		t.Fatal("logout failed")
	}
	count(db, 0)
}
func TestDeviceLoginReplacementAtomic(t *testing.T) {
	archiveSetup(t)
	now := time.Now().Unix()
	deviceFixture(t, 1, "previous-key", "Windows Chrome/129", now)
	deviceFixture(t, 2, "foreign-key", "Linux Firefox/140", now)
	r := httptest.NewRequest("POST", "/api/login", nil)
	r.AddCookie(&http.Cookie{Name: "__Host-prompt", Value: "previous-key"})
	if err := startSession(r, 1, digest("replacement-key"), now); err != nil {
		t.Fatal(err)
	}
	pwaGET(t, "/api/session", "previous-key", "1", 401)
	pwaGET(t, "/api/session", "foreign-key", "2", 204)
	r.Header.Set("Cookie", "__Host-prompt=replacement-key")
	if _, err := db.Exec(`CREATE TRIGGER fail_device_save BEFORE UPDATE ON session_devices BEGIN SELECT RAISE(ABORT,'test failure'); END;`); err != nil {
		t.Fatal(err)
	}
	if err := startSession(r, 1, digest("not-saved"), now); err == nil {
		t.Fatal("expected simulated rollback")
	}
	pwaGET(t, "/api/session", "replacement-key", "1", 204)
	pwaGET(t, "/api/session", "not-saved", "1", 401)
	countTest(t, "sessions", 1, 1)
}
