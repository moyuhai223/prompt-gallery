package main

import (
	"database/sql"
	_ "embed"
	"fmt"
	"log"
	"net/http"
	"strconv"
)

//go:embed audit.js
var auditJS []byte

// Installation-local operational history, not an immutable external audit trail.
// No request or response bodies, IP, names, URLs, filenames, headers or key material.
const auditSchema = `
CREATE TABLE IF NOT EXISTS security_audit(
 id INTEGER PRIMARY KEY AUTOINCREMENT,at INTEGER NOT NULL,actor INTEGER NOT NULL,
 kind TEXT NOT NULL,event TEXT NOT NULL,result TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS audit_time ON security_audit(at);
CREATE TRIGGER IF NOT EXISTS audit_limit AFTER INSERT ON security_audit BEGIN
 DELETE FROM security_audit WHERE id<=NEW.id-2000;
 DELETE FROM security_audit WHERE at<unixepoch()-7776000;
END;`
const clearAudit = `DELETE FROM security_audit; DELETE FROM sqlite_sequence WHERE name='security_audit';`

// Fixed vocabulary only. Unknown request fields must never become an audit value.
var auditKinds = map[string]string{
	"login": "access", "logout": "access", "second_step": "access", "otp_login": "access", "recovery_login": "access", "revoke": "access", "others": "access", "devices": "access",
	"login_policy": "account", "idle": "account", "begin": "account", "enable": "account", "disable": "account", "rotate": "account", "password": "account", "users": "account", "user_create": "account", "user_disable": "account", "user_enable": "account", "user_reset": "account", "local_reset": "account",
	"compact_db": "admin", "upgrade_request": "admin", "privacy": "admin", "private_on": "admin", "private_off": "admin", "site": "admin", "storage": "admin", "ai": "admin", "key_generated": "admin", "key_enable": "admin", "key_rotate": "admin", "key_disable": "admin",
	"backup_request": "backup", "manual_backup": "backup", "scheduled_backup": "backup", "cli_backup": "backup", "restore_prepared": "backup",
}
var auditResults = map[string]bool{"ok": true, "failed": true, "limited": true, "pending": true, "partial": true}
var auditRoutes = map[string]string{
	"/api/login": "login", "/api/logout": "logout", "/api/sessions": "devices", "/api/login-security": "login_policy", "/api/password": "password", "/api/users": "users",
	"/api/admin/draw-storage": "compact_db", "/api/admin/upgrade": "upgrade_request", "/api/admin/security": "privacy", "/api/admin/storage": "storage", "/api/admin/ai": "ai", "/api/admin": "site", "/api/admin/backup-key": "key_generated", "/api/admin/backup": "backup_request",
}

type auditDB interface {
	Exec(string, ...any) (sql.Result, error)
}

func writeAudit(d auditDB, actor int64, event, result string) {
	kind, ok := auditKinds[event]
	if !ok || !auditResults[result] || actor < 0 {
		return
	}
	// Coalesce rate-limit denials (including concurrent attempts) for one minute.
	_, err := d.Exec(`INSERT INTO security_audit(at,actor,kind,event,result)
 SELECT unixepoch(),?,?,?,? WHERE ?<>'limited' OR NOT EXISTS
 (SELECT 1 FROM security_audit WHERE event=? AND actor=? AND result='limited' AND at>unixepoch()-60)`, actor, kind, event, result, result, event, actor)
	if err != nil {
		log.Print("audit: 无法保存安全事件，请检查数据库状态")
	}
}

type auditResponse struct {
	http.ResponseWriter
	actor  int64
	event  string
	status int
}

