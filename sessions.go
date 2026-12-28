package main

import (
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
)

//go:embed sessions.js
var sessionsJS []byte

// Keep the original three-column sessions table readable by earlier versions.
// IDs are non-credential row references. Never expose the cookie or its digest.
// Old logins survive migration without making up times we did not observe.
const deviceSchema = `
CREATE TABLE IF NOT EXISTS session_devices(
 token BLOB PRIMARY KEY NOT NULL,
 id TEXT NOT NULL UNIQUE DEFAULT (lower(hex(randomblob(16)))),
 label TEXT NOT NULL DEFAULT '',
 kind TEXT NOT NULL DEFAULT '',
 logged_in INTEGER NOT NULL DEFAULT 0,
 seen INTEGER NOT NULL DEFAULT 0
);
CREATE TRIGGER IF NOT EXISTS session_device_add AFTER INSERT ON sessions BEGIN
 INSERT OR REPLACE INTO session_devices(token) VALUES(NEW.token);
END;
CREATE TRIGGER IF NOT EXISTS session_device_remove AFTER DELETE ON sessions BEGIN
 DELETE FROM session_devices WHERE token=OLD.token;
END;
INSERT INTO session_devices(token) SELECT token FROM sessions s WHERE NOT EXISTS
 (SELECT 1 FROM session_devices d WHERE d.token=s.token);`

// User-Agent is a hint, not an authentication factor. Only store fixed labels;
// no raw UA, proxy headers, IP address, location or cross-session fingerprint.
func describeDevice(ua string) (string, string) {
	has := func(s string) bool { return strings.Contains(ua, s) }
	system, kind := "未知系统", "unknown"
	switch {
	case has("iPad") || (has("Macintosh") && has("Mobile/")):
		system, kind = "iPadOS", "tablet"
	case has("iPhone") || has("iPod"):
		system, kind = "iOS", "phone"
	case has("Android"):
		system, kind = "Android", "tablet"
		if has("Mobile") {
			kind = "phone"
		}
	case has("Windows"):
		system, kind = "Windows", "desktop"
	case has("CrOS"):
		system, kind = "ChromeOS", "desktop"
	case has("Macintosh") || has("Mac OS X"):
		system, kind = "macOS", "desktop"
	case has("Linux"):
		system, kind = "Linux", "desktop"
	}
	browser := "其他浏览器"
	switch {
	case has("MicroMessenger/"):
		browser = "微信"
	case has("Edg/") || has("EdgiOS/") || has("EdgA/"):
		browser = "Edge"
	case has("OPR/") || has("OPiOS/"):
		browser = "Opera"
	case has("Firefox/") || has("FxiOS/"):
		browser = "Firefox"
	case has("Chrome/") || has("CriOS/"):
		browser = "Chrome"
	case has("Safari/"):
		browser = "Safari"
	}
	return browser + " · " + system, kind
}

const loginLifetime = 7 * 86400

func startSession(r *http.Request, owner int64, token []byte, now int64) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = insertSession(tx, r, owner, token, now, false); err != nil {
		return err
	}
	return tx.Commit()
}

func insertSession(tx *sql.Tx, r *http.Request, owner int64, token []byte, now int64, recovered bool) error {
	var err error
	// A successful re-login replaces only the same account's supplied cookie.
	if c, e := r.Cookie("__Host-prompt"); e == nil {
		if _, err = tx.Exec(`DELETE FROM sessions WHERE owner=? AND token=?`, owner, digest(c.Value)); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(`INSERT INTO sessions(token,owner,expires) VALUES(?,?,?)`, token, owner, now+loginLifetime); err != nil {
		return err
	}
	label, kind := describeDevice(r.UserAgent())
	if !oneResult(tx.Exec(`UPDATE session_devices SET label=?,kind=?,logged_in=?,seen=? WHERE token=?`, label, kind, now, now, token)) {
		return errors.New("cannot record login")
	}
	var rescued int64
	if recovered {
		rescued = now
	}
	if !oneResult(tx.Exec(`UPDATE session_activity SET last=?,rescued_at=? WHERE token=?`, now, rescued, token)) {
		return errors.New("cannot start idle clock")
	}
	return nil
}

func sessionUser(r *http.Request, token []byte) (user, int64) {
	var u user
	var seen, idle int64
	now := time.Now().Unix()
	if db.QueryRow(`SELECT u.id,u.name,u.admin,d.seen,s.idle FROM valid_sessions s
  JOIN users u ON u.id=s.owner JOIN session_devices d ON d.token=s.token
  WHERE s.token=? AND s.expires>? AND u.disabled=0`, token, now).Scan(&u.ID, &u.Name, &u.Admin, &seen, &idle) != nil {
		return user{}, 0
	}
	// The timer checks authorization only. Never extend the cookie or expiry, and
	// throttle writes even when a gallery view issues many parallel media reads.
	if r.URL.Path != "/api/session" && seen <= now-60 {
		label, kind := describeDevice(r.UserAgent())
		_, _ = db.Exec(`UPDATE session_devices SET seen=?,label=CASE WHEN label='' THEN ? ELSE label END,
   kind=CASE WHEN kind='' THEN ? ELSE kind END WHERE token=? AND seen<=?`, now, label, kind, token, now-60)
	}
	return u, idle
}

type deviceView struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Kind     string `json:"kind"`
	LoggedIn int64  `json:"loggedIn"`
	Seen     int64  `json:"seen"`
	Expires  int64  `json:"expires"`
	Current  bool   `json:"current"`
}

