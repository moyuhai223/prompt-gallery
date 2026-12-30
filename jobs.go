package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

// A batch owns a single set of sanitized reference previews. Jobs never contain
// a provider credential. Results are private scratch data, not gallery media.
const jobsSchema = `
CREATE TABLE IF NOT EXISTS draw_batches(
 id INTEGER PRIMARY KEY AUTOINCREMENT, owner INTEGER NOT NULL, created INTEGER NOT NULL,
 prompt TEXT NOT NULL, size TEXT NOT NULL, inputs INTEGER NOT NULL, refs BLOB NOT NULL, rev INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS draw_jobs(
 id INTEGER PRIMARY KEY AUTOINCREMENT, owner INTEGER NOT NULL, batch INTEGER NOT NULL,
 work TEXT UNIQUE NOT NULL, slot INTEGER NOT NULL, label TEXT NOT NULL, model TEXT NOT NULL, price INTEGER NOT NULL, dest BLOB NOT NULL,
 state TEXT NOT NULL DEFAULT 'queued', ready INTEGER NOT NULL DEFAULT 0,
 attempt INTEGER NOT NULL DEFAULT 1, message TEXT NOT NULL DEFAULT '', mime TEXT, output BLOB);
CREATE INDEX IF NOT EXISTS draw_by_owner ON draw_jobs(owner,batch);
CREATE INDEX IF NOT EXISTS draw_pending ON draw_jobs(state,ready,id);
CREATE INDEX IF NOT EXISTS draw_expiry ON draw_batches(created);
CREATE INDEX IF NOT EXISTS draw_group ON draw_jobs(batch,state);
-- As soon as no job can use a reference again, release the private previews.
CREATE TRIGGER IF NOT EXISTS release_draw_refs AFTER UPDATE OF state ON draw_jobs
 WHEN NEW.state IN ('cancelled','done')
 AND NOT EXISTS (SELECT 1 FROM draw_jobs WHERE batch=NEW.batch AND state IN ('running','queued','failed'))
 BEGIN UPDATE draw_batches SET refs=x'5b5d' WHERE id=NEW.batch AND inputs>0; END;` + consoleSchema + resultSchema

const maxPending = 16
const maxHistory = 80
const historyTTL = 7 * 24 * time.Hour

type drawCommand struct {
	Token, Mask  string
	Options      drawOptions
	Attempt      int
	Retry        []retryItem
	Finished     []finishedBatch
	Window       *cleanupWindow
	Action       string
	ID, Batch    int64
	Prompt, Size string
	Rev, Count   int
	Slots        []int
	Refs         []string
}

func drawingJobs(w http.ResponseWriter, r *http.Request, u user) {
	if r.Method == "GET" {
		listJobs(w, u.ID)
		return
	}
	var c drawCommand
	if !parse(w, r, &c, 14<<20) {
		return
	}
	switch c.Action {
	case "create":
		enqueueDraw(w, u, c)
	case "clearFinished":
		clearFinished(w, u.ID, c.Finished, c.Window)
	case "retryFailed":
		retryFailed(w, u, c)
	case "cancel", "retry", "delete":
		changeJob(w, u, c)
	default:
		fail(w, 400, "无效的任务操作")
	}
}