func (a *auditResponse) WriteHeader(status int) {
	if a.status == 0 {
		a.status = status
	}
	a.ResponseWriter.WriteHeader(status)
}
func (a *auditResponse) Write(b []byte) (int, error) {
	if a.status == 0 {
		a.status = http.StatusOK
	}
	return a.ResponseWriter.Write(b)
}
func (a *auditResponse) Unwrap() http.ResponseWriter { return a.ResponseWriter }
func (a *auditResponse) finish() {
	result := "failed"
	switch {
	case a.status == http.StatusTooManyRequests:
		result = "limited"
	case a.status >= 200 && a.status < 300:
		result = "ok"
		if a.event == "second_step" {
			result = "pending"
		}
	}
	writeAudit(db, a.actor, a.event, result)
}
func auditAction(w http.ResponseWriter, event string) {
	if a, ok := w.(*auditResponse); ok && auditKinds[event] != "" {
		a.event = event
	}
}
func auditLogin(w http.ResponseWriter, id int64, event string) {
	if a, ok := w.(*auditResponse); ok {
		a.actor = id
		a.event = event
	}
}

type auditRow struct {
	ID     int64  `json:"id"`
	At     int64  `json:"at"`
	Actor  int64  `json:"actor"`
	Kind   string `json:"kind"`
	Event  string `json:"event"`
	Result string `json:"result"`
}

func listAudit(w http.ResponseWriter, r *http.Request, u user) {
	if !u.Admin || r.Header.Get("X-Owner") != fmt.Sprint(u.ID) {
		fail(w, 409, "账号已切换，请刷新页面")
		return
	}
	q := r.URL.Query()
	kind, result := q.Get("kind"), q.Get("result")
	if (kind != "" && kind != "access" && kind != "account" && kind != "admin" && kind != "backup") || (result != "" && !auditResults[result]) {
		fail(w, 400, "筛选条件无效")
		return
	}
	var before int64
	if raw := q.Get("before"); raw != "" {
		var err error
		before, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || before <= 0 {
			fail(w, 400, "分页位置无效")
			return
		}
	}
	const pageSize = 30
	rows, err := db.Query(`SELECT id,at,actor,kind,event,result FROM security_audit WHERE at>=unixepoch()-7776000
 AND (?=0 OR id<?) AND (?='' OR kind=?) AND (?='' OR result=?) ORDER BY id DESC LIMIT ?`, before, before, kind, kind, result, result, pageSize+1)
	if err != nil {
		fail(w, 500, "读取安全日志失败")
		return
	}
	defer rows.Close()
	records := make([]auditRow, 0, pageSize+1)
	for rows.Next() {
		var x auditRow
		if rows.Scan(&x.ID, &x.At, &x.Actor, &x.Kind, &x.Event, &x.Result) != nil {
			fail(w, 500, "读取安全日志失败")
			return
		}
		if auditKinds[x.Event] == x.Kind && auditResults[x.Result] {
			records = append(records, x)
		}
	}
	if rows.Err() != nil {
		fail(w, 500, "读取安全日志失败")
		return
	}
	var next int64
	if len(records) > pageSize {
		records = records[:pageSize]
		next = records[pageSize-1].ID
	}
	reply(w, map[string]any{"events": records, "next": next})
}

// Retain only the live site's recent events when replacing a database. Never
// import audit history from a portable snapshot, including older schema versions.
func preserveAudit(live *sql.DB, tx *sql.Tx) error {
	if _, err := tx.Exec(auditSchema + clearAudit); err != nil {
		return err
	}
	var present int
	if err := live.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='security_audit'`).Scan(&present); err != nil {
		return err
	}
	if present != 0 {
		rows, err := live.Query(`SELECT id,at,actor,kind,event,result FROM security_audit WHERE at>=unixepoch()-7776000 ORDER BY id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var x auditRow
			if err = rows.Scan(&x.ID, &x.At, &x.Actor, &x.Kind, &x.Event, &x.Result); err != nil {
				return err
			}
			if auditKinds[x.Event] != x.Kind || !auditResults[x.Result] {
				continue
			}
			if _, err = tx.Exec(`INSERT INTO security_audit(id,at,actor,kind,event,result) VALUES(?,?,?,?,?,?)`, x.ID, x.At, x.Actor, x.Kind, x.Event, x.Result); err != nil {
				return err
			}
		}
		if err = rows.Err(); err != nil {
			return err
		}
	}
	writeAudit(tx, 0, "restore_prepared", "ok")
	return nil
}
