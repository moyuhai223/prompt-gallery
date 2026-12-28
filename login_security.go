package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/subtle"
	"database/sql"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
)

//go:embed login_security.js
var loginSecurityJS []byte

// The idle clock is per session, separate from seen (last HTTP access).
// The absolute cookie lifetime is never extended. Upgrades default to off.
const loginSchema = `
CREATE TABLE IF NOT EXISTS login_policy(
 owner INTEGER PRIMARY KEY, idle INTEGER NOT NULL DEFAULT 0 CHECK(idle IN (0,900,1800,3600,14400,43200)),
 secret BLOB, last_step INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS auth_recovery(
 owner INTEGER NOT NULL, hashed BLOB NOT NULL, PRIMARY KEY(owner,hashed)
);
CREATE TABLE IF NOT EXISTS session_activity(
 token BLOB PRIMARY KEY NOT NULL, last INTEGER NOT NULL, rescued_at INTEGER NOT NULL DEFAULT 0
);
CREATE TRIGGER IF NOT EXISTS activity_add AFTER INSERT ON sessions BEGIN
 INSERT OR REPLACE INTO session_activity(token,last) VALUES(NEW.token,unixepoch());
END;
CREATE TRIGGER IF NOT EXISTS activity_remove AFTER DELETE ON sessions BEGIN
 DELETE FROM session_activity WHERE token=OLD.token;
END;
INSERT OR IGNORE INTO session_activity(token,last) SELECT token,unixepoch() FROM sessions;
CREATE VIEW IF NOT EXISTS valid_sessions AS
 SELECT s.token,s.owner,s.expires,coalesce(p.idle,0) AS idle,a.rescued_at,
 CASE WHEN coalesce(p.idle,0)=0 THEN s.expires ELSE min(s.expires,a.last+p.idle) END AS until
 FROM sessions s JOIN session_activity a ON a.token=s.token LEFT JOIN login_policy p ON p.owner=s.owner
 WHERE s.expires>unixepoch() AND (coalesce(p.idle,0)=0 OR a.last+p.idle>unixepoch());`

func markActive(w http.ResponseWriter, u user, token []byte) {
	// Recheck expiry in the write itself. A delayed activity event cannot revive a login.
	if !oneResult(db.Exec(`UPDATE session_activity SET last=unixepoch() WHERE token=? AND token IN
 (SELECT token FROM valid_sessions WHERE owner=?)`, token, u.ID)) {
		fail(w, 401, "登录已过期")
		return
	}
	reply(w, true)
}

type loginPolicy struct {
	idle   int
	secret []byte
	step   int64
}

func (p loginPolicy) enabled() bool { return p.secret != nil }
func getLoginPolicy(tx *sql.Tx, owner int64) (p loginPolicy, err error) {
	err = tx.QueryRow(`SELECT idle,secret,last_step FROM login_policy WHERE owner=?`, owner).Scan(&p.idle, &p.secret, &p.step)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return
}

// Store only authenticated ciphertext in SQLite. The installation key lives
// outside snapshots and is never regenerated for an enrolled installation.
func factorCipher(create bool) (cipher.AEAD, error) {
	path := filepath.Join(privateDir, "totp.key")
	st, err := os.Lstat(path)
	if os.IsNotExist(err) && create {
		f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return nil, e
		}
		_, e = f.Write(random(32))
		if e == nil {
			e = f.Sync()
		}
		closeErr := f.Close()
		if e != nil || closeErr != nil {
			return nil, errors.New("无法保存认证密钥")
		}
		st, err = os.Lstat(path)
	}
	if err != nil || !st.Mode().IsRegular() || st.Size() != 32 || (runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0) {
		return nil, errors.New("认证密钥缺失或权限不正确")
	}
	b, err := os.ReadFile(path)
	if err != nil || len(b) != 32 {
		return nil, errors.New("无法读取认证密钥")
	}
	block, err := aes.NewCipher(b)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}
