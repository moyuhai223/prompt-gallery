package main

import (
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

//go:embed public.html
var publicPage []byte

//go:embed public.js
var publicJS []byte

const shareSchema = `CREATE TABLE IF NOT EXISTS shares(
 owner INTEGER NOT NULL, work TEXT NOT NULL, token BLOB UNIQUE NOT NULL,
 salt BLOB, hash BLOB, expires INTEGER NOT NULL, include_prompt INTEGER NOT NULL,
 fails INTEGER NOT NULL DEFAULT 0, retry INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(owner,work));
 CREATE TRIGGER IF NOT EXISTS unshare_disabled AFTER UPDATE OF disabled ON users WHEN NEW.disabled=1 BEGIN
 DELETE FROM shares WHERE owner=NEW.id; END;
 CREATE TRIGGER IF NOT EXISTS unshare_removed AFTER DELETE ON works BEGIN
 DELETE FROM shares WHERE owner=OLD.owner AND work=OLD.id; END;`

var shareMutex sync.Mutex

func shares(w http.ResponseWriter, r *http.Request, u user) {
	if r.Method == "GET" {
		rows, err := db.Query("SELECT work,expires,include_prompt,hash IS NOT NULL FROM shares WHERE owner=? AND expires>?", u.ID, time.Now().Unix())
		if err != nil {
			fail(w, 500, "读取分享失败")
			return
		}
		defer rows.Close()
		type item struct {
			ID             string
			Expires        int64
			Prompt, Locked bool
		}
		list := []item{}
		for rows.Next() {
			var v item
			if rows.Scan(&v.ID, &v.Expires, &v.Prompt, &v.Locked) != nil {
				fail(w, 500, "读取分享失败")
				return
			}
			list = append(list, v)
		}
		if rows.Err() != nil {
			fail(w, 500, "读取分享失败")
			return
		}
		reply(w, list)
		return
	}
	var c struct {
		ID, Password   string
		Hours, Rev     int64
		Prompt, Revoke bool
	}
	if !parse(w, r, &c, 2048) {
		return
	}
	if !validID.MatchString(c.ID) {
		fail(w, 400, "无效作品")
		return
	}
	if c.Revoke {
		if _, err := db.Exec("DELETE FROM shares WHERE owner=? AND work=?", u.ID, c.ID); err != nil {
			fail(w, 500, "撤销失败")
			return
		}
		reply(w, true)
		return
	}
	if c.Hours != 1 && c.Hours != 24 && c.Hours != 168 && c.Hours != 720 {
		fail(w, 400, "无效有效期")
		return
	}
	var salt, hash []byte
	if c.Password != "" {
		if utf8.RuneCountInString(strings.TrimSpace(c.Password)) < 8 || len(c.Password) > 256 {
			fail(w, 400, "访问密码至少 8 个字符，最多 256 字节")
			return
		}
		if !shareMutex.TryLock() {
			fail(w, 429, "稍后再试")
			return
		}
		defer shareMutex.Unlock()
		salt = random(16)
		hash = key(c.Password, salt)
	}
	token := hex.EncodeToString(random(32))
	until := time.Now().Unix() + c.Hours*3600
	res, err := db.Exec(`INSERT OR REPLACE INTO shares(owner,work,token,salt,hash,expires,include_prompt)
 SELECT w.owner,w.id,?,?,?,?,? FROM works w JOIN users u ON u.id=w.owner WHERE w.owner=? AND w.id=? AND u.rev=? AND u.disabled=0`, digest(token), salt, hash, until, c.Prompt, u.ID, c.ID, c.Rev)
	if err != nil {
		fail(w, 500, "分享失败")
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		fail(w, 409, "作品已变更，请刷新后重试")
		return
	}
	reply(w, map[string]any{"token": token, "expires": until})
}

// Bound concurrent preview buffers when many visitors open multi-image works.
var previewSlots = make(chan struct{}, 3)

func visit(w http.ResponseWriter, r *http.Request) {
	var c struct{ Token, Password string }
	if !parse(w, r, &c, 2048) {
		return
	}
	missing := func() { fail(w, 404, "分享不存在、已过期或已撤销") }
	if len(c.Token) != 64 {
		missing()
		return
	}
	id := digest(c.Token)
	now := time.Now().Unix()
	var salt, hash []byte
	if db.QueryRow(`SELECT salt,hash FROM shares WHERE token=? AND expires>?`, id, now).Scan(&salt, &hash) != nil {
		missing()
		return
	}
	if len(hash) > 0 && !checkSharePassword(w, c.Password, id, salt, hash, now) {
		return
	}
	select {
	case previewSlots <- struct{}{}:
		defer func() { <-previewSlots }()
	default:
		fail(w, 429, "预览请求过多，请稍后刷新")
		return
	}
	// Recheck grant, ownership and expiry after password verification, then read a consistent snapshot.
	tx, err := db.Begin()
	if err != nil {
		missing()
		return
	}
	defer tx.Rollback()
	var doc string
	var owner, expires int64
	var include bool
	err = tx.QueryRow(`SELECT s.owner,w.doc,s.expires,s.include_prompt FROM shares s JOIN users u ON u.id=s.owner JOIN works w ON w.owner=s.owner AND w.id=s.work WHERE s.token=? AND s.expires>? AND u.disabled=0`, id, time.Now().Unix()).Scan(&owner, &doc, &expires, &include)
	var v work
	if err != nil || json.Unmarshal([]byte(doc), &v) != nil {
		missing()
		return
	}
	images := []string{}
	for _, src := range v.Images {
		var b []byte
		if !imageURL.MatchString(src) || tx.QueryRow("SELECT thumb FROM media WHERE owner=? AND id=?", owner, src[7:]).Scan(&b) != nil {
			missing()
			return
		}
		images = append(images, "data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString(b))
	}
	if tx.Commit() != nil {
		missing()
		return
	}
	out := map[string]any{"name": v.Name, "images": images, "expires": expires}
	if include {
		out["prompt"] = v.Prompt
	}
	reply(w, out)
}

func checkSharePassword(w http.ResponseWriter, password string, id, salt, hash []byte, now int64) bool {
	var retry int64
	if password == "" {
		fail(w, 401, "此分享需要访问密码")
		return false
	}
	if !shareMutex.TryLock() {
		fail(w, 429, "请稍后再试")
		return false
	}
	defer shareMutex.Unlock()
	if db.QueryRow("SELECT retry FROM shares WHERE token=?", id).Scan(&retry) != nil {
		fail(w, 404, "分享不存在、已过期或已撤销")
		return false
	}
	if retry > now {
		fail(w, 429, "错误次数过多，请稍后再试")
		return false
	}
	if len(password) > 256 || subtle.ConstantTimeCompare(key(password, salt), hash) != 1 {
		_, _ = db.Exec(`UPDATE shares SET fails=(fails+1)%5,retry=CASE WHEN fails>=4 THEN ? ELSE 0 END WHERE token=?`, now+300, id)
		fail(w, 401, "访问密码不正确")
		return false
	}
	_, _ = db.Exec("UPDATE shares SET retry=0,fails=0 WHERE token=?", id)
	return true
}
