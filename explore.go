package main

import (
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

type displayPost struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Model   string `json:"model"`
	Body    string `json:"body"`
	Count   int    `json:"count"`
	Posted  int64  `json:"posted"`
	Author  string `json:"author"`
	Nick    string `json:"nick"`
	Bio     string `json:"bio"`
	Avatar  string `json:"avatar"`
	Likes   int    `json:"likes"`
	Liked   bool   `json:"liked"`
	Saved   bool   `json:"saved"`
	Mine    bool   `json:"mine"`
	State   string `json:"state"`
	Reports string `json:"reports,omitempty"`
	Account string `json:"account,omitempty"`
}

func explore(w http.ResponseWriter, r *http.Request, u user, review bool) {
	q := r.URL.Query()
	id, author, token := q.Get("post"), q.Get("author"), q.Get("album")
	term := strings.TrimSpace(q.Get("q"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	if offset < 0 || offset > 1000000 || len(term) > 300 {
		fail(w, 400, "筛选条件无效")
		return
	}
	for _, k := range []string{id, author, token} {
		if k != "" && !publicID.MatchString(k) {
			fail(w, 404, "地址无效")
			return
		}
	}
	saved := q.Get("saved") == "1"
	if (saved && u.ID == 0) || (review && !u.Admin) {
		fail(w, 403, "请登录后操作")
		return
	}
	state := "live"
	reported := false
	if review {
		switch q.Get("scope") {
		case "live":
		case "reported":
			reported = true
		default:
			state = "pending"
		}
	}
	// No private account name, private work ID, original paths, tags, negative
	// prompts, notes or reporter details in the visitor projection.
	sqlText := `SELECT s.id,s.title,s.model,s.body,json_array_length(s.images),s.posted,c.handle,c.nick,c.bio,c.avatar,
 (SELECT count(*) FROM reactions WHERE post=s.id AND liked=1),coalesce(mine.liked,0),coalesce(mine.saved,0),s.owner=?1,s.state,
 CASE WHEN ?2 THEN coalesce((SELECT group_concat(reason,char(10)) FROM (SELECT reason FROM reports WHERE post=s.id ORDER BY rowid DESC LIMIT 8)),'') ELSE '' END,
 CASE WHEN ?2 THEN u.name ELSE '' END,coalesce(a.title,'')
 FROM showcase s JOIN users u ON u.id=s.owner AND u.disabled=0 JOIN creators c ON c.owner=s.owner
 LEFT JOIN reactions mine ON mine.post=s.id AND mine.owner=?1
 LEFT JOIN albums a ON a.token=?3 AND a.owner=s.owner LEFT JOIN album_works aw ON aw.album=a.id AND aw.pin=s.id
 WHERE s.state=?4 AND (?5='' OR s.id=?5) AND (?6='' OR c.handle=?6) AND (?3='' OR aw.pin IS NOT NULL)
 AND (NOT ?7 OR mine.saved=1) AND (NOT ?8 OR EXISTS(SELECT 1 FROM reports WHERE post=s.id))
 AND (?9='' OR instr(lower(s.title||' '||s.model||' '||c.nick||' '||s.body),lower(?9))>0)
 ORDER BY aw.pos,s.posted DESC,s.rowid DESC LIMIT 25 OFFSET ?10`
	rows, e := db.Query(sqlText, u.ID, review, token, state, id, author, saved, reported, term, offset)
	if e != nil {
		fail(w, 500, "无法打开广场")
		return
	}
	defer rows.Close()
	list := []displayPost{}
	var albumName string
	for rows.Next() {
		var p displayPost
		if rows.Scan(&p.ID, &p.Title, &p.Model, &p.Body, &p.Count, &p.Posted, &p.Author, &p.Nick, &p.Bio, &p.Avatar, &p.Likes, &p.Liked, &p.Saved, &p.Mine, &p.State, &p.Reports, &p.Account, &albumName) != nil {
			fail(w, 500, "读取作品失败")
			return
		}
		list = append(list, p)
	}
	if rows.Err() != nil {
		fail(w, 500, "读取失败")
		return
	}
	more := len(list) > 24
	if more {
		list = list[:24]
	}
	if (id != "" || token != "" && term == "" && offset == 0) && len(list) == 0 {
		fail(w, 404, "内容未公开或分享已失效")
		return
	}
	reply(w, map[string]any{"posts": list, "more": more, "viewer": u.ID, "album": albumName})
}
func social(w http.ResponseWriter, r *http.Request, u user) {
	var x struct {
		ID, Action, Reason string
		On                 bool
	}
	if !parse(w, r, &x, 2048) {
		return
	}
	tx, e := db.Begin()
	if e != nil {
		fail(w, 500, "请重试")
		return
	}
	defer tx.Rollback()
	var owner int64
	if tx.QueryRow(`SELECT s.owner FROM showcase s JOIN users u ON u.id=s.owner AND u.disabled=0 WHERE s.id=? AND s.state='live'`, x.ID).Scan(&owner) != nil {
		fail(w, 404, "作品已下架")
		return
	}
	if owner == u.ID {
		fail(w, 400, "不能对自己的作品执行此操作")
		return
	}
	switch x.Action {
	case "like", "save":
		if x.Action == "like" {
			_, e = tx.Exec(`INSERT INTO reactions(post,owner,liked) VALUES(?,?,?) ON CONFLICT(post,owner) DO UPDATE SET liked=excluded.liked`, x.ID, u.ID, x.On)
		} else {
			_, e = tx.Exec(`INSERT INTO reactions(post,owner,saved) VALUES(?,?,?) ON CONFLICT(post,owner) DO UPDATE SET saved=excluded.saved`, x.ID, u.ID, x.On)
		}
		if e == nil {
			_, e = tx.Exec(`DELETE FROM reactions WHERE post=? AND owner=? AND liked=0 AND saved=0`, x.ID, u.ID)
		}
	case "report":
		reason := strings.TrimSpace(x.Reason)
		if reason == "" || utf8.RuneCountInString(reason) > 200 {
			fail(w, 400, "请填写 1–200 字的举报原因")
			return
		}
		_, e = tx.Exec(`INSERT INTO reports(post,owner,reason) VALUES(?,?,?) ON CONFLICT(post,owner) DO UPDATE SET reason=excluded.reason`, x.ID, u.ID, reason)
	default:
		fail(w, 400, "未知操作")
		return
	}
	var likes int
	if e != nil || tx.QueryRow(`SELECT count(*) FROM reactions WHERE post=? AND liked=1`, x.ID).Scan(&likes) != nil || tx.Commit() != nil {
		fail(w, 500, "操作失败")
		return
	}
	reply(w, map[string]any{"likes": likes})
}
func moderate(w http.ResponseWriter, r *http.Request, u user) {
	if !u.Admin {
		fail(w, 403, "仅管理员可用")
		return
	}
	if r.Method == "GET" {
		explore(w, r, u, true)
		return
	}
	var x struct{ ID, Action, Reason string }
	if !parse(w, r, &x, 2048) {
		return
	}
	x.Reason = strings.TrimSpace(x.Reason)
	if !publicID.MatchString(x.ID) || utf8.RuneCountInString(x.Reason) > 200 {
		fail(w, 400, "请检查编号和审核意见")
		return
	}
	tx, e := db.Begin()
	if e != nil {
		fail(w, 500, "请重试")
		return
	}
	defer tx.Rollback()
	var ok bool
	switch x.Action {
	case "approve":
		ok = oneResult(tx.Exec(`UPDATE showcase SET state='live',posted=unixepoch() WHERE id=? AND state='pending'`, x.ID))
	case "reject", "remove":
		from, to := "pending", "rejected"
		if x.Action == "remove" {
			from, to = "live", "removed"
		}
		if x.Reason == "" {
			fail(w, 400, "请填写审核意见")
			return
		}
		ok = oneResult(tx.Exec(`UPDATE showcase SET state=?,note=?,body='',images='[]' WHERE id=? AND state=?`, to, x.Reason, x.ID, from))
		if ok {
			_, e = tx.Exec(`DELETE FROM reports WHERE post=?`, x.ID)
			if e == nil {
				_, e = tx.Exec(`DELETE FROM reactions WHERE post=?`, x.ID)
			}
		}
	case "dismiss":
		res, err := tx.Exec(`DELETE FROM reports WHERE post=?`, x.ID)
		if err == nil {
			n, _ := res.RowsAffected()
			ok = n > 0
		}
	default:
		fail(w, 400, "未知审核操作")
		return
	}
	if !ok || e != nil || tx.Commit() != nil {
		fail(w, 409, "状态已改变，请重新加载")
		return
	}
	reply(w, true)
}
