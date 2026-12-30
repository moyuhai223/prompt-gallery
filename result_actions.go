package main

import (
	"archive/zip"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
)

// A result is a particular successful attempt, not a slot in a batch.
type resultRef struct {
	Work    string
	Attempt int
}

func (v resultRef) valid() bool { return validID.MatchString(v.Work) && v.Attempt > 0 }

const liveResult = `owner=? AND work=? AND attempt=? AND state='done' AND length(output) BETWEEN 1 AND 31457280`

// Discard only the temporary bytes. Preserve the successful attempt, cost,
// idempotency, reference deadlines and links to independently imported media.
func discardResult(w http.ResponseWriter, r *http.Request, u user) {
	var v resultRef
	if !parse(w, r, &v, 1024) {
		return
	}
	if !v.valid() {
		fail(w, 400, "请选择一张生成结果")
		return
	}
	res, err := db.ExecContext(r.Context(), `UPDATE draw_jobs SET output=NULL,mime=NULL WHERE `+liveResult, u.ID, v.Work, v.Attempt)
	if err != nil {
		fail(w, 503, "暂时无法删除临时图，请刷新核对")
		return
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		fail(w, 409, "临时图已清理或发生变化，请刷新核对")
		return
	}
	reply(w, map[string]bool{"discarded": true})
}

// Share the export slot and size ceiling with the work-library exporter.
// Validate all the requested bytes before sending a single ZIP header.
func exportResults(w http.ResponseWriter, r *http.Request, u user) {
	var request struct{ Results []resultRef }
	if !parse(w, r, &request, 4096) {
		return
	}
	entries := request.Results
	if len(entries) < 1 || len(entries) > 20 {
		fail(w, 400, "请选择 1–20 张临时图")
		return
	}
	seen := make(map[string]bool, len(entries))
	for _, v := range entries {
		if !v.valid() || seen[v.Work] {
			fail(w, 400, "请选择不同的有效结果")
			return
		}
		seen[v.Work] = true
	}
	select {
	case zipSlot <- struct{}{}:
		defer func() { <-zipSlot }()
	default:
		fail(w, 429, "已有下载正在打包，请稍后再试")
		return
	}
	f, err := os.CreateTemp("", "prompt-results-*.zip")
	if err != nil {
		fail(w, 500, "无法创建临时文件")
		return
	}
	defer os.Remove(f.Name())
	defer f.Close()
	z := zip.NewWriter(f)
	var total int64
	for i, v := range entries {
		if r.Context().Err() != nil {
			return
		}
		var raw []byte
		var mime string
		var id int64
		err = db.QueryRowContext(r.Context(), `SELECT id,mime,output FROM draw_jobs WHERE `+liveResult, u.ID, v.Work, v.Attempt).Scan(&id, &mime, &raw)
		if errors.Is(err, sql.ErrNoRows) {
			fail(w, 409, "部分临时图已清理或发生变化，请刷新重选")
			return
		}
		if err != nil {
			fail(w, 503, "读取临时图失败")
			return
		}
		total += int64(len(raw))
		if total > 256<<20 {
			fail(w, 413, "原图合计超过 256 MiB，请减少选择数量")
			return
		}
		switch mime {
		case "image/png", "image/jpeg", "image/webp":
		default:
			fail(w, 400, "不支持的结果格式")
			return
		}
		name := fmt.Sprintf("%02d-job-%d.%s", i+1, id, mime[len("image/"):])
		part, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			fail(w, 500, "打包失败")
			return
		}
		if _, err = part.Write(raw); err != nil {
			fail(w, 500, "写入压缩包失败，请检查临时空间")
			return
		}
	}
	if z.Close() != nil {
		fail(w, 500, "打包失败")
		return
	}
	// Reading each image separately leaves the sole DB connection free during I/O.
	// Recheck the set after assembly in case another tab removed an earlier image.
	for _, v := range entries {
		var one int
		if db.QueryRowContext(r.Context(), `SELECT 1 FROM draw_jobs WHERE `+liveResult, u.ID, v.Work, v.Attempt).Scan(&one) != nil {
			fail(w, 409, "结果已变化，请刷新重选")
			return
		}
	}
	info, err := f.Stat()
	if err != nil {
		fail(w, 500, "无法读取压缩包")
		return
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		fail(w, 500, "无法读取压缩包")
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="prompt-results.zip"`)
	w.Header().Set("Content-Length", fmt.Sprint(info.Size()))
	io.Copy(w, f)
}
