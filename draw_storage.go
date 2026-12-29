package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"time"
)

const referenceRetryTTL = 24 * time.Hour

// A batch has one set of reference previews, shared by all its jobs. Use the
// latest current failure, not the original submission or a previous attempt.
// Legacy failures without timing information fall back to creation. Zero is
// unrestricted (text-only or active); -1 means the inputs have been discarded.
// Listing, both retry paths and the sweeper must agree even between sweeps.
var refDeadlineSQL = fmt.Sprintf(`CASE
 WHEN b.inputs=0 THEN 0
 WHEN length(b.refs)<=4 THEN -1
 WHEN EXISTS (SELECT 1 FROM draw_jobs j WHERE j.batch=b.id AND j.state IN ('queued','running')) THEN 0
 ELSE min((b.created+%d)*1000,%d+coalesce(
  (SELECT cast(max(nullif(a.ended,0)) AS INTEGER) FROM draw_jobs j
    JOIN draw_attempts a ON a.job=j.id AND a.attempt=j.attempt
    WHERE j.batch=b.id AND j.state='failed'),b.created*1000)) END`, int64(historyTTL/time.Second), referenceRetryTTL.Milliseconds())

// Only report expiry when the owner actually attempted to retry an expired edit.
func retryConflict(q interface{ QueryRow(string, ...any) *sql.Row }, id, owner int64, fallback string) string {
	var until int64
	if q.QueryRow(`SELECT `+refDeadlineSQL+` FROM draw_batches b JOIN draw_jobs target ON target.batch=b.id WHERE target.id=? AND target.owner=? AND b.owner=? AND target.state='failed'`, id, owner, owner).Scan(&until) == nil && until != 0 && until <= time.Now().UnixMilli() {
		return "参考图已过期，请复用参数并重新添加参考图和所需的蒙版"
	}
	return fallback
}

// IDs alone would also match a batch retried and completed in another tab
// during confirmation. Attempts only ever increase; batch membership is fixed.
type finishedBatch struct {
	ID       int64
	Attempts int
}

// The client freezes a half-open submission-time window at confirmation.
// Match exact IDs AND the window. A legacy client sends IDs only, never a sweep.
type cleanupWindow struct{ From, Until int64 }

func clearFinished(w http.ResponseWriter, owner int64, selection []finishedBatch, window *cleanupWindow) {
	var from, until int64
	if window != nil {
		from, until = window.From, window.Until
		if from < 0 || until <= from {
			fail(w, 400, "清理时间范围无效")
			return
		}
	}
	if len(selection) == 0 || len(selection) > maxHistory {
		fail(w, 400, "请选择要清理的已结束批次")
		return
	}
	tx, err := db.Begin()
	if err != nil {
		fail(w, 503, "历史记录暂不可用")
		return
	}
	defer tx.Rollback()
	for _, b := range selection {
		res, err := tx.Exec(`DELETE FROM draw_batches WHERE id=? AND owner=?
   AND created>=? AND (?=0 OR created<?)
   AND NOT EXISTS(SELECT 1 FROM draw_jobs WHERE batch=? AND state IN ('queued','running'))
   AND (SELECT sum(attempt) FROM draw_jobs WHERE batch=? AND owner=?)=?`, b.ID, owner, from, until, until, b.ID, b.ID, owner, b.Attempts)
		if err != nil {
			fail(w, 503, "清理历史失败")
			return
		}
		if n, e := res.RowsAffected(); e != nil || n != 1 {
			fail(w, 409, "历史记录已变化，本次未清理，请刷新后重试")
			return
		}
		if _, err = tx.Exec(`DELETE FROM draw_jobs WHERE batch=? AND owner=?`, b.ID, owner); err != nil {
			fail(w, 503, "清理临时图片失败")
			return
		}
	}
	if tx.Commit() != nil {
		fail(w, 503, "请刷新核对清理结果")
		return
	}
	reply(w, true)
}

type scratchUsage struct {
	References int64 `json:"references"`
	Masks      int64 `json:"masks"`
	Outputs    int64 `json:"outputs"`
	Database   int64 `json:"database"`
	Free       int64 `json:"free"`
	Busy       bool  `json:"busy"`
}

func readScratch(ctx context.Context, c *sql.Conn) (s scratchUsage, err error) {
	// Count stored BLOB bytes (including JSON/base64), once per batch, not per job.
	err = c.QueryRowContext(ctx, `SELECT
  coalesce((SELECT sum(length(refs)) FROM draw_batches WHERE inputs>0 AND length(refs)>4),0),
  coalesce((SELECT sum(length(mask)) FROM draw_options),0),
  coalesce((SELECT sum(length(output)) FROM draw_jobs),0),
  page_count*page_size,freelist_count*page_size,
  EXISTS(SELECT 1 FROM draw_jobs WHERE state IN ('running','queued'))
  FROM pragma_page_size(),pragma_page_count(),pragma_freelist_count()`).Scan(&s.References, &s.Masks, &s.Outputs, &s.Database, &s.Free, &s.Busy)
	return
}

// Administrator only. The dedicated connection occupies the application's one
// SQLite slot from the idle check through VACUUM; no submit or worker can slip
// in. Never hold a transaction during VACUUM, or run it alongside a backup.
func drawStorage(w http.ResponseWriter, r *http.Request) {
	compact := r.Method == http.MethodPost
	if compact {
		var cmd struct{ Action string }
		if !parse(w, r, &cmd, 1024) {
			return
		}
		if cmd.Action != "vacuum" {
			fail(w, 400, "请选择维护操作")
			return
		}
		if !storageLock.TryLock() {
			fail(w, 409, "备份或存储维护中，请稍后再试")
			return
		}
		defer storageLock.Unlock()
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	conn, err := db.Conn(ctx)
	if err != nil {
		fail(w, 503, "数据库繁忙，请稍后重试")
		return
	}
	defer conn.Close()
	s, err := readScratch(ctx, conn)
	if err != nil {
		fail(w, 503, "读取临时用量失败")
		return
	}
	if !compact {
		reply(w, s)
		return
	}
	if s.Busy {
		fail(w, 409, "仍有排队或生成中的任务，请稍后再试")
		return
	}
	if s.Free == 0 {
		reply(w, s)
		return
	}
	if _, err = conn.ExecContext(ctx, "VACUUM"); err != nil {
		fail(w, 503, "未能回收数据库空间，请检查可用磁盘空间与数据库状态")
		return
	}
	var busy, logPages, checkpointed int
	if err = conn.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logPages, &checkpointed); err != nil || busy != 0 {
		fail(w, 503, "数据库已整理，日志尚未完全回收，请稍后刷新")
		return
	}
	s, err = readScratch(ctx, conn)
	if err != nil {
		fail(w, 503, "整理完成，请刷新查看空间")
		return
	}
	reply(w, s)
}
