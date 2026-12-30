package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func resultAPI(fn func(http.ResponseWriter, *http.Request, user), owner int64) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { fn(w, r, user{ID: owner}) }
}
func asRef(s resultSource) resultRef { return resultRef{s.Work, s.Attempt} }
func bundle(refs ...resultRef) any   { return map[string]any{"results": refs} }

func TestResultExportOrderedOriginals(t *testing.T) {
	s := stagedResults(t)
	original := [][]byte{{0, 8, 16, 32, 64, 255}, {1, 2, 3, 0, 5}}
	for i, v := range s {
		scratchExec(t, `UPDATE draw_jobs SET output=? WHERE work=?`, original[i], v.Work)
	}
	data := postTest(t, resultAPI(exportResults, 1), bundle(asRef(s[1]), asRef(s[0])), 200)
	z, err := zip.NewReader(strings.NewReader(data), int64(len(data)))
	if err != nil || len(z.File) != 2 {
		t.Fatal("missing zip entries", err)
	}
	for i, f := range z.File {
		var id int64
		if err = db.QueryRow(`SELECT id FROM draw_jobs WHERE work=?`, s[1-i].Work).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if f.Method != zip.Store || f.Name != fmt.Sprintf("%02d-job-%d.jpeg", i+1, id) {
			t.Fatal("unexpected name or encoding", f.Name)
		}
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(r)
		r.Close()
		if err != nil || !bytes.Equal(got, original[1-i]) {
			t.Fatal("re-encoded or reordered result", err)
		}
	}
	countTest(t, "works", 1, 0)
	jobCount(t, "done", 2)
}
func TestResultExportRejectsInvalidOrMissingSet(t *testing.T) {
	s := stagedResults(t)
	a, b := asRef(s[0]), asRef(s[1])
	send := resultAPI(exportResults, 1)
	for _, body := range []any{bundle(), bundle(a, a), bundle(make([]resultRef, 21)...), bundle(resultRef{"invalid", 1}), bundle(resultRef{a.Work, 0}), map[string]any{"batch": 1}} {
		postTest(t, send, body, 400)
	}
	postTest(t, resultAPI(exportResults, 2), bundle(a), 409)
	postTest(t, send, bundle(a, resultRef{b.Work, b.Attempt + 1}), 409)
	zipSlot <- struct{}{}
	func() { defer func() { <-zipSlot }(); postTest(t, send, bundle(a), 429) }()
	scratchExec(t, `UPDATE draw_jobs SET mime='text/plain' WHERE work=?`, b.Work)
	postTest(t, send, bundle(a, b), 400)
	scratchExec(t, `UPDATE draw_jobs SET output=NULL WHERE work=?`, b.Work)
	if strings.HasPrefix(postTest(t, send, bundle(a, b), 409), "PK") {
		t.Fatal("partial export")
	}
	postTest(t, send, bundle(a), 200)
}
func TestResultDiscardPreservesWorkAndHistory(t *testing.T) {
	s := stagedResults(t)
	a := asRef(s[0])
	saveTest(t, 1, change{Rows: []work{{ID: recordID, Name: "留存", Prompt: "test", Cat: "其他", Images: []string{s[0].URL}}}, FromJobs: s[:1]}, 200)
	var before, after []byte
	media := func(b *[]byte) {
		if db.QueryRow(`SELECT original FROM media WHERE owner=1 AND id=?`, s[0].URL[7:]).Scan(b) != nil {
			t.Fatal("missing work")
		}
	}
	media(&before)
	postTest(t, resultAPI(discardResult, 1), a, 200)
	media(&after)
	if !bytes.Equal(before, after) || len(after) == 0 {
		t.Fatal("imported media lost")
	}
	countTest(t, "works", 1, 1)
	jobCount(t, "done", 2)
	countTest(t, "draw_batches", 1, 2)
	if data := jobGet(t, 1); strings.Count(data, `"available":false`) != 1 || strings.Count(data, `"inLibrary":true`) != 1 {
		t.Fatal(data)
	}
	for _, suffix := range []string{"", "&thumb=1"} {
		w := httptest.NewRecorder()
		drawingResult(w, httptest.NewRequest("GET", "/api/jobs/image?work="+a.Work+suffix, nil), user{ID: 1})
		if w.Code != 404 {
			t.Fatal(w.Code)
		}
	}
	postTest(t, resultAPI(exportResults, 1), bundle(a), 409)
	postTest(t, resultAPI(exportResults, 1), bundle(asRef(s[1])), 200)
	postTest(t, resultAPI(discardResult, 1), a, 409)
}
func TestResultDiscardMatchesOnlyLiveOwnerAndAttempt(t *testing.T) {
	s := stagedResults(t)
	a := asRef(s[0])
	send := resultAPI(discardResult, 1)
	postTest(t, resultAPI(discardResult, 2), a, 409)
	postTest(t, send, resultRef{a.Work, 0}, 400)
	postTest(t, send, resultRef{a.Work, a.Attempt + 1}, 409)
	postTest(t, send, bundle(a), 400)
	postTest(t, send, map[string]any{"work": a.Work, "attempt": 1, "batch": 1}, 400)
	scratchExec(t, `UPDATE draw_jobs SET state='running' WHERE work=?`, a.Work)
	postTest(t, send, a, 409)
	if strings.Count(jobGet(t, 1), `"available":true`) != 2 {
		t.Fatal("lost another result")
	}
}
func TestResultDiscardBlocksStagedImport(t *testing.T) {
	s := stagedResults(t)
	postTest(t, resultAPI(discardResult, 1), asRef(s[0]), 200)
	v := work{ID: recordID, Name: "已清理", Prompt: "test", Cat: "其他", Images: []string{s[0].URL, s[1].URL}}
	saveTest(t, 1, change{Rows: []work{v}, FromJobs: s}, 409)
	countTest(t, "works", 1, 0)
}
func TestResultCardDimensions(t *testing.T) {
	s := stagedResults(t)
	w := httptest.NewRecorder()
	drawingResult(w, httptest.NewRequest("GET", "/api/jobs/image?thumb=1&work="+s[0].Work, nil), user{ID: 1})
	if w.Code != 200 || w.Header().Get("X-Original-Size") != "16x8" {
		t.Fatal(w.Code, w.Header())
	}
}
