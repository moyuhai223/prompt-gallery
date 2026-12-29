package main

import (
	"database/sql"
	"net/http"
	"time"
)

const usageSchema = `CREATE TABLE IF NOT EXISTS draw_budgets(owner INTEGER PRIMARY KEY, budget INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS draw_spend(owner INTEGER NOT NULL,month TEXT NOT NULL,spent INTEGER NOT NULL,unpriced INTEGER NOT NULL,PRIMARY KEY(owner,month));
CREATE TABLE IF NOT EXISTS ai_limits(owner INTEGER PRIMARY KEY, cap INTEGER NOT NULL,rev INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS ai_calls(owner INTEGER NOT NULL,month TEXT NOT NULL,kind TEXT NOT NULL,calls INTEGER NOT NULL DEFAULT 0,ok INTEGER NOT NULL DEFAULT 0,tokens INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(owner,month,kind));
CREATE TABLE IF NOT EXISTS draw_model_usage(
 owner INTEGER NOT NULL,month TEXT NOT NULL,model TEXT NOT NULL,
 calls INTEGER NOT NULL,ok INTEGER NOT NULL DEFAULT 0,spent INTEGER NOT NULL,unpriced INTEGER NOT NULL,
 PRIMARY KEY(owner,month,model));`

// Only aggregate requests. Neither prompts, provider keys nor images are logged.
type meter struct {
	owner              int64
	month, kind, model string
}
type tokenUsage struct {
	Total int64 `json:"total_tokens"`
}

func monthUTC() string { return time.Now().UTC().Format("2006-01") }

// Reserve the request and the drawing estimate in the same transaction. A failed
// provider call can still be billed. Price -1 denotes a non-drawing request.
func reserve(w http.ResponseWriter, owner int64, kind string) *meter {
	m, problem := reserveCall(owner, kind, -1)
	if problem != nil {
		fail(w, problem.code, problem.msg)
	}
	return m
}
func reserveCall(owner int64, kind string, price int64) (*meter, *drawProblem) {
	return reserveModelCall(owner, kind, price, "")
}

// A single transaction charges both the monthly total and the model breakdown.
// This table is intentionally independent of expiring jobs. It holds no secrets,
// endpoint, request identifier, prompt, or images.
func reserveModelCall(owner int64, kind string, price int64, model string) (*meter, *drawProblem) {
	unavailable := problem(503, "usage_unavailable", "本站暂时无法核对用量", "尚未提交给服务商，请稍后再试。", false)
	m := &meter{owner: owner, month: monthUTC(), kind: kind, model: model}
	tx, e := db.Begin()
	if e != nil {
		return nil, unavailable
	}
	defer tx.Rollback()
	res, e := tx.Exec(`INSERT INTO ai_calls(owner,month,kind,calls)
 SELECT ?1,?2,?3,1 WHERE COALESCE((SELECT cap FROM ai_limits WHERE owner=?1),-1)<0
 OR (SELECT COALESCE(sum(calls),0) FROM ai_calls WHERE owner=?1 AND month=?2)<(SELECT cap FROM ai_limits WHERE owner=?1)
 ON CONFLICT(owner,month,kind) DO UPDATE SET calls=calls+1`, owner, m.month, kind)
	if e != nil {
		return nil, unavailable
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return nil, problem(429, "local_quota", "本月 AI 请求额度已用完或已暂停，请联系管理员", "在本站后台检查本月 AI 次数上限。", false)
	}
	if price >= 0 {
		var limit, spent int64
		if tx.QueryRow(`SELECT COALESCE((SELECT budget FROM draw_budgets WHERE owner=?1),-1), COALESCE((SELECT spent FROM draw_spend WHERE owner=?1 AND month=?2),0)`, owner, m.month).Scan(&limit, &spent) != nil {
			return nil, unavailable
		}
		if price > 10000000 || limit >= 0 && (price == 0 || spent+price > limit) {
			return nil, problem(429, "local_budget", "绘图预算不足或模型尚未定价，请联系管理员", "检查本站模型单价与月预算。", false)
		}
		if _, e = tx.Exec(`INSERT INTO draw_spend(owner,month,spent,unpriced) VALUES(?,?,?,?) ON CONFLICT(owner,month) DO UPDATE SET spent=spent+excluded.spent,unpriced=unpriced+excluded.unpriced`, owner, m.month, price, price == 0); e != nil {
			return nil, unavailable
		}
		if model != "" {
			if _, e = tx.Exec(`INSERT INTO draw_model_usage(owner,month,model,calls,spent,unpriced) VALUES(?,?,?,1,?,?)
       ON CONFLICT(owner,month,model) DO UPDATE SET calls=calls+1,spent=spent+excluded.spent,unpriced=unpriced+excluded.unpriced`, owner, m.month, model, price, price == 0); e != nil {
				return nil, unavailable
			}
		}
	}
	if tx.Commit() != nil {
		return nil, unavailable
	}
	return m, nil
}
func (m *meter) success(usage tokenUsage) {
	if usage.Total < 0 || usage.Total > 1e9 {
		usage.Total = 0
	}
	tx, e := db.Begin()
	if e != nil {
		return
	}
	defer tx.Rollback()
	if _, e = tx.Exec(`UPDATE ai_calls SET ok=ok+1,tokens=tokens+? WHERE owner=? AND month=? AND kind=?`, usage.Total, m.owner, m.month, m.kind); e != nil {
		return
	}
	if m.model != "" {
		if _, e = tx.Exec(`UPDATE draw_model_usage SET ok=ok+1 WHERE owner=? AND month=? AND model=?`, m.owner, m.month, m.model); e != nil {
			return
		}
	}
	_ = tx.Commit()
}

