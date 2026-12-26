package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/jpeg"
	"net/http"
	"sort"

	"golang.org/x/image/draw"
)

// The cache is an optimization only. Every read is joined to live works, never
// to version/trash references. Neither query photos nor provider data are cached.
const visualSchema = `CREATE TABLE IF NOT EXISTS visual_v1(
 owner INTEGER NOT NULL,image TEXT NOT NULL,grid BLOB NOT NULL,PRIMARY KEY(owner,image));
 CREATE TRIGGER IF NOT EXISTS drop_visual AFTER DELETE ON media BEGIN
 DELETE FROM visual_v1 WHERE owner=OLD.owner AND image=OLD.id; END;`
const visualPage = 32
const visualLimit = 20000
const cells = 8 * 8 * 3

var visualSlots = make(chan struct{}, 2)

type visualRequest struct {
	Action, Image, Work, Src string
	Rev                      int64
	Threshold                int
}
type visualItem struct {
	Work  string `json:"work"`
	Src   string `json:"src"`
	Score int    `json:"score,omitempty"`
	grid  []byte
	mean  int
}
type visualPair struct {
	Left  visualItem `json:"left"`
	Right visualItem `json:"right"`
	Score int        `json:"score"`
}

// Normalize scale and compression artifacts with area-filtered color cells.
// A visual score is a heuristic, not proof of identical content.
func visualGrid(b []byte) []byte {
	cfg, e := jpeg.DecodeConfig(bytes.NewReader(b))
	if e != nil || cfg.Width > 1280 || cfg.Height > 1280 {
		return []byte{}
	}
	src, e := jpeg.Decode(bytes.NewReader(b))
	if e != nil {
		return []byte{}
	}
	dst := image.NewRGBA(image.Rect(0, 0, 8, 8))
	draw.BiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	grid := make([]byte, 0, cells)
	for i := 0; i < len(dst.Pix); i += 4 {
		grid = append(grid, dst.Pix[i:i+3]...)
	}
	return grid
}
func visualAbs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
func visualScore(a, b []byte) int {
	distance, edges := 0, 0
	for i, x := range a {
		delta := int(x) - int(b[i])
		distance += visualAbs(delta)
		if i%24 >= 3 {
			edges += visualAbs(delta - int(a[i-3]) + int(b[i-3]))
		}
		if i >= 24 {
			edges += visualAbs(delta - int(a[i-24]) + int(b[i-24]))
		}
	}
	return max(0, 100-(distance*3+edges+cells*2)/(cells*4))
}

// Bound each indexing call. Read small JPEG thumbnails, close the result set,
// then decode outside the DB lock. This also works for private remote originals.
func indexVisual(ctx context.Context, owner int64) (int, error) {
	rows, e := db.QueryContext(ctx, `SELECT m.id,m.thumb FROM media m WHERE m.owner=?
 AND NOT EXISTS(SELECT 1 FROM visual_v1 v WHERE v.owner=m.owner AND v.image=m.id)
 AND EXISTS(SELECT 1 FROM links l JOIN works w ON w.owner=l.owner AND w.id=l.work WHERE l.owner=m.owner AND l.image=m.id) LIMIT ?`, owner, visualPage)
	if e != nil {
		return 0, e
	}
	var pending []visualItem
	for rows.Next() {
		var v visualItem
		if e = rows.Scan(&v.Src, &v.grid); e != nil {
			rows.Close()
			return 0, e
		}
		pending = append(pending, v)
	}
	rows.Close()
	if e = rows.Err(); e != nil || len(pending) == 0 {
		return 0, e
	}
	for i := range pending {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		pending[i].grid = visualGrid(pending[i].grid)
	}
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return 0, e
	}
	defer tx.Rollback()
	for _, v := range pending {
		if _, e = tx.ExecContext(ctx, `INSERT OR IGNORE INTO visual_v1 SELECT owner,id,? FROM media WHERE owner=? AND id=?`, v.grid, owner, v.Src); e != nil {
			return 0, e
		}
	}
	return len(pending), tx.Commit()
}

func visualLibrary(ctx context.Context, u user) ([]visualItem, int, error) {
	rows, e := db.QueryContext(ctx, `SELECT l.work,l.image,v.grid FROM links l JOIN works w ON w.owner=l.owner AND w.id=l.work
 JOIN visual_v1 v ON v.owner=l.owner AND v.image=l.image WHERE l.owner=? ORDER BY l.work,l.image LIMIT ?`, u.ID, visualLimit+1)
	if e != nil {
		return nil, 0, e
	}
	defer rows.Close()
	var all []visualItem
	skipped := 0
	for rows.Next() {
		var v visualItem
		if e = rows.Scan(&v.Work, &v.Src, &v.grid); e != nil {
			return nil, 0, e
		}
		if len(v.grid) != cells {
			skipped++
			continue
		}
		v.Src = "/media/" + v.Src
		for _, x := range v.grid {
			v.mean += int(x)
		}
		all = append(all, v)
	}
	return all, skipped, rows.Err()
}
func closestVisual(query []byte, items []visualItem, exclude string, limit int) []visualItem {
	best := map[string]visualItem{}
	for _, item := range items {
		if item.Work == exclude {
			continue
		}
		item.Score = visualScore(query, item.grid)
		if previous, ok := best[item.Work]; !ok || previous.Score < item.Score {
			best[item.Work] = item
		}
	}
	hits := make([]visualItem, 0, len(best))
	for _, v := range best {
		hits = append(hits, v)
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score == hits[j].Score {
			return hits[i].Work < hits[j].Work
		}
		return hits[i].Score > hits[j].Score
	})
	return hits[:min(len(hits), limit)]
}