func drawingResult(w http.ResponseWriter, r *http.Request, u user) {
	var mime string
	var data []byte
	key := r.URL.Query().Get("work")
	if r.URL.Query().Get("thumb") == "1" {
		resultPreview(w, r, u.ID, key)
		return
	}
	if !validID.MatchString(key) || db.QueryRow(`SELECT mime,output FROM draw_jobs WHERE owner=? AND work=? AND state='done' AND length(output) BETWEEN 1 AND 31457280`, u.ID, key).Scan(&mime, &data) != nil {
		fail(w, 404, "结果不存在或已清理")
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Write(data)
}

func listJobs(w http.ResponseWriter, owner int64) {
	tx, err := db.Begin()
	if err != nil {
		fail(w, 503, "任务暂不可用")
		return
	}
	defer tx.Rollback()
	history, err := jobAttempts(tx, owner)
	if err != nil {
		fail(w, 503, "无法读取重试记录")
		return
	}
	rows, e := tx.Query(`SELECT b.id,b.created,b.prompt,b.size,b.inputs,b.rev,j.id,j.work,j.slot,j.label,j.model,j.price,j.state,j.attempt,j.message,coalesce(o.options,'{}'),`+refDeadlineSQL+`,
 CASE WHEN b.inputs>0 AND length(b.refs)>4 THEN length(b.refs) ELSE 0 END + coalesce(length(o.mask),0),
 coalesce(length(j.output),0),
 `+resultInLibrary+`, `+resultInTrash+`
 FROM draw_jobs j JOIN draw_batches b ON b.id=j.batch AND b.owner=j.owner LEFT JOIN draw_options o ON o.batch=b.id AND o.owner=b.owner WHERE j.owner=? ORDER BY b.id DESC,j.id`, owner)
	if e != nil {
		fail(w, 503, "任务暂不可用")
		return
	}
	defer rows.Close()
	batches := []map[string]any{}
	var prev, cleanupBytes int64
	var jobs []map[string]any
	for rows.Next() {
		var group, created, id, price, refsUntil, shared, output int64
		var inLibrary, inTrash bool
		var prompt, size, key, label, model, state, message, options string
		var inputs, rev, slot, attempt int
		if rows.Scan(&group, &created, &prompt, &size, &inputs, &rev, &id, &key, &slot, &label, &model, &price, &state, &attempt, &message, &options, &refsUntil, &shared, &output, &inLibrary, &inTrash) != nil {
			fail(w, 503, "读取任务失败")
			return
		}
		if group != prev {
			// Reference previews and mask belong to the batch, not each job.
			cleanupBytes = shared
			prev = group
			jobs = nil
			batches = append(batches, map[string]any{"id": group, "created": created, "prompt": prompt, "size": size, "refs": inputs, "refsUntil": refsUntil, "rev": rev, "options": json.RawMessage(options)})
		}
		diag := decodeProblem(message)
		if diag != nil {
			message = diag.Message
		}
		cleanupBytes += output
		batches[len(batches)-1]["cleanupBytes"] = cleanupBytes
		jobs = append(jobs, map[string]any{"available": output > 0, "inLibrary": inLibrary, "inTrash": inTrash, "stage": jobStage(id, attempt, state), "diagnostic": diag, "attempts": history[id], "id": id, "work": key, "slot": slot, "label": label, "model": model, "price": price, "state": state, "attempt": attempt, "message": message})
		batches[len(batches)-1]["jobs"] = jobs
	}
	if rows.Err() != nil {
		fail(w, 503, "任务读取中断")
		return
	}
	tx.Rollback()
	reply(w, map[string]any{"batches": batches, "now": time.Now().UnixMilli()})
}

func drawingProfile(root aiSettings, rev, slot int, admin bool) (aiSettings, bool) {
	list := profiles(root)
	if root.Rev != rev || slot < 0 || slot >= len(list) {
		return aiSettings{}, false
	}
	p := list[slot]
	return p, p.Enabled && p.Drawing != "" && p.Secret != "" && (admin || p.Members)
}

func enqueueDraw(w http.ResponseWriter, u user, c drawCommand) {
	c.Prompt = strings.TrimSpace(c.Prompt)
	c.Options.Masked = c.Mask != ""
	if c.Token != "" && !validID.MatchString(c.Token) {
		fail(w, 400, "提交标识无效")
		return
	}
	n := len(c.Slots) * c.Count
	if !validDrawing(c.Prompt, c.Size) || len(c.Refs) > 4 || len(c.Slots) < 1 || len(c.Slots) > 3 || n > maxPending || (c.Count != 1 && c.Count != 2 && c.Count != 4 && c.Count != 8) {
		fail(w, 400, "请检查提示词、画幅、参考图和张数（每批最多 16 张）")
		return
	}
	root, e := readAI()
	if e != nil || root.Rev != c.Rev {
		fail(w, 409, "模型设置已变化，请重新打开工作台")
		return
	}
	choices := map[int]aiSettings{}
	for _, slot := range c.Slots {
		p, ok := drawingProfile(root, c.Rev, slot, u.Admin)
		if !ok || choices[slot].Drawing != "" {
			fail(w, 403, "模型不可用或重复")
			return
		}
		if !p.acceptsDrawing(c.Size, len(c.Refs), c.Options) {
			fail(w, 400, "所选模型不支持这组画幅、参考图或高级参数，请核对模型设置")
			return
		}
		choices[slot] = p
	}
	var refs [][]byte
	if len(c.Refs) > 0 {
		select {
		case processing <- struct{}{}:
			defer func() { <-processing }()
		default:
			fail(w, 429, "图片处理中，请稍后再试")
			return
		}
		for _, src := range c.Refs {
			img, err := cleanReference(src)
			if err != nil {
				fail(w, 400, "参考图无效，请重新选择")
				return
			}
			refs = append(refs, img)
		}
	}
	var mask []byte
	if c.Options.Masked {
		if len(refs) != 1 {
			fail(w, 400, "局部重绘需要一张参考图")
			return
		}
		mask, e = cleanMask(c.Mask, refs[0])
		if e != nil {
			fail(w, 400, "蒙版与参考图不匹配或未标注区域")
			return
		}
	}
	data, _ := json.Marshal(refs)
	tx, e := db.Begin()
	if e != nil {
		fail(w, 503, "无法创建任务")
		return
	}
	defer tx.Rollback()
	if c.Token != "" {
		var existing int64
		var count int
		err := tx.QueryRow(`SELECT o.batch,count(j.id) FROM draw_options o JOIN draw_jobs j ON j.batch=o.batch AND j.owner=o.owner WHERE o.owner=? AND o.token=? GROUP BY o.batch`, u.ID, c.Token).Scan(&existing, &count)
		if err == nil {
			reply(w, map[string]any{"id": existing, "count": count, "reused": true})
			return
		}
		if err != sql.ErrNoRows {
			fail(w, 503, "无法核对提交记录")
			return
		}
	}
	var total, busy int
	if tx.QueryRow(`SELECT count(*),count(*) FILTER(WHERE state IN ('queued','running')) FROM draw_jobs WHERE owner=?`, u.ID).Scan(&total, &busy) != nil {
		fail(w, 503, "读取队列失败")
		return
	}
	if busy+n > maxPending || total+n > maxHistory {
		fail(w, 409, "每个账号最多 16 张待处理、80 张历史，请等待或清理历史")
		return
	}
	res, e := tx.Exec(`INSERT INTO draw_batches(owner,created,prompt,size,inputs,refs,rev) VALUES(?,?,?,?,?,?,?)`, u.ID, time.Now().Unix(), c.Prompt, c.Size, len(refs), data, c.Rev)
	if e != nil {
		fail(w, 503, "批次创建失败")
		return
	}
	group, e := res.LastInsertId()
	if e != nil {
		fail(w, 503, "批次编号不可用")
		return
	}
	if recordOptions(tx, group, u.ID, c, mask) != nil {
		fail(w, 503, "保存生成参数失败")
		return
	}
	// Interleave providers so the first round can start in parallel.
	for range c.Count {
		for _, slot := range c.Slots {
			p := choices[slot]
			key := random(16)
			workID := fmt.Sprintf("%x-%x-%x-%x-%x", key[:4], key[4:6], key[6:8], key[8:10], key[10:])
			if _, e = tx.Exec(`INSERT INTO draw_jobs(owner,batch,work,slot,label,model,price,dest) VALUES(?,?,?,?,?,?,?,?)`, u.ID, group, workID, slot, p.Label, p.Drawing, p.Price, digest(p.Endpoint)); e != nil {
				fail(w, 503, "写入任务失败")
				return
			}
		}
	}
	if tx.Commit() != nil {
		fail(w, 503, "创建失败，请刷新确认")
		return
	}
	wakeJobs()
	reply(w, map[string]any{"id": group, "count": n})
}

var workers = struct {
	sync.Mutex
	cancel map[int64]*context.CancelFunc
	wake   chan struct{}
}{cancel: make(map[int64]*context.CancelFunc), wake: make(chan struct{}, 3)}

func wakeJobs() {
	for range cap(workers.wake) {
		select {
		case workers.wake <- struct{}{}:
		default:
			return
		}
	}
}

func changeJob(w http.ResponseWriter, u user, c drawCommand) {
	// Serialize claiming and cancellation so a running job always has a cancel func.
	workers.Lock()
	defer workers.Unlock()
	var res sql.Result
	var err error
	switch c.Action {
	case "cancel":
		res, err = db.Exec(`UPDATE draw_jobs SET state='cancelled',message='' WHERE id=? AND owner=? AND state IN ('queued','running')`, c.ID, u.ID)
	case "retry":
		root, e := readAI()
		if e != nil {
			fail(w, 503, "读取绘图设置失败")
			return
		}
		res, err = retryOne(db, c.ID, u.ID, root.Rev, c.Attempt)
	case "delete":
		tx, e := db.Begin()
		if e != nil {
			fail(w, 503, "历史记录暂不可用")
			return
		}
		defer tx.Rollback()
		res, err = tx.Exec(`DELETE FROM draw_batches WHERE id=? AND owner=? AND NOT EXISTS(SELECT 1 FROM draw_jobs WHERE batch=? AND state IN ('queued','running'))`, c.Batch, u.ID, c.Batch)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 1 {
				_, err = tx.Exec(`DELETE FROM draw_jobs WHERE batch=? AND owner=?`, c.Batch, u.ID)
			}
		}
		if err == nil {
			err = tx.Commit()
		}
	}
	if err != nil {
		fail(w, 503, "任务操作失败")
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		msg := "任务不可操作、队列已满或配置已变更，请刷新"
		if c.Action == "retry" {
			msg = retryConflict(db, c.ID, u.ID, msg)
		}
		fail(w, 409, msg)
		return
	}
	if c.Action == "cancel" {
		if cancel := workers.cancel[c.ID]; cancel != nil {
			(*cancel)()
		}
	}
	if c.Action == "retry" {
		wakeJobs()
	}
	reply(w, true)
}

