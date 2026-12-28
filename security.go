package main

import (
	"crypto/subtle"
	"database/sql"
	_ "embed"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"filippo.io/age"
)

//go:embed security.js
var securityJS []byte

// Only the public age recipient persists. New installations opt into privacy at
// administrator initialization. Migrating an existing library never unpublishes it.
type securityPolicy struct {
	Private   bool   `json:"private"`
	Recipient string `json:"recipient"`
	Rev       int64  `json:"rev"`
}

// Serialize public requests with a mode transition. Other private library
// requests do not wait for a snapshot or a public preview.
var policyLock sync.RWMutex

func initializePolicy(d *sql.DB) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var count int
	if err = tx.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='security_settings'`).Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		if _, err = tx.Exec(`CREATE TABLE security_settings(id INTEGER PRIMARY KEY CHECK(id=1), private INTEGER NOT NULL CHECK(private IN (0,1)), recipient TEXT NOT NULL, rev INTEGER NOT NULL);
        INSERT INTO security_settings VALUES(1,0,'',0);`); err != nil {
			return err
		}
	}
	if _, err = readPolicy(tx); err != nil {
		return err
	}
	return tx.Commit()
}

type policyReader interface{ QueryRow(string, ...any) *sql.Row }

func readPolicy(d policyReader) (p securityPolicy, err error) {
	err = d.QueryRow(`SELECT private,recipient,rev FROM security_settings WHERE id=1`).Scan(&p.Private, &p.Recipient, &p.Rev)
	if err == nil && p.Recipient != "" {
		if _, e := age.ParseX25519Recipient(p.Recipient); e != nil {
			err = errors.New("备份公钥不可用，已停止备份")
		}
	}
	return
}

func publicFeature(path string) bool {
	switch path {
	case "/share/", "/share.js", "/api/shared", "/api/shares", "/explore/", "/explore.js", "/api/explore", "/api/preview", "/api/social", "/api/admin/review", "/api/admin/preview":
		return true
	}
	return false
}

// One response, no persistence. The browser must save and reselect the
// downloaded file before offering to enable encryption. No private key in URLs.
func newRecoveryFile(w http.ResponseWriter) {
	id, err := age.GenerateX25519Identity()
	if err != nil {
		fail(w, 500, "无法生成恢复密钥")
		return
	}
	recipient := id.Recipient().String()
	reply(w, map[string]string{"recipient": recipient, "file": "# public key: " + recipient + "\n" + id.String() + "\n"})
}

func verifyAdmin(w http.ResponseWriter, u user, password string) bool {
	if !passLock.TryLock() {
		fail(w, 429, "请稍后重试")
		return false
	}
	defer passLock.Unlock()
	name := strings.ToLower(u.Name)
	now := time.Now()
	a := attempts[name]
	for len(a) > 0 && now.Sub(a[0]) > 10*time.Minute {
		a = a[1:]
	}
	if len(a) >= 8 {
		fail(w, 429, "验证次数过多，请稍后重试")
		return false
	}
	var s, h []byte
	if db.QueryRow(`SELECT salt,hash FROM users WHERE id=? AND admin=1 AND disabled=0`, u.ID).Scan(&s, &h) != nil || subtle.ConstantTimeCompare(key(password, s), h) != 1 {
		attempts[name] = append(a, now)
		fail(w, 403, "当前管理员密码不正确")
		return false
	}
	delete(attempts, name)
	return true
}

// The grants are intentionally revoked, not just masked: switching back must
// never revive a link that the owner believes was withdrawn. Preserve albums.
const revokePublic = `DELETE FROM shares; DELETE FROM showcase; UPDATE albums SET token=NULL; UPDATE album_works SET pin=NULL;`

func securityAdmin(w http.ResponseWriter, r *http.Request, u user) {
	if r.Method == http.MethodGet {
		p, err := readPolicy(db)
		if err != nil {
			fail(w, 500, "无法读取安全设置")
			return
		}
		reply(w, p)
		return
	}
	var x struct {
		Private   *bool   `json:"private"`
		Recipient *string `json:"recipient"`
		Rev       *int64  `json:"rev"`
		Password  string  `json:"password"`
		Revoke    bool    `json:"revoke"`
		Plain     bool    `json:"plain"`
	}
	if !parse(w, r, &x, 4096) {
		return
	}
	if x.Private == nil || x.Recipient == nil || x.Rev == nil {
		fail(w, 400, "请重新读取完整的安全设置")
		return
	}
	if *x.Recipient != "" {
		if _, e := age.ParseX25519Recipient(*x.Recipient); e != nil {
			fail(w, 400, "请使用有效的 age 公钥")
			return
		}
	}
	if !verifyAdmin(w, u, x.Password) {
		return
	}
	if !policyLock.TryLock() {
		fail(w, 409, "备份或公开访问正在进行，请稍后重试")
		return
	}
	defer policyLock.Unlock()
	tx, err := db.Begin()
	if err != nil {
		fail(w, 500, "无法保存安全设置")
		return
	}
	defer tx.Rollback()
	old, err := readPolicy(tx)
	if err != nil {
		fail(w, 500, "无法读取安全设置")
		return
	}
	if old.Rev != *x.Rev {
		fail(w, 409, "安全设置已变化，请重新打开")
		return
	}
	if old.Recipient != "" && *x.Recipient == "" && !x.Plain {
		fail(w, 400, "请确认关闭加密")
		return
	}
	if *x.Private && !old.Private {
		if !x.Revoke {
			fail(w, 400, "请确认撤回现有分享和投稿")
			return
		}
		if _, err = tx.Exec(revokePublic); err != nil {
			fail(w, 500, "未能撤回公开授权，设置未更改")
			return
		}
	}
	next := securityPolicy{Private: *x.Private, Recipient: *x.Recipient, Rev: old.Rev + 1}
	if !oneResult(tx.Exec(`UPDATE security_settings SET private=?,recipient=?,rev=? WHERE id=1 AND rev=?`, next.Private, next.Recipient, next.Rev, old.Rev)) || tx.Commit() != nil {
		fail(w, 409, "安全设置未保存，请刷新重试")
		return
	}
	if old.Private != next.Private {
		action := "private_off"
		if next.Private {
			action = "private_on"
		}
		auditAction(w, action)
	}
	if old.Recipient != next.Recipient {
		action := "key_rotate"
		if old.Recipient == "" {
			action = "key_enable"
		} else if next.Recipient == "" {
			action = "key_disable"
		}
		if old.Private != next.Private {
			writeAudit(db, u.ID, action, "ok")
		} else {
			auditAction(w, action)
		}
	}
	reply(w, next)
}

// Only called on the isolated, validated staging DB by restore.sh. Preserve the
// active server's recipient and the stricter privacy mode, including legacy restores.
func prepareRestore(path string) error {
	if err := checkDB(path); err != nil {
		return err
	}
	live := filepath.Join(privateDir, "prompt.db")
	original, err := os.Stat(live)
	if err != nil {
		return err
	}
	staged, err := os.Lstat(path)
	if err != nil || !staged.Mode().IsRegular() || os.SameFile(original, staged) {
		return errors.New("请使用独立的恢复暂存文件")
	}
	current, err := sql.Open("sqlite", "file:"+filepath.ToSlash(live)+"?mode=ro")
	if err != nil {
		return err
	}
	defer current.Close()
	active, err := readPolicy(current)
	if err != nil {
		return err
	}
	target, err := sql.Open("sqlite", filepath.ToSlash(path))
	if err != nil {
		return err
	}
	defer target.Close()
	if err = initializePolicy(target); err != nil {
		return err
	}
	stored, err := readPolicy(target)
	if err != nil {
		return err
	}
	if active.Recipient == "" {
		active.Recipient = stored.Recipient
	}
	active.Private = active.Private || stored.Private
	tx, err := target.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(revokePublic + `DELETE FROM sessions;` + loginSchema); err != nil {
		return err
	}
	if err = preserveAudit(current, tx); err != nil {
		return err
	}
	if err = restoreLoginPolicy(current, tx); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE security_settings SET private=?,recipient=?,rev=? WHERE id=1`, active.Private, active.Recipient, max(active.Rev, stored.Rev)+1); err != nil {
		return err
	}
	return tx.Commit()
}
