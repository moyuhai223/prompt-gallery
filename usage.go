package main

import (
	"database/sql"
	"net/http"
	"time"
)

const usageSchema = `CREATE TABLE IF NOT EXISTS ai_limits(owner INTEGER PRIMARY KEY, cap INTEGER NOT NULL,rev INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS ai_calls(owner INTEGER NOT NULL,month TEXT NOT NULL,kind TEXT NOT NULL,calls INTEGER NOT NULL DEFAULT 0,ok INTEGER NOT NULL DEFAULT 0,tokens INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(owner,month,kind));`

// Only aggregate requests. Neither prompts, provider keys nor images are logged.
type meter struct {
	owner       int64
	month, kind string
}
type tokenUsage struct {
	Total int64 `json:"total_tokens"`
}

func monthUTC() string { return time.Now().UTC().Format("2006-01") }

// A reservation consumes one request even if the provider times out. The limit
// check and increment are one statement, including for concurrent requests.
func reserve(w http.ResponseWriter, owner int64, kind string) *meter {
	m := &meter{owner, monthUTC(), kind}
	res, err := db.Exec(`INSERT INTO ai_calls(owner,month,kind,calls)
 SELECT ?1,?2,?3,1 WHERE COALESCE((SELECT cap FROM ai_limits WHERE owner=?1),-1)<0
 OR (SELECT COALESCE(sum(calls),0) FROM ai_calls WHERE owner=?1 AND month=?2)<(SELECT cap FROM ai_limits WHERE owner=?1)
 ON CONFLICT(owner,month,kind) DO UPDATE SET calls=calls+1`, owner, m.month, kind)
	if err != nil {
		fail(w, 503, "用量统计不可用，请稍后再试")
		return nil
	}
	if n, _ := res.RowsAffected(); n != 1 {
		fail(w, 429, "本月 AI 请求额度已用完或已暂停，请联系管理员")
		return nil
	}
	return m
}
func (m *meter) success(usage tokenUsage) {
	if usage.Total < 0 || usage.Total > 1e9 {
		usage.Total = 0
	}
	_, _ = db.Exec(`UPDATE ai_calls SET ok=ok+1,tokens=tokens+? WHERE owner=? AND month=? AND kind=?`, usage.Total, m.owner, m.month, m.kind)
}

type accountUsage struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Cap    int64  `json:"cap"`
	Rev    int64  `json:"rev"`
	Calls  int64  `json:"calls"`
	Ok     int64  `json:"ok"`
	Tokens int64  `json:"tokens"`
	Draw   int64  `json:"draw"`
	Edit   int64  `json:"edit"`
}

func usageReport(w http.ResponseWriter, r *http.Request, u user, admin bool) {
	if admin && !u.Admin {
		fail(w, 403, "无权查看")
		return
	}
	if r.Method == "POST" {
		if !admin {
			fail(w, 403, "无权修改")
			return
		}
		var c struct{ ID, Cap, Rev int64 }
		if !parse(w, r, &c, 1024) {
			return
		}
		if c.ID < 1 || c.Cap < -1 || c.Cap > 1000000 || c.Rev < 0 {
			fail(w, 400, "额度须为 -1 至 1000000 的整数")
			return
		}
		var res sql.Result
		var e error
		if c.Rev == 0 {
			res, e = db.Exec(`INSERT OR IGNORE INTO ai_limits SELECT id,?,1 FROM users WHERE id=?`, c.Cap, c.ID)
		} else {
			res, e = db.Exec(`UPDATE ai_limits SET cap=?,rev=rev+1 WHERE owner=? AND rev=?`, c.Cap, c.ID, c.Rev)
		}
		if e != nil {
			fail(w, 500, "额度更新失败")
			return
		}
		if n, _ := res.RowsAffected(); n != 1 {
			fail(w, 409, "账号或额度已改变，请刷新")
			return
		}
	}
	month := monthUTC()
	only := u.ID
	if admin {
		only = 0
	}
	rows, e := db.Query(`SELECT u.id,u.name,COALESCE(l.cap,-1),COALESCE(l.rev,0),COALESCE(sum(c.calls),0),COALESCE(sum(c.ok),0),COALESCE(sum(c.tokens),0),COALESCE(sum(CASE WHEN kind='generate' THEN calls END),0),COALESCE(sum(CASE WHEN kind='edit' THEN calls END),0)
 FROM users u LEFT JOIN ai_limits l ON u.id=l.owner LEFT JOIN ai_calls c ON u.id=c.owner AND c.month=? WHERE ?=0 OR u.id=? GROUP BY u.id ORDER BY u.id`, month, only, only)
	if e != nil {
		fail(w, 500, "无法读取用量")
		return
	}
	defer rows.Close()
	data := []accountUsage{}
	for rows.Next() {
		var a accountUsage
		if rows.Scan(&a.ID, &a.Name, &a.Cap, &a.Rev, &a.Calls, &a.Ok, &a.Tokens, &a.Draw, &a.Edit) != nil {
			fail(w, 500, "无法统计")
			return
		}
		data = append(data, a)
	}
	if rows.Err() != nil {
		fail(w, 500, "读取失败")
		return
	}
	reply(w, map[string]any{"month": month, "users": data})
}