func cleanJobs() error {
	tx, e := db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	// The existing forget_draw_masks trigger clears the mask in this transaction.
	if _, e = tx.Exec(`UPDATE draw_batches AS b SET refs=x'5b5d' WHERE b.inputs>0 AND length(b.refs)>2 AND (`+refDeadlineSQL+`) BETWEEN 1 AND ?`, time.Now().UnixMilli()); e != nil {
		return e
	}
	_, e = tx.Exec(`DELETE FROM draw_batches WHERE created<? AND NOT EXISTS(SELECT 1 FROM draw_jobs WHERE batch=draw_batches.id AND state IN ('queued','running'))`, time.Now().Add(-historyTTL).Unix())
	if e != nil {
		return e
	}
	if _, e = tx.Exec(`DELETE FROM draw_jobs WHERE NOT EXISTS(SELECT 1 FROM draw_batches WHERE id=draw_jobs.batch)`); e != nil {
		return e
	}
	return tx.Commit()
}

// A crash may leave a paid request in an unknown state. Never silently replay it.
func recoverJobs() error {
	_, e := db.Exec(`UPDATE draw_jobs SET state='failed',message='服务重启，结果未知。请核对服务商账单后再重试。'
 WHERE state='running' OR (state='queued' AND batch IN (SELECT id FROM draw_batches WHERE created<?))`, time.Now().Add(-historyTTL).Unix())
	if e != nil {
		return e
	}
	return cleanJobs()
}
func startJobs() error {
	if e := recoverJobs(); e != nil {
		return e
	}
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for range t.C {
			if cleanJobs() != nil {
				log.Print("drawing history cleanup failed")
			}
		}
	}()
	for range cap(workers.wake) {
		go func() {
			ticker := time.NewTicker(3 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-workers.wake:
				case <-ticker.C:
				}
				for runNextJob() {
				}
			}
		}()
	}
	wakeJobs()
	return nil
}