type modelUsage struct {
	Model    string `json:"model"`
	Calls    int64  `json:"calls"`
	OK       int64  `json:"ok"`
	Spent    int64  `json:"spent"`
	Unpriced int64  `json:"unpriced"`
}

type accountUsage struct {
	Budget   int64  `json:"budget"`
	Spent    int64  `json:"spent"`
	Unpriced int64  `json:"unpriced"`
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Cap      int64  `json:"cap"`
	Rev      int64  `json:"rev"`
	Calls    int64  `json:"calls"`
	Ok       int64  `json:"ok"`
	Tokens   int64  `json:"tokens"`
	Draw     int64  `json:"draw"`
	Edit     int64  `json:"edit"`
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
		var c struct {
			ID, Cap, Rev int64
			Budget       *int64
		}
		if !parse(w, r, &c, 1024) {
			return
		}
		if c.ID < 1 || c.Cap < -1 || c.Cap > 1000000 || c.Rev < 0 {
			fail(w, 400, "额度须为 -1 至 1000000 的整数")
			return
		}
		if c.Budget != nil && (*c.Budget < -1 || *c.Budget > 1000000000) {
			fail(w, 400, "预算须为 -1 至 1000000000 分")
			return
		}
		tx, e := db.Begin()
		if e != nil {
			fail(w, 503, "额度更新失败")
			return
		}
		defer tx.Rollback()
		var res sql.Result
		if c.Rev == 0 {
			res, e = tx.Exec(`INSERT OR IGNORE INTO ai_limits SELECT id,?,1 FROM users WHERE id=?`, c.Cap, c.ID)
		} else {
			res, e = tx.Exec(`UPDATE ai_limits SET cap=?,rev=rev+1 WHERE owner=? AND rev=?`, c.Cap, c.ID, c.Rev)
		}
		if e != nil {
			fail(w, 500, "额度更新失败")
			return
		}
		if n, _ := res.RowsAffected(); n != 1 {
			fail(w, 409, "账号或额度已改变，请刷新")
			return
		}
		if c.Budget != nil {
			_, e = tx.Exec(`INSERT INTO draw_budgets(owner,budget) VALUES(?,?) ON CONFLICT(owner) DO UPDATE SET budget=excluded.budget`, c.ID, *c.Budget)
		}
		if e != nil || tx.Commit() != nil {
			fail(w, 500, "预算保存失败")
			return
		}
	}
	month := monthUTC()
	only := u.ID
	if admin {
		only = 0
	}
	tx, e := db.Begin()
	if e != nil {
		fail(w, 503, "用量暂不可用")
		return
	}
	defer tx.Rollback()
	rows, e := tx.Query(`SELECT u.id,u.name,COALESCE(l.cap,-1),COALESCE(l.rev,0),COALESCE(sum(c.calls),0),COALESCE(sum(c.ok),0),COALESCE(sum(c.tokens),0),COALESCE(sum(CASE WHEN kind='generate' THEN calls END),0),COALESCE(sum(CASE WHEN kind='edit' THEN calls END),0)
,COALESCE(b.budget,-1),COALESCE(d.spent,0),COALESCE(d.unpriced,0)
 FROM users u LEFT JOIN draw_budgets b ON b.owner=u.id LEFT JOIN draw_spend d ON d.owner=u.id AND d.month=? LEFT JOIN ai_limits l ON u.id=l.owner LEFT JOIN ai_calls c ON u.id=c.owner AND c.month=? WHERE ?=0 OR u.id=? GROUP BY u.id ORDER BY u.id`, month, month, only, only)
	if e != nil {
		fail(w, 500, "无法读取用量")
		return
	}
	defer rows.Close()
	data := []accountUsage{}
	for rows.Next() {
		var a accountUsage
		if rows.Scan(&a.ID, &a.Name, &a.Cap, &a.Rev, &a.Calls, &a.Ok, &a.Tokens, &a.Draw, &a.Edit, &a.Budget, &a.Spent, &a.Unpriced) != nil {
			fail(w, 500, "无法统计")
			return
		}
		data = append(data, a)
	}
	if rows.Err() != nil {
		fail(w, 500, "读取失败")
		return
	}
	rows.Close()
	report := map[string]any{"month": month, "users": data}
	// Only the signed-in user can request their own per-model usage. The admin
	// report stays aggregate; the old totals remain authoritative after upgrade.
	if !admin {
		detail, e := tx.Query(`SELECT model,calls,ok,spent,unpriced FROM draw_model_usage WHERE owner=? AND month=? ORDER BY spent DESC,calls DESC,model`, u.ID, month)
		if e != nil {
			fail(w, 503, "模型费用暂不可用")
			return
		}
		defer detail.Close()
		list := []modelUsage{}
		for detail.Next() {
			var row modelUsage
			if detail.Scan(&row.Model, &row.Calls, &row.OK, &row.Spent, &row.Unpriced) != nil {
				fail(w, 503, "读取模型费用失败")
				return
			}
			list = append(list, row)
		}
		if detail.Err() != nil {
			fail(w, 503, "读取模型费用失败")
			return
		}
		report["models"] = list
	}
	tx.Rollback()
	reply(w, report)
}
