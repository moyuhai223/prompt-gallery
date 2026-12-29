package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func scratchExec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, e := db.Exec(query, args...); e != nil {
		t.Fatal(e)
	}
}
func scratchNumber(t *testing.T, query string, want int64) {
	t.Helper()
	var got int64
	if err := db.QueryRow(query).Scan(&got); err != nil || got != want {
		t.Fatalf("%s: got %d want %d err %v", query, got, want, err)
	}
}
func scratchBatch(t *testing.T) drawCommand {
	t.Helper()
	c, src := jobSetup(t)
	c.Count = 1
	c.Slots = []int{0}
	c.Refs = []string{src}
	return c
}
func scratchFail(t *testing.T, id int64, age time.Duration) {
	t.Helper()
	scratchExec(t, `UPDATE draw_jobs SET state='failed',message=? WHERE id=?`, problem(400, "reference", "检查图片", "重新上传", false).encoded(), id)
	scratchExec(t, `UPDATE draw_attempts SET ended=? WHERE job=? AND attempt=(SELECT attempt FROM draw_jobs WHERE id=?)`, time.Now().Add(-age).UnixMilli(), id, id)
}
func sweepScratch(t *testing.T) {
	t.Helper()
	if e := cleanJobs(); e != nil {
		t.Fatal(e)
	}
}

func TestScratchExpiryAndRetryGate(t *testing.T) {
	c := scratchBatch(t)
	c.Count = 2
	postTest(t, jobAPI(1), c, 200)
	scratchExec(t, `UPDATE draw_options SET mask=zeroblob(91)`)
	scratchExec(t, `UPDATE draw_jobs SET state='done',output=zeroblob(55) WHERE id=2`)
	scratchFail(t, 1, 23*time.Hour)
	sweepScratch(t)
	scratchNumber(t, `SELECT length(refs)>4 FROM draw_batches`, 1)
	scratchNumber(t, `SELECT length(mask) FROM draw_options`, 91)
	var list struct{ Batches []struct{ RefsUntil int64 } }
	if json.Unmarshal([]byte(jobGet(t, 1)), &list) != nil || len(list.Batches) != 1 || list.Batches[0].RefsUntil < time.Now().Add(59*time.Minute).UnixMilli() || list.Batches[0].RefsUntil > time.Now().Add(time.Hour).UnixMilli() {
		t.Fatal("wrong retry deadline", list)
	}
	scratchFail(t, 1, 24*time.Hour)
	single := drawCommand{Action: "retry", ID: 1, Attempt: 1}
	bulk := drawCommand{Action: "retryFailed", Batch: 1, Rev: 3, Retry: []retryItem{{1, 1}}}
	// Both paths must already reject expired requests before the next timer fires.
	for range 2 {
		for _, command := range []drawCommand{single, bulk} {
			if body := postTest(t, jobAPI(1), command, 409); !strings.Contains(body, "参考图已过期") {
				t.Fatal("ambiguous retry rejection", body)
			}
		}
		jobCount(t, "queued", 0)
		sweepScratch(t)
	}
	scratchNumber(t, `SELECT length(refs) FROM draw_batches`, 2)
	scratchNumber(t, `SELECT mask IS NULL FROM draw_options`, 1)
	scratchNumber(t, `SELECT length(output) FROM draw_jobs WHERE id=2`, 55)
	if s := jobGet(t, 1); !strings.Contains(s, `"refsUntil":-1`) || !strings.Contains(s, `"refs":1`) {
		t.Fatal("missing expiry or input history")
	}
	scratchExec(t, `UPDATE draw_batches SET created=unixepoch()-604801`)
	sweepScratch(t)
	scratchNumber(t, `SELECT count(*) FROM draw_jobs`, 0)
}

func TestScratchActiveRetryAndLegacy(t *testing.T) {
	c := scratchBatch(t)
	c.Count = 2
	postTest(t, jobAPI(1), c, 200)
	scratchExec(t, `UPDATE draw_batches SET created=unixepoch()-172800`)
	scratchFail(t, 1, 26*time.Hour)
	sweepScratch(t)
	scratchNumber(t, `SELECT length(refs)>4 FROM draw_batches`, 1)
	scratchExec(t, `UPDATE draw_jobs SET state='running' WHERE id=2`)
	sweepScratch(t)
	scratchNumber(t, `SELECT length(refs)>4 FROM draw_batches`, 1)
	scratchFail(t, 2, time.Hour)
	sweepScratch(t)
	postTest(t, jobAPI(1), drawCommand{Action: "retryFailed", Batch: 1, Rev: 3, Retry: []retryItem{{1, 1}, {2, 1}}}, 200)
	jobCount(t, "queued", 2)
	scratchFail(t, 1, 2*time.Hour)
	scratchFail(t, 2, 2*time.Hour)
	postTest(t, jobAPI(1), drawCommand{Action: "retry", ID: 2, Attempt: 2}, 200)
	postTest(t, jobAPI(1), drawCommand{Action: "cancel", ID: 2}, 200)
	sweepScratch(t)
	scratchNumber(t, `SELECT length(refs)>4 FROM draw_batches`, 1)
	// Old releases did not store attempt timing. Do not resurrect inputs forever.
	scratchExec(t, `DELETE FROM draw_attempts`)
	sweepScratch(t)
	scratchNumber(t, `SELECT length(refs) FROM draw_batches`, 2)
	c.Count = 1
	c.Refs = nil
	postTest(t, jobAPI(1), c, 200)
	scratchFail(t, 3, 49*time.Hour)
	postTest(t, jobAPI(1), drawCommand{Action: "retry", ID: 3, Attempt: 1}, 200)
}

