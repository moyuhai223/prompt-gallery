package main

import (
	"bytes"
	"encoding/base64"
	"html"
	"image/png"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"
)

const siteSchema = `CREATE TABLE IF NOT EXISTS branding(id INTEGER PRIMARY KEY CHECK(id=1), name TEXT NOT NULL, logo TEXT NOT NULL, rev INTEGER NOT NULL);
INSERT OR IGNORE INTO branding VALUES(1,'Prompt.','',0);`

type identity struct {
	Name string `json:"name"`
	Logo string `json:"logo"`
	Rev  int64  `json:"rev"`
}

func brand() (identity, error) {
	var x identity
	err := db.QueryRow("SELECT name,logo,rev FROM branding WHERE id=1").Scan(&x.Name, &x.Logo, &x.Rev)
	return x, err
}

// Only substitute in the server-rendered HTML shell, never in JavaScript.
func branded(body []byte) string {
	// Insert trusted, embedded CSS without relaxing the inline-only style CSP.
	// Branding data is escaped separately and is never parsed as a template.
	const marker = `<!--shared-ui-->`
	style := `<style>` + sharedUI + `</style>`
	x, err := brand()
	if err != nil {
		return strings.Replace(string(body), marker, style, 1)
	}
	logo := ""
	if x.Logo != "" {
		logo = `<img src="` + html.EscapeString(x.Logo) + `" alt="" width="30" height="30">`
	}
	return strings.NewReplacer(`Prompt.`, html.EscapeString(x.Name), `<!--site-logo-->`, logo, marker, style).Replace(string(body))
}
func safeLogo(value string) (string, bool) {
	if value == "" {
		return "", true
	}
	const prefix = "data:image/png;base64,"
	raw, ok := strings.CutPrefix(value, prefix)
	if !ok {
		return "", false
	}
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return "", false
	}
	c, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil || c.Width > 128 || c.Height > 128 {
		return "", false
	}
	im, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return "", false
	}
	var out bytes.Buffer
	if png.Encode(&out, im) != nil {
		return "", false
	}
	return prefix + base64.StdEncoding.EncodeToString(out.Bytes()), true
}
func siteAdmin(w http.ResponseWriter, r *http.Request) {
	if r.Method == "POST" {
		var x identity
		if !parse(w, r, &x, 128<<10) {
			return
		}
		x.Name = strings.TrimSpace(x.Name)
		if x.Name == "" || utf8.RuneCountInString(x.Name) > 32 || strings.IndexFunc(x.Name, unicode.IsControl) >= 0 {
			fail(w, 400, "站点名称需为 1–32 个字符")
			return
		}
		logo, ok := safeLogo(x.Logo)
		if !ok {
			fail(w, 400, "站点图标无效")
			return
		}
		res, err := db.Exec("UPDATE branding SET name=?,logo=?,rev=rev+1 WHERE id=1 AND rev=?", x.Name, logo, x.Rev)
		if err != nil {
			fail(w, 500, "站点保存失败")
			return
		}
		if n, _ := res.RowsAffected(); n != 1 {
			fail(w, 409, "站点设置已变更，请重新打开管理后台")
			return
		}
		reply(w, true)
		return
	}
	x, err := brand()
	if err != nil {
		fail(w, 500, "无法读取站点设置")
		return
	}
	// Aggregate only. Do not expose other accounts' prompts, titles or image IDs.
	rows, err := db.Query(`SELECT u.name,(SELECT count(*) FROM works WHERE owner=u.id),
 (SELECT count(*) FROM trash WHERE owner=u.id),count(m.id),coalesce(sum(length(m.original)+length(m.thumb)+coalesce(c.bytes,0)),0)
 FROM users u LEFT JOIN media m ON u.id=m.owner LEFT JOIN cloud_media c ON c.owner=m.owner AND c.id=m.id GROUP BY u.id ORDER BY u.id`)
	if err != nil {
		fail(w, 500, "无法统计媒体用量")
		return
	}
	defer rows.Close()
	type usage struct {
		Name                        string
		Works, Trash, Images, Bytes int64
	}
	stats := []usage{}
	for rows.Next() {
		var n usage
		if rows.Scan(&n.Name, &n.Works, &n.Trash, &n.Images, &n.Bytes) != nil {
			fail(w, 500, "统计失败")
			return
		}
		stats = append(stats, n)
	}
	if rows.Err() != nil {
		fail(w, 500, "统计失败")
		return
	}
	reply(w, map[string]any{"site": x, "usage": stats})
}
