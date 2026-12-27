package main

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"net/http"
	"os"
	"strings"
)

// Use the same small thumbnail header for filtering and reserving card space.
// Never read an original (including cloud-backed media) to lay out the gallery.
func coverGeometry(tx *sql.Tx, owner int64) (map[string]string, map[string][2]int, error) {
	rows, e := tx.Query(`SELECT m.id,substr(m.thumb,1,4096) FROM works w JOIN media m ON m.owner=w.owner AND m.id=substr(json_extract(w.doc,'$.images[0]'),8) WHERE w.owner=?`, owner)
	if e != nil {
		return nil, nil, e
	}
	defer rows.Close()
	shapes := map[string]string{}
	sizes := map[string][2]int{}
	for rows.Next() {
		var id string
		var b []byte
		if e = rows.Scan(&id, &b); e != nil {
			return nil, nil, e
		}
		key := "/media/" + id
		if _, seen := sizes[key]; seen {
			continue
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
		if err != nil || cfg.Width < 1 || cfg.Height < 1 {
			continue
		}
		k := "square"
		if cfg.Width > cfg.Height {
			k = "wide"
		} else if cfg.Width < cfg.Height {
			k = "tall"
		}
		shapes[key] = k
		sizes[key] = [2]int{cfg.Width, cfg.Height}
	}
	return shapes, sizes, rows.Err()
}

var zipSlot = make(chan struct{}, 1)

func downloadZIP(w http.ResponseWriter, r *http.Request, u user) {
	var x struct {
		IDs []string
		Rev int64
	}
	if !parse(w, r, &x, 4096) {
		return
	}
	if len(x.IDs) < 1 || len(x.IDs) > 50 {
		fail(w, 400, "请选择 1–50 件作品")
		return
	}
	select {
	case zipSlot <- struct{}{}:
		defer func() { <-zipSlot }()
	default:
		fail(w, 429, "已有下载正在打包")
		return
	}
	var rev int64
	if db.QueryRow(`SELECT rev FROM users WHERE id=? AND disabled=0`, u.ID).Scan(&rev) != nil || rev != x.Rev {
		fail(w, 409, "请刷新作品库")
		return
	}
	f, e := os.CreateTemp("", "prompt-export-*.zip")
	if e != nil {
		fail(w, 500, "无法创建临时文件")
		return
	}
	defer os.Remove(f.Name())
	defer f.Close()
	z := zip.NewWriter(f)
	seen := map[string]bool{}
	var total int64
	for i, id := range x.IDs {
		var doc string
		var v work
		if seen[id] || !validID.MatchString(id) || db.QueryRow(`SELECT doc FROM works WHERE owner=? AND id=?`, u.ID, id).Scan(&doc) != nil || json.Unmarshal([]byte(doc), &v) != nil {
			fail(w, 404, "未找到本人作品")
			return
		}
		seen[id] = true
		for j, src := range v.Images {
			if !imageURL.MatchString(src) {
				fail(w, 400, "图片无效")
				return
			}
			var mime string
			var b []byte
			if db.QueryRow(`SELECT mime,original FROM media WHERE owner=? AND id=?`, u.ID, src[7:]).Scan(&mime, &b) != nil {
				fail(w, 404, "图片不存在")
				return
			}
			if len(b) == 0 {
				b, e = fetchOriginal(r.Context(), db, u.ID, src[7:])
				if e != nil {
					fail(w, 502, "无法读取云端原图")
					return
				}
			}
			total += int64(len(b))
			if total > 256<<20 {
				fail(w, 413, "原图合计超过 256 MiB，请减少选择数量")
				return
			}
			ext := strings.TrimPrefix(mime, "image/")
			switch ext {
			case "jpeg", "webp", "png", "gif":
			default:
				fail(w, 400, "格式无效")
				return
			}
			entry, err := z.CreateHeader(&zip.FileHeader{Name: fmt.Sprintf("%02d-%s/%02d.%s", i+1, id, j+1, ext), Method: zip.Store})
			if err != nil {
				fail(w, 500, "打包失败")
				return
			}
			if _, err = entry.Write(b); err != nil {
				fail(w, 500, "空间不足")
				return
			}
		}
	}
	if z.Close() != nil || db.QueryRow(`SELECT rev FROM users WHERE id=? AND disabled=0`, u.ID).Scan(&rev) != nil || rev != x.Rev {
		fail(w, 409, "作品已改变或打包失败，请重试")
		return
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		fail(w, 500, "无法读取压缩包")
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="prompt-originals.zip"`)
	io.Copy(w, f)
}
