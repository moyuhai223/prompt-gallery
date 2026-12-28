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

	"github.com/pquerna/otp/totp"
)

const loginName = "local-tester"
const loginToken = "fixture-device-one"
const loginRoute = "/api/login-security"

func setupLoginTest(t *testing.T) {
	t.Helper()
	dir := privateDir
	privateDir = t.TempDir()
	oldAttempts := attempts
	attempts = map[string][]time.Time{}
	if err := setup(filepath.Join(privateDir, "prompt.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Close()
		privateDir = dir
		attempts = oldAttempts
		passLock.Lock()
		delete(enrollments, 1)
		passLock.Unlock()
	})
	if err := create(loginName, policyPass, true); err != nil {
		t.Fatal(err)
	}
	if err := create("member", policyPass, false); err != nil {
		t.Fatal(err)
	}
	deviceFixture(t, 1, loginToken, "Windows Chrome/130", time.Now().Unix())
}
func postLoginTest(t *testing.T, path, token string, payload any, want int) *httptest.ResponseRecorder {
	t.Helper()
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", path, bytes.NewReader(b))
	req.Header.Set("X-Owner", "1")
	req.Header.Set("X-Prompt", "1")
	if token != "" {
		req.AddCookie(&http.Cookie{Name: "__Host-prompt", Value: token})
	}
	w := httptest.NewRecorder()
	serve(w, req)
	if w.Code != want || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("POST %s status %d want %d", path, w.Code, want)
	}
	if want != 200 && w.Header().Get("Set-Cookie") != "" {
		t.Fatal("unexpected cookie")
	}
	return w
}
func factorTest(t *testing.T, token, action, code string, want int) *httptest.ResponseRecorder {
	t.Helper()
	return postLoginTest(t, loginRoute, token, map[string]string{"action": action, "password": policyPass, "code": code}, want)
}
func tryLoginTest(t *testing.T, code string, want int) *httptest.ResponseRecorder {
	t.Helper()
	return postLoginTest(t, "/api/login", "", map[string]string{"name": strings.ToUpper(loginName), "password": policyPass, "code": code}, want)
}
func beginTest(t *testing.T) string {
	t.Helper()
	w := factorTest(t, loginToken, "begin", "", 200)
	var result struct{ Secret, QR string }
	if json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result.Secret) != 32 || !strings.HasPrefix(result.QR, "data:image/png;base64,") {
		t.Fatal("expected a local enrollment QR")
	}
	return result.Secret
}
func codesTest(t *testing.T, w *httptest.ResponseRecorder) []string {
	t.Helper()
	var result struct {
		Enabled bool
		Codes   []string
	}
	if json.Unmarshal(w.Body.Bytes(), &result) != nil || !result.Enabled || len(result.Codes) != 8 {
		t.Fatal("missing one-time codes")
	}
	seen := map[string]bool{}
	for _, c := range result.Codes {
		if len(c) != 32 || seen[c] {
			t.Fatal("invalid recovery set")
		}
		seen[c] = true
	}
	return result.Codes
}
func enableTest(t *testing.T) (string, string, []string) {
	t.Helper()
	secret := beginTest(t)
	code, err := totp.GenerateCode(secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return secret, code, codesTest(t, factorTest(t, loginToken, "enable", code, 200))
}
func testExecP1(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatal(err)
	}
}
func testValueP1(t *testing.T, q string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestLoginSecurityIdlePerDevice(t *testing.T) {
	setupLoginTest(t)
	now := time.Now().Unix()
	deviceFixture(t, 1, "sibling", "", now)
	deviceFixture(t, 2, "foreign", "", now)
	pwaGET(t, loginRoute, loginToken, "2", 409)
	pwaGET(t, loginRoute, "", "1", 401)
	if r := pwaGET(t, "/api/session", loginToken, "1", 204); r.Header().Get("X-Idle-Seconds") != "0" {
		t.Fatal("default idle")
	}
	for _, v := range []int{-1, 1, 901, 43201} {
		postLoginTest(t, loginRoute, loginToken, map[string]any{"action": "idle", "password": policyPass, "idle": v}, 400)
	}
	postLoginTest(t, loginRoute, loginToken, map[string]any{"action": "idle", "password": "incorrect", "idle": 900}, 403)
	pwaGET(t, "/api/session", "sibling", "1", 204)
	for _, v := range []int{1800, 3600, 14400, 43200, 0, 900} {
		postLoginTest(t, loginRoute, loginToken, map[string]any{"action": "idle", "password": policyPass, "idle": v}, 200)
		if pwaGET(t, "/api/session", loginToken, "1", 204).Header().Get("X-Idle-Seconds") != fmt.Sprint(v) {
			t.Fatal("idle option not applied")
		}
	}
	pwaGET(t, "/api/session", "sibling", "1", 401)
	pwaGET(t, "/api/session", "foreign", "2", 204)
	deviceFixture(t, 1, "another", "", now)
	expires := testValueP1(t, `SELECT expires FROM sessions WHERE token=?`, digest(loginToken))
	testExecP1(t, `UPDATE session_activity SET last=? WHERE token=?`, now-650, digest(loginToken))
	for _, path := range []string{"/api/state", "/api/sessions", loginRoute, "/app.js"} {
		pwaGET(t, path, loginToken, "1", 200)
	}
	pwaGET(t, "/api/session", loginToken, "1", 204)
	if testValueP1(t, `SELECT last FROM session_activity WHERE token=?`, digest(loginToken)) != now-650 {
		t.Fatal("background read counted as input")
	}
	postLoginTest(t, "/api/activity", loginToken, nil, 200)
	if testValueP1(t, `SELECT last FROM session_activity WHERE token=?`, digest(loginToken)) < now || testValueP1(t, `SELECT expires FROM sessions WHERE token=?`, digest(loginToken)) != expires {
		t.Fatal("incorrect idle extension")
	}
	testExecP1(t, `UPDATE session_activity SET last=unixepoch()-900 WHERE token=?`, digest("another"))
	if len(deviceList(t, loginToken)) != 1 {
		t.Fatal("stale login listed")
	}
	for _, p := range []string{"/api/session", "/api/state", "/media/" + imgID, "/media/" + imgID + "?thumb=1", loginRoute} {
		pwaGET(t, p, "another", "1", 401)
	}
	postLoginTest(t, "/api/activity", "another", nil, 401)
	w := httptest.NewRecorder()
	markActive(w, user{ID: 1}, digest("another"))
	if w.Code != 401 {
		t.Fatal("late update revived session")
	}
	testExecP1(t, `UPDATE sessions SET expires=unixepoch() WHERE token=?`, digest(loginToken))
	postLoginTest(t, "/api/activity", loginToken, nil, 401)
}
func TestLoginSecurityPendingBoundToSession(t *testing.T) {
	setupLoginTest(t)
	deviceFixture(t, 1, "other-login", "", time.Now().Unix())
	secret := beginTest(t)
	code, _ := totp.GenerateCode(secret, time.Now())
	factorTest(t, "other-login", "enable", code, 409)
	factorTest(t, loginToken, "enable", "invalid", 403)
	if testValueP1(t, "SELECT count(*) FROM login_policy") != 0 {
		t.Fatal("pending activated")
	}
	passLock.Lock()
	enrollments[1].expires = time.Now().Add(-time.Minute)
	passLock.Unlock()
	factorTest(t, loginToken, "enable", code, 409)
	if tryLoginTest(t, "", 200).Header().Get("Set-Cookie") == "" {
		t.Fatal("incomplete enrollment locked out owner")
	}
}
func TestLoginSecurityPasswordChallengeReplayAndRotation(t *testing.T) {
	setupLoginTest(t)
	now := time.Now().Unix()
	deviceFixture(t, 1, "preexisting", "", now)
	deviceFixture(t, 2, "untouched", "", now)
	secret, first, codes := enableTest(t)
	pwaGET(t, "/api/session", "preexisting", "1", 401)
	pwaGET(t, "/api/session", "untouched", "2", 204)
	body := pwaGET(t, loginRoute, loginToken, "1", 200).Body.String()
	if strings.Contains(body, secret) || strings.Contains(body, codes[0]) || !strings.Contains(body, `"remaining":8`) {
		t.Fatal("unexpected security response")
	}
	var box []byte
	if db.QueryRow("SELECT secret FROM login_policy WHERE owner=1").Scan(&box) != nil || bytes.Contains(box, []byte(secret)) {
		t.Fatal("expected sealed factor")
	}
	if _, err := openFactor("member", box); err == nil {
		t.Fatal("wrong owner accepted")
	}
	factorTest(t, loginToken, "begin", "", 409)
	challenge := tryLoginTest(t, "", 200)
	if challenge.Header().Get("Set-Cookie") != "" || !strings.Contains(challenge.Body.String(), `"requiresOTP":true`) {
		t.Fatal("expected second step only")
	}
	tryLoginTest(t, first, 401)
	tryLoginTest(t, "not a code", 401)
	if testValueP1(t, `SELECT count(*) FROM sessions WHERE owner=1`) != 1 {
		t.Fatal("unverified cookie")
	}
	rotated := codesTest(t, factorTest(t, loginToken, "rotate", codes[0], 200))
	tryLoginTest(t, codes[1], 401)
	// Simulate an interrupted session insert; consumption must roll back with it.
	testExecP1(t, `CREATE TRIGGER fail_login BEFORE INSERT ON sessions BEGIN SELECT RAISE(ABORT,'test rollback'); END;`)
	tryLoginTest(t, rotated[0], 500)
	testExecP1(t, `DROP TRIGGER fail_login`)
	w := tryLoginTest(t, rotated[0], 200)
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || !cookies[0].Secure {
		t.Fatal("missing secure session")
	}
	tryLoginTest(t, rotated[0], 401)
	factorTest(t, loginToken, "disable", "", 403)
	factorTest(t, cookies[0].Value, "disable", "", 200)
	pwaGET(t, "/api/session", loginToken, "1", 401)
	if tryLoginTest(t, "", 200).Header().Get("Set-Cookie") == "" || testValueP1(t, "SELECT count(*) FROM auth_recovery") != 0 {
		t.Fatal("disable did not clear credentials")
	}
}
func TestLoginSecurityClockAndThrottling(t *testing.T) {
	setupLoginTest(t)
	secret, _, _ := enableTest(t)
	current := time.Unix(1800000000, 0)
	for _, offset := range []int{-2, -1, 0, 1, 2} {
		expected := current.Add(time.Duration(offset) * 30 * time.Second)
		code, _ := totp.GenerateCode(secret, expected)
		n := checkStep(secret, code, current, 0)
		if offset > 1 || offset < -1 {
			if n != 0 {
				t.Fatal("outside accepted steps")
			}
		} else if n != expected.Unix()/30 || checkStep(secret, code, current, n) != 0 {
			t.Fatal("step or replay check")
		}
	}
	for i := 0; i < 8; i++ {
		tryLoginTest(t, "", 200)
		tryLoginTest(t, "bad", 401)
	}
	tryLoginTest(t, "", 429)
}
func TestLoginSecurityMissingKeyAndShortRecoveryWindow(t *testing.T) {
	setupLoginTest(t)
	secret, _, codes := enableTest(t)
	if err := os.Rename(filepath.Join(privateDir, "totp.key"), filepath.Join(privateDir, "saved")); err != nil {
		t.Fatal(err)
	}
	testExecP1(t, `UPDATE login_policy SET last_step=0`)
	code, _ := totp.GenerateCode(secret, time.Now())
	tryLoginTest(t, code, 401)
	if _, err := os.Stat(filepath.Join(privateDir, "totp.key")); !os.IsNotExist(err) {
		t.Fatal("should never silently regenerate a missing key")
	}
	w := tryLoginTest(t, codes[0], 200)
	token := w.Result().Cookies()[0].Value
	testExecP1(t, `UPDATE session_activity SET rescued_at=unixepoch()-300 WHERE token=?`, digest(token))
	factorTest(t, token, "disable", "", 403)
	factorTest(t, token, "disable", codes[1], 200)
}
func TestLoginSecuritySnapshotAndRestore(t *testing.T) {
	setupLoginTest(t)
	postLoginTest(t, loginRoute, loginToken, map[string]any{"action": "idle", "password": policyPass, "idle": 1800}, 200)
	_, _, codes := enableTest(t)
	legacy := filepath.Join(t.TempDir(), "snapshot.db")
	if err := writeSnapshot(legacy); err != nil {
		t.Fatal(err)
	}
	staged, err := sql.Open("sqlite", filepath.ToSlash(legacy))
	if err != nil {
		t.Fatal(err)
	}
	defer staged.Close()
	var n int
	for _, table := range []string{"login_policy", "auth_recovery", "sessions", "session_devices", "session_activity"} {
		if staged.QueryRow(`SELECT count(*) FROM `+table).Scan(&n) != nil || n != 0 {
			t.Fatal("snapshot included " + table)
		}
	}
	if _, err = staged.Exec(`DROP VIEW valid_sessions;DROP TABLE login_policy;DROP TABLE auth_recovery; DROP TRIGGER activity_add; DROP TRIGGER activity_remove;DROP TABLE session_activity;UPDATE users SET id=7 WHERE id=1;`); err != nil {
		t.Fatal(err)
	}
	tryLoginTest(t, codes[0], 200)
	if err = prepareRestore(legacy); err != nil {
		t.Fatal(err)
	}
	var box []byte
	if staged.QueryRow(`SELECT secret FROM login_policy WHERE owner=7 AND idle=1800`).Scan(&box) != nil {
		t.Fatal("lost policy")
	}
	if _, err = openFactor(loginName, box); err != nil {
		t.Fatal("unusable factor")
	}
	if staged.QueryRow(`SELECT count(*) FROM auth_recovery WHERE owner=7 AND hashed<>?`, digest(codes[0])).Scan(&n) != nil || n != 7 {
		t.Fatal("wrong restored recovery set")
	}
	if staged.QueryRow(`SELECT count(*) FROM auth_recovery WHERE hashed=?`, digest(codes[0])).Scan(&n) != nil || n != 0 {
		t.Fatal("consumed code restored")
	}
	if _, err = staged.Exec(`UPDATE users SET name='not-the-owner' WHERE id=7`); err != nil {
		t.Fatal(err)
	}
	if prepareRestore(legacy) == nil {
		t.Fatal("unsafe restore without matching account")
	}
}
