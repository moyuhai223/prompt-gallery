package main

import (
	"bytes"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type work struct {
	Rating    int      `json:"rating,omitempty"`
	Color     string   `json:"color,omitempty"`
	ColorName string   `json:"colorName,omitempty"`
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Cat       string   `json:"cat"`
	Prompt    string   `json:"prompt"`
	Engine    string   `json:"engine"`
	Negative  string   `json:"negative"`
	Params    string   `json:"params"`
	Memo      string   `json:"memo"`
	Tags      string   `json:"tags"`
	Time      int64    `json:"time"`
	Updated   int64    `json:"updated"`
	Star      bool     `json:"star"`
	Images    []string `json:"images"`
}
type change struct {
	FromJobs []resultSource `json:"fromJobs,omitempty"`
	Rev      int64
	Rows     []work
	Remove   []string
	Restore  string
	Purge    string
	Settings json.RawMessage
}

var labelColor = regexp.MustCompile(`^#[a-fA-F0-9]{6}$`)
var validID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var imageURL = regexp.MustCompile(`^/media/[0-9a-f]{32}$`)

func state(w http.ResponseWriter, u user) {
	tx, e := db.Begin()
	if e != nil {
		fail(w, 500, "读取失败")
		return
	}
	defer tx.Rollback()
	var prefs string
	var rev int64
	if tx.QueryRow("SELECT rev,prefs FROM users WHERE id=?", u.ID).Scan(&rev, &prefs) != nil {
		fail(w, 500, "未找到账号")
		return
	}
	rs, e := tx.Query("SELECT doc FROM works WHERE owner=?", u.ID)
	if e != nil {
		fail(w, 500, "读取失败")
		return
	}
	defer rs.Close()
	docs := []json.RawMessage{}
	for rs.Next() {
		var s string
		if rs.Scan(&s) != nil {
			fail(w, 500, "读取失败")
			return
		}
		docs = append(docs, json.RawMessage(s))
	}
	rs.Close()
	shapes, sizes, ge := coverGeometry(tx, u.ID)
	if ge != nil {
		fail(w, 500, "读取画幅失败")
		return
	}
	bin, err := trashList(tx, u.ID)
	if err != nil || rs.Err() != nil || tx.Commit() != nil {
		fail(w, 500, "读取失败")
		return
	}
	policy, err := readPolicy(db)
	if err != nil {
		fail(w, 500, "无法读取安全设置")
		return
	}
	reply(w, map[string]any{"private": policy.Private, "owner": u.ID, "name": u.Name, "admin": u.Admin, "rev": rev, "prefs": json.RawMessage(prefs), "shapes": shapes, "sizes": sizes, "items": docs, "trash": bin})
}
func save(w http.ResponseWriter, r *http.Request, u user) {
	var c change
	if !parse(w, r, &c, 16<<20) {
		return
	}
	if len(c.Settings) > 64<<10 {
		fail(w, 400, "设置过大")
		return
	}
	tx, e := db.Begin()
	if e != nil {
		fail(w, 500, "数据库忙")
		return
	}
	defer tx.Rollback()
	res, e := tx.Exec("UPDATE users SET rev=rev+1 WHERE id=? AND rev=? AND disabled=0", u.ID, c.Rev)
	if e != nil {
		fail(w, 500, "保存失败")
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		fail(w, 409, "其他窗口已修改作品，请保留未保存内容并刷新页面")
		return
	}
	if c.FromJobs != nil && !currentResults(tx, u.ID, c) {
		fail(w, 409, "所选结果已变化、已入库或已清理，请刷新后重新选择")
		return
	}
	if len(c.Settings) > 0 && string(c.Settings) != "null" {
		var obj map[string]any
		if json.Unmarshal(c.Settings, &obj) != nil {
			fail(w, 400, "设置错误")
			return
		}
		_, e = tx.Exec("UPDATE users SET prefs=? WHERE id=?", string(c.Settings), u.ID)
	}
	dirty := map[string]bool{}
	clear := func(id string) {
		if e == nil {
			_, e = tx.Exec("DELETE FROM links WHERE owner=? AND work=?", u.ID, id)
		}
		dirty[id] = true
	}
	if e != nil {
		fail(w, 500, "设置保存失败")
		return
	}
	if c.Restore != "" || c.Purge != "" {
		if len(c.Rows)+len(c.Remove) != 0 || (c.Restore != "" && c.Purge != "") {
			fail(w, 400, "请单独处理回收站作品")
			return
		}
		if c.Restore != "" {
			e = recoverWork(tx, u.ID, c.Restore)
		} else {
			e = purgeWork(tx, u.ID, c.Purge)
		}
		if e != nil {
			fail(w, 409, "作品已过期或不可用，请刷新")
			return
		}
	}
	for _, id := range c.Remove {
		if !validID.MatchString(id) || dirty[id] || discard(tx, u.ID, id) != nil {
			fail(w, 409, "无法移入回收站，请刷新")
			return
		}
		dirty[id] = true
	}
	for _, v := range c.Rows {
		if v.Rating < 0 || v.Rating > 5 || len([]rune(v.ColorName)) > 24 || v.Color != "" && !labelColor.MatchString(v.Color) || v.Color == "" && v.ColorName != "" {
			fail(w, 400, "评分或颜色标记无效")
			return
		}
		if !validID.MatchString(v.ID) || dirty[v.ID] || strings.TrimSpace(v.Name) == "" || strings.TrimSpace(v.Prompt) == "" || v.Cat == "" || len(v.Cat) > 128 || len(v.Name) > 400 || len(v.Tags) > 2048 || len(v.Images) < 1 || len(v.Images) > 20 {
			fail(w, 400, "请检查标题、分类、提示词和图片数量（1–20 张）")
			return
		}
		var removed bool
		if tx.QueryRow("SELECT EXISTS(SELECT 1 FROM trash WHERE owner=? AND work=?)", u.ID, v.ID).Scan(&removed) != nil || removed {
			fail(w, 409, "此作品已在回收站，请先恢复")
			return
		}
		if saveVersion(tx, u.ID, v) != nil {
			fail(w, 500, "版本保存失败")
			return
		}
		clear(v.ID)
		for _, src := range v.Images {
			if !imageURL.MatchString(src) {
				fail(w, 400, "图片地址无效")
				return
			}
			id := src[7:]
			var ok int
			if tx.QueryRow("SELECT 1 FROM media WHERE owner=? AND id=?", u.ID, id).Scan(&ok) != nil {
				fail(w, 400, "图片已失效，请重新上传")
				return
			}
			if e == nil {
				_, e = tx.Exec("INSERT OR IGNORE INTO links VALUES(?,?,?)", u.ID, v.ID, id)
			}
		}
		data, _ := json.Marshal(v)
		if e == nil {
			_, e = tx.Exec("INSERT INTO works VALUES(?,?,?) ON CONFLICT(owner,id) DO UPDATE SET doc=excluded.doc", u.ID, v.ID, string(data))
		}
	}
	bin, err := trashList(tx, u.ID)
	if e != nil || err != nil || tx.Commit() != nil {
		fail(w, 500, "保存失败，检查服务器剩余空间")
		return
	}
	reply(w, map[string]any{"rev": c.Rev + 1, "trash": bin})
}

var processing = make(chan struct{}, 1)

func upload(w http.ResponseWriter, r *http.Request, u user) {
	select {
	case processing <- struct{}{}:
		defer func() { <-processing }()
	default:
		fail(w, 429, "另一张图片正在处理，请稍后再试")
		return
	}
	// A history save uses the same image validation, thumbnail and storage
	// pipeline as a file upload without downloading and re-uploading the image.
	fromJob := r.URL.Query().Get("fromJob") == "1"
	var b []byte
	var e error
	var job struct {
		Work    string
		Attempt int
	}
	if fromJob {
		if !parse(w, r, &job, 1024) {
			return
		}
		if !validID.MatchString(job.Work) || job.Attempt < 1 {
			fail(w, 400, "请检查临时结果标识")
			return
		}
		e = db.QueryRowContext(r.Context(), `SELECT output FROM draw_jobs j WHERE j.owner=? AND j.work=? AND j.attempt=? AND `+importableResult, u.ID, job.Work, job.Attempt).Scan(&b)
		if e == sql.ErrNoRows {
			fail(w, 404, "临时结果已变化、已入库或不可用，请刷新历史")
			return
		}
		if e != nil {
			fail(w, 503, "暂时无法读取临时图片")
			return
		}
	} else {
		b, e = io.ReadAll(http.MaxBytesReader(w, r.Body, 30<<20))
		if e != nil {
			fail(w, 413, "图片不能超过 30 MB")
			return
		}
	}
	cfg, kind, thumb := makeThumb(w, b, 720)
	if thumb == nil {
		return
	}
	id := hex.EncodeToString(random(16))
	e = storeOriginal(r.Context(), u.ID, id, "image/"+kind, b, thumb, time.Now().Unix())
	if e != nil {
		fail(w, 500, "图片保存失败")
		return
	}
	if fromJob {
		res, err := db.ExecContext(r.Context(), `INSERT INTO draw_copies(owner,work,attempt,image)
   SELECT j.owner,j.work,j.attempt,? FROM draw_jobs j WHERE j.owner=? AND j.work=? AND j.attempt=? AND `+importableResult, id, u.ID, job.Work, job.Attempt)
		if err != nil {
			fail(w, 503, "临时图片登记失败，请稍后再试")
			return
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			fail(w, 409, "临时结果已变化，请刷新历史")
			return
		}
		reply(w, map[string]any{"url": "/media/" + id, "width": cfg.Width, "height": cfg.Height})
		return
	}
	reply(w, "/media/"+id)
}
func makeThumb(w http.ResponseWriter, b []byte, limit int) (image.Config, string, []byte) {
	cfg, kind, e := image.DecodeConfig(bytes.NewReader(b))
	if e != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 16384 || cfg.Height > 16384 || int64(cfg.Width)*int64(cfg.Height) > 24000000 {
		fail(w, 400, "仅支持 JPEG、PNG、WebP、GIF，最多 2400 万像素")
		return image.Config{}, "", nil
	}
	src, _, e := image.Decode(bytes.NewReader(b))
	if e != nil {
		fail(w, 400, "无法解码图片")
		return image.Config{}, "", nil
	}
	scale := max(cfg.Width, cfg.Height, limit)
	dst := image.NewRGBA(image.Rect(0, 0, max(1, cfg.Width*limit/scale), max(1, cfg.Height*limit/scale)))
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
	var thumb bytes.Buffer
	if jpeg.Encode(&thumb, dst, &jpeg.Options{Quality: 86}) != nil {
		fail(w, 500, "生成缩略图失败")
		return image.Config{}, "", nil
	}
	return cfg, kind, thumb.Bytes()
}
func media(w http.ResponseWriter, r *http.Request, u user) {
	var data []byte
	var mime string
	q := `SELECT mime,original FROM media WHERE owner=? AND id=?`
	if r.URL.Query().Get("thumb") == "1" {
		q = `SELECT 'image/jpeg',thumb FROM media WHERE owner=? AND id=?`
	}
	if !imageURL.MatchString(r.URL.Path) || db.QueryRow(q, u.ID, r.URL.Path[7:]).Scan(&mime, &data) != nil {
		fail(w, 404, "图片不存在")
		return
	}
	if len(data) == 0 && r.URL.Query().Get("thumb") != "1" {
		var e error
		data, e = fetchOriginal(r.Context(), db, u.ID, r.URL.Path[7:])
		if e != nil {
			fail(w, 502, "无法读取云端原图，请联系管理员")
			return
		}
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Write(data)
}