func listDevices(w http.ResponseWriter, u user, token []byte) {
	rows, err := db.Query(`SELECT d.id,d.label,d.kind,d.logged_in,d.seen,s.until,(s.token=?) AS here
  FROM valid_sessions s JOIN session_devices d ON d.token=s.token
  WHERE s.owner=? AND s.expires>? ORDER BY here DESC,d.seen DESC,d.logged_in DESC,d.id`, token, u.ID, time.Now().Unix())
	if err != nil {
		fail(w, 500, "读取登录设备失败")
		return
	}
	defer rows.Close()
	var devices []deviceView
	for rows.Next() {
		var x deviceView
		if rows.Scan(&x.ID, &x.Label, &x.Kind, &x.LoggedIn, &x.Seen, &x.Expires, &x.Current) != nil {
			fail(w, 500, "读取登录设备失败")
			return
		}
		if x.Label == "" {
			x.Label = "升级前的登录"
			x.Kind = "unknown"
		}
		devices = append(devices, x)
	}
	if rows.Err() != nil {
		fail(w, 500, "读取登录设备失败")
		return
	}
	if len(devices) == 0 || !devices[0].Current {
		fail(w, 401, "登录已过期")
		return
	}
	reply(w, map[string]any{"sessions": devices})
}

var deviceID = regexp.MustCompile(`^[0-9a-f]{32}$`)

func manageDevices(w http.ResponseWriter, r *http.Request, u user, token []byte) {
	if r.Header.Get("X-Owner") != fmt.Sprint(u.ID) {
		fail(w, 409, "账号已切换，请刷新页面")
		return
	}
	if r.Method == http.MethodGet {
		listDevices(w, u, token)
		return
	}
	var x struct{ Action, Current, ID string }
	if !parse(w, r, &x, 1024) {
		return
	}
	if !deviceID.MatchString(x.Current) || !((x.Action == "revoke" && deviceID.MatchString(x.ID) && x.ID != x.Current) || (x.Action == "others" && x.ID == "")) {
		fail(w, 400, "请选择其他设备，当前设备请使用退出登录")
		return
	}
	auditAction(w, x.Action)
	tx, err := db.Begin()
	if err != nil {
		fail(w, 500, "读取登录设备失败")
		return
	}
	defer tx.Rollback()
	// Verify the actual caller again inside the same transaction. In particular,
	// another tab might have signed in to the same account since this list loaded.
	now := time.Now().Unix()
	var current string
	err = tx.QueryRow(`SELECT d.id FROM session_devices d JOIN valid_sessions s ON d.token=s.token JOIN users u ON u.id=s.owner
  WHERE s.token=? AND s.owner=? AND s.expires>? AND u.disabled=0`, token, u.ID, now).Scan(&current)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 401, "登录已过期")
		return
	}
	if err != nil {
		fail(w, 500, "读取登录设备失败")
		return
	}
	if x.Current != current {
		fail(w, 409, "登录状态已变化，请刷新列表后重试")
		return
	}
	stmt := `DELETE FROM sessions WHERE owner=? AND token<>? AND expires>? AND token IN (SELECT token FROM valid_sessions)`
	args := []any{u.ID, token, now}
	if x.Action == "revoke" {
		stmt += ` AND token=(SELECT token FROM session_devices WHERE id=?)`
		args = append(args, x.ID)
	}
	res, err := tx.Exec(stmt, args...)
	if err != nil {
		fail(w, 500, "退出失败，请重试")
		return
	}
	n, err := res.RowsAffected()
	if err != nil {
		fail(w, 500, "退出失败，请重试")
		return
	}
	if x.Action == "revoke" && n != 1 {
		fail(w, 409, "这条登录已失效，请刷新列表")
		return
	}
	if tx.Commit() != nil {
		fail(w, 500, "退出失败，请重试")
		return
	}
	reply(w, map[string]int64{"revoked": n})
}