func TestScratchNeverDowngradesAnEdit(t *testing.T) {
	c := scratchBatch(t)
	postTest(t, jobAPI(1), c, 200)
	scratchExec(t, `UPDATE draw_batches SET refs=x'5b5d'`)
	aiClient = &http.Client{Transport: testRoundTrip(func(*http.Request) (*http.Response, error) {
		t.Fatal("an edit without an image reached the provider")
		return nil, nil
	})}
	if !runNextJob() {
		t.Fatal("lost job")
	}
	jobCount(t, "failed", 1)
	postTest(t, jobAPI(1), drawCommand{Action: "retry", ID: 1, Attempt: 1}, 409)
}

func TestScratchClearConfirmedOnly(t *testing.T) {
	c := scratchBatch(t)
	saveTest(t, 1, change{Rows: []work{{ID: recordID, Cat: "自然", Name: "画", Prompt: "图", Images: []string{"/media/" + imgID}}}}, 200)
	for _, owner := range []int64{1, 1, 2, 1} {
		postTest(t, jobAPI(owner), c, 200)
	}
	scratchExec(t, `UPDATE draw_jobs SET state='done',output=zeroblob(55) WHERE id IN (1,3)`)
	scratchFail(t, 2, time.Hour)
	clear := func(items []finishedBatch, status int) {
		t.Helper()
		postTest(t, jobAPI(1), drawCommand{Action: "clearFinished", Finished: items}, status)
	}
	clear(nil, 400)
	for _, bad := range []finishedBatch{{3, 1}, {4, 1}, {2, 2}, {1, 1}} {
		clear([]finishedBatch{{1, 1}, bad}, 409)
		scratchNumber(t, `SELECT count(*) FROM draw_batches`, 4)
		scratchNumber(t, `SELECT count(*) FROM draw_jobs`, 4)
	}
	clear([]finishedBatch{{1, 1}, {2, 1}}, 200)
	jobCount(t, "queued", 1)
	jobCount(t, "done", 1)
	scratchNumber(t, `SELECT count(*) FROM draw_batches WHERE owner=2`, 1)
	scratchNumber(t, `SELECT count(*) FROM draw_options`, 2)
	scratchNumber(t, `SELECT count(*) FROM draw_attempts`, 2)
	countTest(t, "works", 1, 1)
	countTest(t, "media", 1, 1)
}

func TestScratchAdminStorageAndCompaction(t *testing.T) {
	c := scratchBatch(t)
	policyAdmin(t)
	const endpoint = "/api/admin/draw-storage"
	vacuum := map[string]string{"action": "vacuum"}
	for _, cmd := range []any{nil, vacuum} {
		securityRequest(t, 0, endpoint, cmd, 401)
		securityRequest(t, 1, endpoint, cmd, 404)
	}
	securityRequest(t, 2, endpoint, map[string]string{"action": "delete"}, 400)
	read := func(cmd any) scratchUsage {
		t.Helper()
		var s scratchUsage
		body := securityRequest(t, 2, endpoint, cmd, 200)
		if err := json.Unmarshal(body, &s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	c.Count = 2
	postTest(t, jobAPI(1), c, 200)
	scratchExec(t, `UPDATE draw_options SET mask=zeroblob(99)`)
	scratchExec(t, `UPDATE draw_jobs SET state='done',output=zeroblob(1048576) WHERE id=1`)
	s := read(nil)
	if !s.Busy || s.References < 1 || s.Masks != 99 || s.Outputs != 1048576 {
		t.Fatalf("wrong storage: %+v", s)
	}
	scratchNumber(t, `SELECT length(refs) FROM draw_batches`, s.References)
	securityRequest(t, 2, endpoint, vacuum, 409)
	postTest(t, jobAPI(1), drawCommand{Action: "cancel", ID: 2}, 200)
	if s = read(nil); s.Busy || s.References != 0 || s.Masks != 0 {
		t.Fatalf("inputs not released: %+v", s)
	}
	postTest(t, jobAPI(1), drawCommand{Action: "clearFinished", Finished: []finishedBatch{{1, 2}}}, 200)
	before := read(nil)
	if before.Free < 900000 || before.Outputs != 0 {
		t.Fatalf("free pages: %+v", before)
	}
	func() { storageLock.RLock(); defer storageLock.RUnlock(); securityRequest(t, 2, endpoint, vacuum, 409) }()
	after := read(vacuum)
	if after.Database >= before.Database || after.Free >= before.Free {
		t.Fatalf("no space recovered: %+v => %+v", before, after)
	}
	t.Logf("database %d -> %d bytes, reusable %d -> %d", before.Database, after.Database, before.Free, after.Free)
	countTest(t, "media", 1, 1)
	countTest(t, "media", 2, 1)
	scratchNumber(t, `SELECT count(*) FROM security_audit WHERE event='compact_db' AND result='ok'`, 1)
	var ok string
	if e := db.QueryRow(`PRAGMA integrity_check`).Scan(&ok); e != nil || ok != "ok" {
		t.Fatal("integrity", ok, e)
	}
}
