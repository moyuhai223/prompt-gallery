package main

import (
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

//go:embed explore.html
var explorePage []byte

//go:embed explore.js
var exploreScript []byte

// Public IDs are unrelated to accounts, private works and media IDs. Only
// explicitly approved submissions may be joined into the visitor view.
const communitySchema = `
CREATE TABLE IF NOT EXISTS creators(owner INTEGER PRIMARY KEY,handle TEXT UNIQUE NOT NULL,nick TEXT NOT NULL DEFAULT '匿名创作者',bio TEXT NOT NULL DEFAULT '',avatar TEXT NOT NULL DEFAULT '',rev INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS showcase(id TEXT PRIMARY KEY,owner INTEGER NOT NULL,work TEXT NOT NULL,state TEXT NOT NULL,title TEXT NOT NULL,model TEXT NOT NULL,body TEXT NOT NULL,images TEXT NOT NULL,note TEXT NOT NULL DEFAULT '',posted INTEGER NOT NULL, UNIQUE(owner,work));
CREATE INDEX IF NOT EXISTS showcase_state ON showcase(state,posted DESC);
CREATE TABLE IF NOT EXISTS reactions(post TEXT NOT NULL,owner INTEGER NOT NULL,liked INTEGER NOT NULL DEFAULT 0,saved INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(post,owner));
CREATE TABLE IF NOT EXISTS reports(post TEXT NOT NULL,owner INTEGER NOT NULL,reason TEXT NOT NULL,PRIMARY KEY(post,owner));
CREATE TABLE IF NOT EXISTS albums(id TEXT PRIMARY KEY,owner INTEGER NOT NULL,title TEXT NOT NULL,token TEXT UNIQUE);
CREATE TABLE IF NOT EXISTS album_works(album TEXT NOT NULL,work TEXT NOT NULL,pos INTEGER NOT NULL,pin TEXT,PRIMARY KEY(album,work));
CREATE TRIGGER IF NOT EXISTS hide_edited AFTER DELETE ON works BEGIN
 DELETE FROM showcase WHERE owner=OLD.owner AND work=OLD.id;
 DELETE FROM album_works WHERE work=OLD.id AND album IN (SELECT id FROM albums WHERE owner=OLD.owner); END;
CREATE TRIGGER IF NOT EXISTS hide_disabled AFTER UPDATE OF disabled ON users WHEN NEW.disabled=1 BEGIN
 DELETE FROM showcase WHERE owner=NEW.id;UPDATE albums SET token=NULL WHERE owner=NEW.id;
 DELETE FROM reactions WHERE owner=NEW.id; END;
CREATE TRIGGER IF NOT EXISTS clear_showcase AFTER DELETE ON showcase BEGIN
 DELETE FROM reactions WHERE post=OLD.id; DELETE FROM reports WHERE post=OLD.id;UPDATE album_works SET pin=NULL WHERE pin=OLD.id;END;
CREATE TRIGGER IF NOT EXISTS clear_album AFTER DELETE ON albums BEGIN DELETE FROM album_works WHERE album=OLD.id;END;`

var publicID = regexp.MustCompile(`^[a-f0-9]{32}$`)

func opaqueID() string { return hex.EncodeToString(random(16)) }
func exploreAssets(w http.ResponseWriter, path string) {
	w.Header().Set("X-Robots-Tag", "noindex, nofollow, noarchive")
	if path == "/explore.js" {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Write(exploreScript)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	io.WriteString(w, branded(explorePage))
}

type creator struct {
	Handle string `json:"handle"`
	Nick   string `json:"nick"`
	Bio    string `json:"bio"`
	Avatar string `json:"avatar"`
	Rev    int64  `json:"rev"`
}
type album struct {
	ID    string   `json:"id"`
	Title string   `json:"title"`
	Works []string `json:"works"`
	Token string   `json:"token"`
	Count int      `json:"count"`
}
type ownPost struct {
	ID     string `json:"id"`
	Work   string `json:"work"`
	State  string `json:"state"`
	Note   string `json:"note"`
	Prompt bool   `json:"prompt"`
}
type changeCommunity struct {
	Action, Work, ID, Title, Nick, Bio, Avatar string
	Works                                      []string
	Prompt                                     bool
	Rev, WorkRev                               int64
}

func communityState(w http.ResponseWriter, u user) {
	tx, e := db.Begin()
	if e != nil {
		fail(w, 500, "读取失败")
		return
	}
	defer tx.Rollback()
	problem := func() { fail(w, 500, "无法读取创作者资料") }
	var c creator
	e = tx.QueryRow(`SELECT handle,nick,bio,avatar,rev FROM creators WHERE owner=?`, u.ID).Scan(&c.Handle, &c.Nick, &c.Bio, &c.Avatar, &c.Rev)
	if errors.Is(e, sql.ErrNoRows) {
		c.Nick = "匿名创作者"
	} else if e != nil {
		problem()
		return
	}
	posts := []ownPost{}
	rows, e := tx.Query(`SELECT id,work,state,note,body<>'' FROM showcase WHERE owner=? ORDER BY posted DESC`, u.ID)
	if e != nil {
		problem()
		return
	}
	for rows.Next() {
		var v ownPost
		if rows.Scan(&v.ID, &v.Work, &v.State, &v.Note, &v.Prompt) != nil {
			rows.Close()
			problem()
			return
		}
		posts = append(posts, v)
	}
	rows.Close()
	if rows.Err() != nil {
		problem()
		return
	}
	albums := []album{}
	rows, e = tx.Query(`SELECT a.id,a.title,coalesce(a.token,''),coalesce(m.work,''),s.id IS NOT NULL FROM albums a LEFT JOIN album_works m ON a.id=m.album LEFT JOIN showcase s ON s.id=m.pin AND s.state='live' WHERE a.owner=? ORDER BY a.rowid DESC,m.pos`, u.ID)
	if e != nil {
		problem()
		return
	}
	for rows.Next() {
		var a album
		var id string
		var shared bool
		if rows.Scan(&a.ID, &a.Title, &a.Token, &id, &shared) != nil {
			rows.Close()
			problem()
			return
		}
		if len(albums) == 0 || albums[len(albums)-1].ID != a.ID {
			a.Works = []string{}
			albums = append(albums, a)
		}
		v := &albums[len(albums)-1]
		if id != "" {
			v.Works = append(v.Works, id)
		}
		if shared {
			v.Count++
		}
	}
	rows.Close()
	if rows.Err() != nil || tx.Commit() != nil {
		problem()
		return
	}
	reply(w, map[string]any{"profile": c, "posts": posts, "albums": albums})
}
func oneResult(res sql.Result, err error) bool {
	if err != nil {
		return false
	}
	n, e := res.RowsAffected()
	return e == nil && n == 1
}
func community(w http.ResponseWriter, r *http.Request, u user) {
	if r.Method == "GET" {
		communityState(w, u)
		return
	}
	var c changeCommunity
	if !parse(w, r, &c, 160<<10) {
		return
	}
	tx, e := db.Begin()
	if e != nil {
		fail(w, 500, "稍后重试")
		return
	}
	defer tx.Rollback()
	p, err := readPolicy(tx)
	if err != nil || (p.Private && c.Action != "album" && c.Action != "deleteAlbum" && c.Action != "unshareAlbum") {
		fail(w, 403, "纯私人模式已关闭公开功能")
		return
	}
	if _, e = tx.Exec(`INSERT OR IGNORE INTO creators(owner,handle) VALUES(?,?)`, u.ID, opaqueID()); e != nil {
		fail(w, 500, "创建资料失败")
		return
	}
	if !oneResult(tx.Exec(`UPDATE creators SET rev=rev+1 WHERE owner=? AND rev=? AND EXISTS(SELECT 1 FROM users WHERE id=? AND rev=? AND disabled=0)`, u.ID, c.Rev, u.ID, c.WorkRev)) {
		fail(w, 409, "作品或资料有变动，请刷新页面")
		return
	}
	switch c.Action {
	case "profile":
		nick, bio := strings.TrimSpace(c.Nick), strings.TrimSpace(c.Bio)
		avatar, ok := safeLogo(c.Avatar)
		if !ok || nick == "" || utf8.RuneCountInString(nick) > 32 || utf8.RuneCountInString(bio) > 180 {
			fail(w, 400, "请检查昵称、简介和头像")
			return
		}
		// Changes to the public identity must not bypass moderation.
		if _, e = tx.Exec(`DELETE FROM showcase WHERE owner=?`, u.ID); e == nil {
			_, e = tx.Exec(`UPDATE creators SET nick=?,bio=?,avatar=? WHERE owner=?`, nick, bio, avatar, u.ID)
		}
	case "submit":
		var doc string
		var item work
		if tx.QueryRow(`SELECT doc FROM works WHERE owner=? AND id=?`, u.ID, c.Work).Scan(&doc) != nil || json.Unmarshal([]byte(doc), &item) != nil || len(item.Images) == 0 {
			fail(w, 404, "未找到自己的作品")
			return
		}
		body := ""
		if c.Prompt {
			body = item.Prompt
		}
		if len(item.Engine) > 512 || len(body) > 32000 {
			fail(w, 400, "公开模型名或提示词过长")
			return
		}
		imgs, _ := json.Marshal(item.Images)
		if _, e = tx.Exec(`DELETE FROM showcase WHERE owner=? AND work=? AND state IN ('rejected','removed')`, u.ID, c.Work); e == nil {
			if !oneResult(tx.Exec(`INSERT OR IGNORE INTO showcase(id,owner,work,state,title,model,body,images,posted) VALUES(?,?,?,'pending',?,?,?,?,unixepoch())`, opaqueID(), u.ID, c.Work, item.Name, item.Engine, body, string(imgs))) {
				fail(w, 409, "请先撤回原有申请")
				return
			}
		}
	case "withdraw":
		if !oneResult(tx.Exec(`DELETE FROM showcase WHERE owner=? AND id=?`, u.ID, c.ID)) {
			fail(w, 404, "发布已失效")
			return
		}
	case "album":
		title := strings.TrimSpace(c.Title)
		if title == "" || utf8.RuneCountInString(title) > 60 || len(c.Works) < 1 || len(c.Works) > 100 {
			fail(w, 400, "请填写专辑名并选择 1–100 件作品")
			return
		}
		if c.ID == "" {
			c.ID = opaqueID()
			if !oneResult(tx.Exec(`INSERT INTO albums(id,owner,title) SELECT ?,?,? WHERE (SELECT count(*) FROM albums WHERE owner=?)<60`, c.ID, u.ID, title, u.ID)) {
				fail(w, 409, "最多创建 60 个专辑")
				return
			}
		} else if !oneResult(tx.Exec(`UPDATE albums SET title=?,token=NULL WHERE id=? AND owner=?`, title, c.ID, u.ID)) {
			fail(w, 404, "专辑不存在")
			return
		}
		if _, e = tx.Exec(`DELETE FROM album_works WHERE album=?`, c.ID); e == nil {
			for pos, id := range c.Works {
				if !oneResult(tx.Exec(`INSERT INTO album_works(album,work,pos) SELECT ?,id,? FROM works WHERE owner=? AND id=?`, c.ID, pos, u.ID, id)) {
					fail(w, 400, "不能加入重复或非本人作品")
					return
				}
			}
		}
	case "shareAlbum", "unshareAlbum":
		var token any
		if c.Action == "shareAlbum" {
			token = opaqueID()
		}
		if !oneResult(tx.Exec(`UPDATE albums SET token=? WHERE owner=? AND id=?`, token, u.ID, c.ID)) {
			fail(w, 404, "专辑不存在")
			return
		}
		// Pin only currently approved post IDs. A later approval or resubmission
		// never expands a link that has already been sent to a visitor.
		if token == nil {
			_, e = tx.Exec(`UPDATE album_works SET pin=NULL WHERE album=?`, c.ID)
		} else {
			_, e = tx.Exec(`UPDATE album_works SET pin=(SELECT id FROM showcase s WHERE s.owner=? AND s.work=album_works.work AND s.state='live') WHERE album=?`, u.ID, c.ID)
			var n int
			if e == nil && (tx.QueryRow(`SELECT count(pin) FROM album_works WHERE album=?`, c.ID).Scan(&n) != nil || n == 0) {
				fail(w, 409, "请先将至少一件作品发布到广场并通过审核")
				return
			}
		}
	case "deleteAlbum":
		if !oneResult(tx.Exec(`DELETE FROM albums WHERE owner=? AND id=?`, u.ID, c.ID)) {
			fail(w, 404, "专辑不存在")
			return
		}
	default:
		fail(w, 400, "无效操作")
		return
	}
	if e != nil || tx.Commit() != nil {
		fail(w, 500, "操作未保存")
		return
	}
	communityState(w, u)
}

// Only generated thumbnails are accessible from public IDs. Original media
// routes remain owner-authenticated even after approval.
func preview(w http.ResponseWriter, r *http.Request, u user, review bool) {
	q := r.URL.Query()
	id := q.Get("post")
	index, e := strconv.Atoi(q.Get("i"))
	if e != nil || index < 0 || index >= 20 || !publicID.MatchString(id) || review && !u.Admin {
		fail(w, 404, "预览不可用")
		return
	}
	var data []byte
	if db.QueryRow(`SELECT m.thumb FROM showcase s JOIN users u ON u.id=s.owner AND u.disabled=0 JOIN media m ON m.owner=s.owner AND m.id=substr(json_extract(s.images,?),8) WHERE s.id=? AND (s.state='live' OR (? AND s.state='pending'))`, "$["+strconv.Itoa(index)+"]", id, review).Scan(&data) != nil {
		fail(w, 404, "预览不可用")
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Write(data)
}