func factorLabel(name string) []byte {
	return []byte("Prompt Gallery TOTP v1:" + strings.ToLower(name))
}
func openFactor(name string, sealed []byte) (string, error) {
	a, err := factorCipher(false)
	if err != nil {
		return "", err
	}
	b, err := a.Open(nil, nil, sealed, factorLabel(name))
	return string(b), err
}

// A small clock tolerance, but a successfully used time step cannot be replayed.
func checkStep(secret, code string, now time.Time, last int64) int64 {
	if len(code) != 6 {
		return 0
	}
	step := now.Unix() / 30
	for _, n := range []int64{step, step - 1, step + 1} {
		if n <= last {
			continue
		}
		ok, err := totp.ValidateCustom(code, secret, time.Unix(n*30, 0), totp.ValidateOpts{Period: 30, Skew: 0, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
		if err == nil && ok {
			return n
		}
	}
	return 0
}
func consumeFactor(tx *sql.Tx, id int64, name string, p loginPolicy, raw string, now time.Time) (valid, recovered bool) {
	code := strings.TrimSpace(raw)
	if len(code) == 32 {
		ok := oneResult(tx.Exec(`DELETE FROM auth_recovery WHERE owner=? AND hashed=?`, id, digest(strings.ToLower(code))))
		return ok, ok
	}
	secret, err := openFactor(name, p.secret)
	if err != nil {
		return false, false
	}
	step := checkStep(secret, code, now, p.step)
	if step == 0 {
		return false, false
	}
	return oneResult(tx.Exec(`UPDATE login_policy SET last_step=? WHERE owner=? AND last_step<?`, step, id, step)), false
}
func rotateRecovery(tx *sql.Tx, id int64) ([]string, error) {
	if _, err := tx.Exec(`DELETE FROM auth_recovery WHERE owner=?`, id); err != nil {
		return nil, err
	}
	codes := make([]string, 8)
	for i := range codes {
		codes[i] = hex.EncodeToString(random(16))
		if _, err := tx.Exec(`INSERT INTO auth_recovery(owner,hashed) VALUES(?,?)`, id, digest(codes[i])); err != nil {
			return nil, err
		}
	}
	return codes, nil
}

// Pending enrollments live in memory for at most five minutes, never in a
// snapshot. All access uses the same passLock as login and password changes.
type enrollment struct {
	token   []byte
	secret  string
	expires time.Time
}

var enrollments = map[int64]*enrollment{}

func stageFactor(w http.ResponseWriter, u user, token []byte) {
	k, err := totp.Generate(totp.GenerateOpts{Issuer: "Prompt Gallery", AccountName: u.Name, SecretSize: 20})
	if err != nil {
		fail(w, 500, "无法生成认证密钥")
		return
	}
	img, err := k.Image(256, 256)
	var qr bytes.Buffer
	if err != nil || png.Encode(&qr, img) != nil {
		fail(w, 500, "无法生成二维码")
		return
	}
	const ttl = 5 * time.Minute
	pending := &enrollment{token, k.Secret(), time.Now().Add(ttl)}
	enrollments[u.ID] = pending
	time.AfterFunc(ttl, func() {
		passLock.Lock()
		defer passLock.Unlock()
		if enrollments[u.ID] == pending {
			delete(enrollments, u.ID)
		}
	})
	reply(w, map[string]any{"secret": k.Secret(), "qr": "data:image/png;base64," + base64.StdEncoding.EncodeToString(qr.Bytes())})
}

type loginChange struct {
	Action, Password, Code string
	Idle                   *int
}

func idleChoice(v int) bool {
	switch v {
	case 0, 900, 1800, 3600, 14400, 43200:
		return true
	}
	return false
}
func loginSecurity(w http.ResponseWriter, r *http.Request, u user, token []byte) {
	if r.Header.Get("X-Owner") != fmt.Sprint(u.ID) {
		fail(w, 409, "账号已切换，请刷新页面")
		return
	}
	var c loginChange
	change := r.Method == http.MethodPost
	name := strings.ToLower(u.Name)
	if change {
		if !parse(w, r, &c, 2048) {
			return
		}
		switch c.Action {
		case "idle":
			if c.Idle == nil || !idleChoice(*c.Idle) {
				fail(w, 400, "请选择空闲时长")
				return
			}
		case "begin", "enable", "disable", "rotate":
		default:
			fail(w, 400, "操作无效")
			return
		}
		auditAction(w, c.Action)
		if !passLock.TryLock() {
			fail(w, 429, "请稍后重试")
			return
		}
		defer passLock.Unlock()
		now := time.Now()
		a := attempts[name]
		for len(a) > 0 && now.Sub(a[0]) > 10*time.Minute {
			a = a[1:]
		}
		attempts[name] = a
		if len(a) >= 8 {
			fail(w, 429, "验证次数过多，请稍后重试")
			return
		}
		var s, h []byte
		if db.QueryRow(`SELECT salt,hash FROM users WHERE id=? AND disabled=0`, u.ID).Scan(&s, &h) != nil || subtle.ConstantTimeCompare(key(c.Password, s), h) != 1 {
			attempts[name] = append(a, now)
			fail(w, 403, "当前密码不正确")
			return
		}
	}
	saveError := func() { fail(w, 500, "无法处理登录安全设置，请检查数据目录和认证密钥") }
	tx, err := db.Begin()
	if err != nil {
		saveError()
		return
	}
	defer tx.Rollback()
	var rescuedAt int64
	if tx.QueryRow(`SELECT rescued_at FROM valid_sessions WHERE token=? AND owner=?`, token, u.ID).Scan(&rescuedAt) != nil {
		fail(w, 401, "登录已过期")
		return
	}
	p, err := getLoginPolicy(tx, u.ID)
	if err != nil {
		saveError()
		return
	}
	// A just-used recovery code can authorize unbinding even if it was the last one.
	rescued := rescuedAt > 0 && time.Now().Unix() < rescuedAt+300
	var remaining int
	if tx.QueryRow(`SELECT count(*) FROM auth_recovery WHERE owner=?`, u.ID).Scan(&remaining) != nil {
		saveError()
		return
	}
	status := func(codes []string) {
		reply(w, map[string]any{"idle": p.idle, "enabled": p.enabled(), "remaining": remaining, "rescued": rescued, "codes": codes})
	}
	if !change {
		status(nil)
		return
	}
	wrong := func() {
		attempts[name] = append(attempts[name], time.Now())
		fail(w, 403, "验证码无效或已使用，请使用新验证码")
	}
	conflict := func() { fail(w, 409, "认证状态已变化或设置已过期，请重新打开登录安全") }
	var codes []string
	switch c.Action {
	case "idle":
		p.idle = *c.Idle
		_, err = tx.Exec(`INSERT INTO login_policy(owner,idle) VALUES(?,?) ON CONFLICT(owner) DO UPDATE SET idle=excluded.idle`, u.ID, p.idle)
	case "begin":
		if p.enabled() {
			conflict()
			return
		}
		stageFactor(w, u, token)
		return
	case "enable":
		pending := enrollments[u.ID]
		if p.enabled() || pending == nil || !bytes.Equal(pending.token, token) || !time.Now().Before(pending.expires) {
			conflict()
			return
		}
		p.step = checkStep(pending.secret, strings.TrimSpace(c.Code), time.Now(), 0)
		if p.step == 0 {
			wrong()
			return
		}
		var active int
		if tx.QueryRow(`SELECT count(*) FROM login_policy WHERE secret IS NOT NULL`).Scan(&active) != nil {
			saveError()
			return
		}
		box, e := factorCipher(active == 0)
		if e != nil {
			saveError()
			return
		}
		p.secret = box.Seal(nil, nil, []byte(pending.secret), factorLabel(name))
		_, err = tx.Exec(`INSERT INTO login_policy(owner,secret,last_step) VALUES(?,?,?) ON CONFLICT(owner) DO UPDATE SET secret=excluded.secret,last_step=excluded.last_step`, u.ID, p.secret, p.step)
		if err == nil {
			codes, err = rotateRecovery(tx, u.ID)
		}
		remaining = len(codes)
	case "disable", "rotate":
		if !p.enabled() {
			conflict()
			return
		}
		if !rescued || c.Action != "disable" || c.Code != "" {
			if ok, _ := consumeFactor(tx, u.ID, name, p, c.Code, time.Now()); !ok {
				wrong()
				return
			}
		}
		if c.Action == "disable" {
			_, err = tx.Exec(`UPDATE login_policy SET secret=NULL,last_step=0 WHERE owner=?`, u.ID)
			if err == nil {
				_, err = tx.Exec(`DELETE FROM auth_recovery WHERE owner=?`, u.ID)
			}
			p.secret = nil
			remaining = 0
		} else {
			codes, err = rotateRecovery(tx, u.ID)
			remaining = len(codes)
		}
	}
	if err != nil {
		saveError()
		return
	}
	// Policy changes, factor consumption and other-device revocation commit together.
	if _, err = tx.Exec(`DELETE FROM sessions WHERE owner=? AND token<>?`, u.ID, token); err != nil {
		saveError()
		return
	}
	if !oneResult(tx.Exec(`UPDATE session_activity SET last=unixepoch(),rescued_at=0 WHERE token=?`, token)) || tx.Commit() != nil {
		saveError()
		return
	}
	delete(enrollments, u.ID)
	delete(attempts, name)
	rescued = false
	status(codes)
}

// Restore the current site's settings by account name, never by a reused row ID.
// Never roll back consumed recovery codes, or restore factors from a snapshot.
func restoreLoginPolicy(live *sql.DB, tx *sql.Tx) error {
	if _, err := tx.Exec(`DELETE FROM auth_recovery; DELETE FROM login_policy; DELETE FROM session_activity;`); err != nil {
		return err
	}
	var present int
	if err := live.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='login_policy'`).Scan(&present); err != nil || present == 0 {
		return err
	}
	rows, err := live.Query(`SELECT u.name,p.owner,p.idle,p.secret,p.last_step FROM login_policy p JOIN users u ON u.id=p.owner WHERE p.idle<>0 OR p.secret IS NOT NULL`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var src, dst int64
		var p loginPolicy
		if err = rows.Scan(&name, &src, &p.idle, &p.secret, &p.step); err != nil {
			return err
		}
		if tx.QueryRow(`SELECT id FROM users WHERE name=?`, name).Scan(&dst) != nil {
			return errors.New("恢复库缺少已配置登录安全的账号，未替换数据")
		}
		if p.enabled() {
			if _, err = openFactor(name, p.secret); err != nil {
				return errors.New("当前双因素认证密钥不可用，未替换数据")
			}
		}
		if _, err = tx.Exec(`INSERT INTO login_policy VALUES(?,?,?,?)`, dst, p.idle, p.secret, p.step); err != nil {
			return err
		}
		if err = copyRecovery(live, tx, src, dst); err != nil {
			return err
		}
	}
	return rows.Err()
}
func copyRecovery(live *sql.DB, tx *sql.Tx, src, dst int64) error {
	rows, err := live.Query(`SELECT hashed FROM auth_recovery WHERE owner=?`, src)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var hashed []byte
		if err = rows.Scan(&hashed); err != nil {
			return err
		}
		if _, err = tx.Exec(`INSERT INTO auth_recovery VALUES(?,?)`, dst, hashed); err != nil {
			return err
		}
	}
	return rows.Err()
}
