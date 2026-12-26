package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

// Text-only assets have their own revision and never participate in public shares.
const librarySchema = `CREATE TABLE IF NOT EXISTS prompt_library(owner INTEGER PRIMARY KEY,rev INTEGER NOT NULL,doc TEXT NOT NULL);`

type libraryFolder struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Parent string `json:"parent"`
}
type libraryNote struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Folder string `json:"folder"`
	Body   string `json:"body"`
	Star   bool   `json:"star"`
}
type libraryData struct {
	Rev     int64           `json:"rev"`
	Folders []libraryFolder `json:"folders"`
	Notes   []libraryNote   `json:"notes"`
}

func (l libraryData) valid() bool {
	if len(l.Folders) > 150 || len(l.Notes) > 1000 || l.Rev < 0 {
		return false
	}
	parents := map[string]string{}
	seen := map[string]bool{}
	good := func(id, name string) bool {
		if !validID.MatchString(id) || seen[id] || strings.TrimSpace(name) == "" || len(name) > 360 {
			return false
		}
		seen[id] = true
		return true
	}
	for _, f := range l.Folders {
		if !good(f.ID, f.Name) {
			return false
		}
		parents[f.ID] = f.Parent
	}
	for id := range parents {
		for depth, p := 0, id; p != ""; depth++ {
			next, ok := parents[p]
			if depth >= 8 || !ok {
				return false
			}
			p = next
		}
	}
	for _, n := range l.Notes {
		_, ok := parents[n.Folder]
		if !good(n.ID, n.Name) || strings.TrimSpace(n.Body) == "" || len(n.Body) > 64000 || (n.Folder != "" && !ok) {
			return false
		}
	}
	return true
}
func library(w http.ResponseWriter, r *http.Request, u user) {
	if r.Method == "GET" {
		var doc string
		err := db.QueryRow(`SELECT doc FROM prompt_library WHERE owner=?`, u.ID).Scan(&doc)
		if errors.Is(err, sql.ErrNoRows) {
			reply(w, libraryData{Folders: []libraryFolder{}, Notes: []libraryNote{}})
			return
		}
		if err != nil {
			fail(w, 500, "无法读取提示词库")
			return
		}
		reply(w, json.RawMessage(doc))
		return
	}
	var l libraryData
	if !parse(w, r, &l, 2<<20) {
		return
	}
	if !l.valid() {
		fail(w, 400, "请检查名称、内容和目录结构（最多 8 层、150 个目录、1000 条提示词）")
		return
	}
	l.Rev++
	doc, _ := json.Marshal(l)
	if len(doc) > 2<<20 {
		fail(w, 400, "提示词库容量上限为 2 MB")
		return
	}
	var res sql.Result
	var err error
	if l.Rev == 1 {
		res, err = db.Exec(`INSERT OR IGNORE INTO prompt_library VALUES(?,?,?)`, u.ID, l.Rev, string(doc))
	} else {
		res, err = db.Exec(`UPDATE prompt_library SET rev=?,doc=? WHERE owner=? AND rev=?`, l.Rev, string(doc), u.ID, l.Rev-1)
	}
	if err != nil {
		fail(w, 500, "保存失败")
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		fail(w, 409, "其他窗口已修改提示词库，请保留草稿并重新打开")
		return
	}
	reply(w, map[string]int64{"rev": l.Rev})
}