// One connection, short statements only. No DB or worker lock is held during HTTP.
func runNextJob() bool {
	select {
	case aiSlots <- struct{}{}:
		defer func() { <-aiSlots }()
	default:
		return false
	}
	var id, owner, group int64
	var slot int
	workers.Lock()
	// Keep the original two-request limit on each configured service. A third
	// slot can be used by another profile, but never bypasses the shared AI cap.
	var attempt int
	e := db.QueryRow(`UPDATE draw_jobs SET state='running',message='' WHERE id=(
 SELECT q.id FROM draw_jobs q WHERE q.state='queued' AND q.ready<=?
 AND (SELECT count(*) FROM draw_jobs r WHERE r.state='running' AND r.slot=q.slot)<2
 ORDER BY q.id LIMIT 1) RETURNING id,owner,batch,slot,attempt`, time.Now().Unix()).Scan(&id, &owner, &group, &slot, &attempt)
	if e != nil {
		workers.Unlock()
		if e != sql.ErrNoRows {
			log.Print("cannot claim drawing job")
		}
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	progress := &jobProgress{attempt: attempt}
	runningDraws.Store(id, progress)
	defer runningDraws.CompareAndDelete(id, progress)
	ctx = context.WithValue(ctx, progressKey{}, progress)
	workers.cancel[id] = &cancel
	workers.Unlock()
	defer func() {
		cancel()
		workers.Lock()
		if workers.cancel[id] == &cancel {
			delete(workers.cancel, id)
		}
		workers.Unlock()
	}()
	var rev int
	var admin bool
	var prompt, size string
	var payload, dest []byte
	var model string
	var price int64
	failJob := func(message string) {
		if !strings.HasPrefix(message, "{") {
			message = problem(409, "local_task", message, "检查当前账号、模型配置及本地存储。", false).encoded()
		}
		if _, e := db.Exec(`UPDATE draw_jobs SET state='failed',message=? WHERE id=? AND state='running'`, message, id); e != nil {
			log.Print("cannot record failed drawing")
		}
	}
	e = db.QueryRow(`SELECT b.rev,b.prompt,b.size,u.admin,j.model,j.price,j.dest FROM draw_batches b
 JOIN users u ON u.id=b.owner JOIN draw_jobs j ON j.batch=b.id AND j.owner=b.owner
 WHERE b.id=? AND b.owner=? AND u.disabled=0 AND j.id=? AND j.state='running'`, group, owner, id).Scan(&rev, &prompt, &size, &admin, &model, &price, &dest)
	if e != nil {
		failJob("账号已停用或任务不可用")
		return true
	}
	root, e := readAI()
	c, ok := drawingProfile(root, rev, slot, admin)
	// A manual restore of ai.json may reuse the same revision for another destination.
	if e != nil || !ok || model != c.Drawing || price != c.Price || !bytes.Equal(dest, digest(c.Endpoint)) {
		failJob("模型设置或权限已更改，请重新选择模型提交")
		return true
	}
	if ctx.Err() != nil {
		return true
	}
	if !aiAllowed(owner) {
		if _, e = db.Exec(`UPDATE draw_jobs SET state='queued',ready=?,message='等待每分钟额度' WHERE id=? AND state='running'`, time.Now().Unix()+5, id); e != nil {
			failJob("限速等待失败")
		}
		return true
	}
	var refs [][]byte
	var inputs int
	if db.QueryRow(`SELECT refs,inputs FROM draw_batches WHERE id=? AND owner=?`, group, owner).Scan(&payload, &inputs) != nil || json.Unmarshal(payload, &refs) != nil || len(refs) != inputs {
		failJob("读取参考图失败")
		return true
	}
	var opts drawOptions
	var options string
	var mask []byte
	err := db.QueryRow(`SELECT options,mask FROM draw_options WHERE batch=? AND owner=?`, group, owner).Scan(&options, &mask)
	if err != nil && err != sql.ErrNoRows || err == nil && json.Unmarshal([]byte(options), &opts) != nil {
		failJob("读取生成参数失败")
		return true
	}
	out, issue := executeDrawing(ctx, c, owner, prompt, size, refs, opts, mask)
	if issue != nil {
		failJob(issue.encoded())
		return true
	}
	setJobStage(ctx, "storing")
	if _, e = db.Exec(`UPDATE draw_jobs SET state='done',mime=?,output=? WHERE id=? AND state='running'`, "image/"+out.kind, out.data, id); e != nil {
		failJob(problem(503, "storage", "已收到图片，但保存到临时存储失败", "请核对服务商账单、磁盘空间和数据库状态。", true).encoded())
	}
	return true
}