// Sorted brightness gives a lower bound on absolute color distance. Limit
// worst-case cost for very uniform collections and surface incomplete scans.
func visualPairs(ctx context.Context, items []visualItem, threshold int) ([]visualPair, bool) {
	sort.SliceStable(items, func(i, j int) bool { return items[i].mean < items[j].mean })
	seen := map[[2]string]int{}
	pairs := []visualPair{}
	count := 0
	partial := false
outer:
	for i, left := range items {
		if ctx.Err() != nil {
			return nil, true
		}
		for _, right := range items[i+1:] {
			if (right.mean-left.mean)*3 > (101-threshold)*cells*4 {
				break
			}
			if left.Work == right.Work {
				continue
			}
			count++
			if count > 1000000 {
				partial = true
				break outer
			}
			score := visualScore(left.grid, right.grid)
			if score < threshold {
				continue
			}
			key := [2]string{min(left.Work, right.Work), max(left.Work, right.Work)}
			pair := visualPair{left, right, score}
			if pos, ok := seen[key]; ok {
				if pairs[pos].Score < score {
					pairs[pos] = pair
				}
				continue
			}
			if len(pairs) >= 5000 {
				partial = true
				break outer
			}
			seen[key] = len(pairs)
			pairs = append(pairs, pair)
		}
	}
	sort.SliceStable(pairs, func(i, j int) bool { return pairs[i].Score > pairs[j].Score })
	return pairs[:min(len(pairs), 60)], partial || len(pairs) > 60
}

func visualAPI(w http.ResponseWriter, r *http.Request, u user) {
	select {
	case visualSlots <- struct{}{}:
		defer func() { <-visualSlots }()
	default:
		fail(w, 429, "图片索引正忙，请稍后重试")
		return
	}
	var q visualRequest
	if !parse(w, r, &q, 3<<20) {
		return
	}
	ctx := r.Context()
	fresh := func() bool {
		var rev int64
		return db.QueryRowContext(ctx, `SELECT rev FROM users WHERE id=? AND disabled=0`, u.ID).Scan(&rev) == nil && q.Rev == rev
	}
	if !fresh() {
		fail(w, 409, "作品库已变化，请刷新后重试")
		return
	}
	var query []byte
	switch q.Action {
	case "index":
		n, e := indexVisual(ctx, u.ID)
		if e != nil {
			fail(w, 503, "暂时无法建立图片索引")
			return
		}
		reply(w, map[string]any{"count": n, "more": n == visualPage})
		return
	case "search":
		b, e := base64.StdEncoding.DecodeString(q.Image)
		if e == nil && len(b) <= 2<<20 {
			query = visualGrid(b)
		}
		if len(query) != cells {
			fail(w, 400, "请发送最长边不超过 1280 像素的 JPEG 预览")
			return
		}
		q.Work = ""
	case "related":
		if !validID.MatchString(q.Work) || !imageURL.MatchString(q.Src) {
			fail(w, 400, "请选择作品中的图片")
			return
		}
	case "pairs":
		if q.Threshold < 85 || q.Threshold > 100 {
			fail(w, 400, "相似度阈值应为 85–100")
			return
		}
	default:
		fail(w, 400, "不支持的图片检索方式")
		return
	}
	all, skipped, e := visualLibrary(ctx, u)
	if e != nil {
		fail(w, 503, "无法读取图片索引")
		return
	}
	if !fresh() {
		fail(w, 409, "作品库已变化，请刷新后重试")
		return
	}
	partial := len(all)+skipped > visualLimit
	if len(all) > visualLimit {
		all = all[:visualLimit]
	}
	result := map[string]any{"scanned": len(all), "skipped": skipped, "partial": partial}
	if q.Action == "pairs" {
		pairs, more := visualPairs(ctx, all, q.Threshold)
		result["pairs"] = pairs
		result["partial"] = partial || more
	} else {
		limit := 24
		if q.Action == "related" {
			limit = 5
			for _, v := range all {
				if v.Work == q.Work && v.Src == q.Src {
					query = v.grid
					break
				}
			}
			if len(query) != cells {
				fail(w, 404, "此图片不在可用索引中")
				return
			}
		}
		result["hits"] = closestVisual(query, all, q.Work, limit)
	}
	reply(w, result)
}
