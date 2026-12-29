package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
)

// Separate tables let existing queues continue without altering their rows.
// Deletes, including snapshot scrubbing, also remove metadata and masks.
const consoleSchema = `
CREATE TABLE IF NOT EXISTS draw_options(batch INTEGER PRIMARY KEY,owner INTEGER NOT NULL,token TEXT,options TEXT NOT NULL,mask BLOB,UNIQUE(owner,token));
CREATE TABLE IF NOT EXISTS draw_attempts(job INTEGER NOT NULL,attempt INTEGER NOT NULL,queued INTEGER NOT NULL,started INTEGER,ended INTEGER,state TEXT NOT NULL,message TEXT NOT NULL DEFAULT '',PRIMARY KEY(job,attempt));
CREATE TRIGGER IF NOT EXISTS forget_draw_options AFTER DELETE ON draw_batches BEGIN DELETE FROM draw_options WHERE batch=OLD.id; END;
CREATE TRIGGER IF NOT EXISTS forget_draw_masks AFTER UPDATE OF refs ON draw_batches WHEN NEW.refs=x'5b5d' BEGIN UPDATE draw_options SET mask=NULL WHERE batch=NEW.id; END;
CREATE TRIGGER IF NOT EXISTS forget_draw_attempts AFTER DELETE ON draw_jobs BEGIN DELETE FROM draw_attempts WHERE job=OLD.id; END;
CREATE TRIGGER IF NOT EXISTS draw_submitted AFTER INSERT ON draw_jobs BEGIN
 INSERT INTO draw_attempts(job,attempt,queued,state) VALUES(NEW.id,NEW.attempt,unixepoch('subsec')*1000,NEW.state); END;
CREATE TRIGGER IF NOT EXISTS draw_changed AFTER UPDATE OF state ON draw_jobs BEGIN
 INSERT OR IGNORE INTO draw_attempts(job,attempt,queued,state) VALUES(NEW.id,NEW.attempt,unixepoch('subsec')*1000,NEW.state);
 UPDATE draw_attempts SET state=NEW.state, message=NEW.message,
 started=CASE WHEN NEW.state='running' THEN unixepoch('subsec')*1000 WHEN NEW.state='queued' THEN NULL ELSE started END,
 ended=CASE WHEN NEW.state IN ('done','failed','cancelled') THEN unixepoch('subsec')*1000 ELSE NULL END
 WHERE job=NEW.id AND attempt=NEW.attempt; END;`

type attemptInfo struct {
	Attempt    int             `json:"attempt"`
	Queued     int64           `json:"queued"`
	Started    int64           `json:"started"`
	Ended      int64           `json:"ended"`
	State      string          `json:"state"`
	Message    string          `json:"message,omitempty"`
	Diagnostic *drawDiagnostic `json:"diagnostic,omitempty"`
}

func jobAttempts(tx *sql.Tx, owner int64) (map[int64][]attemptInfo, error) {
	rows, e := tx.Query(`SELECT a.job,a.attempt,cast(a.queued AS integer),cast(coalesce(a.started,0) AS integer),cast(coalesce(a.ended,0) AS integer),a.state,a.message FROM draw_attempts a JOIN draw_jobs j ON j.id=a.job WHERE j.owner=? ORDER BY a.job,a.attempt`, owner)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := map[int64][]attemptInfo{}
	for rows.Next() {
		var id int64
		var a attemptInfo
		if e = rows.Scan(&id, &a.Attempt, &a.Queued, &a.Started, &a.Ended, &a.State, &a.Message); e != nil {
			return nil, e
		}
		if d := decodeProblem(a.Message); d != nil {
			a.Diagnostic = d
			a.Message = d.Message
		}
		out[id] = append(out[id], a)
	}
	return out, rows.Err()
}

// Explicit batch retry is atomic and never includes unknown, successful or cancelled jobs.
type retryItem struct {
	ID      int64
	Attempt int
}

func retryFailed(w http.ResponseWriter, u user, c drawCommand) {
	if len(c.Retry) < 1 || len(c.Retry) > maxPending {
		fail(w, 400, "请先选择失败项")
		return
	}
	root, e := readAI()
	if e != nil || root.Rev != c.Rev {
		fail(w, 409, "模型配置已改变，请重新选择")
		return
	}
	tx, e := db.Begin()
	if e != nil {
		fail(w, 503, "读取任务失败")
		return
	}
	defer tx.Rollback()
	for _, v := range c.Retry {
		var msg string
		if tx.QueryRow(`SELECT message FROM draw_jobs WHERE id=? AND owner=? AND batch=? AND state='failed' AND attempt=?`, v.ID, u.ID, c.Batch, v.Attempt).Scan(&msg) != nil {
			fail(w, 409, "任务已变更，请刷新后检查")
			return
		}
		if d := decodeProblem(msg); d == nil || d.Unknown {
			fail(w, 409, "未确认结果不可批量重试")
			return
		}
		res, e := retryOne(tx, v.ID, u.ID, root.Rev, v.Attempt)
		if e != nil {
			fail(w, 503, "任务操作失败")
			return
		}
		if n, _ := res.RowsAffected(); n != 1 {
			fail(w, 409, retryConflict(tx, v.ID, u.ID, "任务状态已变化或队列已满"))
			return
		}
	}
	if tx.Commit() != nil {
		fail(w, 503, "请刷新并核对重试结果")
		return
	}
	wakeJobs()
	reply(w, true)
}

type drawExecer interface {
	Exec(string, ...any) (sql.Result, error)
}

func retryOne(q drawExecer, id, owner int64, rev, attempt int) (sql.Result, error) {
	return q.Exec(`UPDATE draw_jobs SET state='queued',ready=0,message='',attempt=attempt+1
 WHERE id=? AND owner=? AND state='failed' AND (?=0 OR attempt=?) AND attempt<32 AND batch IN(
 SELECT id FROM (SELECT b.id, `+refDeadlineSQL+` AS until_ms FROM draw_batches b WHERE b.rev=? AND b.owner=?)
 WHERE until_ms=0 OR until_ms>unixepoch('subsec')*1000) AND
 (SELECT count(*) FROM draw_jobs WHERE owner=? AND state IN ('queued','running'))<?`, id, owner, attempt, attempt, rev, owner, owner, maxPending)
}
func recordOptions(tx *sql.Tx, batch, owner int64, c drawCommand, mask []byte) error {
	b, err := json.Marshal(c.Options)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO draw_options(batch,owner,token,options,mask) VALUES(?,?,nullif(?,''),?,?)`, batch, owner, c.Token, string(b), mask)
	return err
}
