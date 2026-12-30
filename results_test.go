package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func stagedResults(t *testing.T) []resultSource {
	t.Helper()
	c, encoded := jobSetup(t)
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	c.Count = 1
	c.Slots = []int{0}
	srcs := make([]resultSource, 2)
	for i := range srcs {
		postTest(t, jobAPI(1), c, 200)
		scratchExec(t, `UPDATE draw_jobs SET state='done',output=?,mime='image/jpeg' WHERE state='queued'`, raw)
		s := &srcs[i]
		if db.QueryRow(`SELECT work,attempt FROM draw_jobs ORDER BY id DESC LIMIT 1`).Scan(&s.Work, &s.Attempt) != nil {
			t.Fatal("job")
		}
		out := postTest(t, func(w http.ResponseWriter, r *http.Request) { r.URL.RawQuery = "fromJob=1"; upload(w, r, user{ID: 1}) }, map[string]any{"work": s.Work, "attempt": s.Attempt}, 200)
		if json.Unmarshal([]byte(out), s) != nil || !imageURL.MatchString(s.URL) {
			t.Fatal(out)
		}
	}
	if strings.Contains(jobGet(t, 1), `"inLibrary":true`) {
		t.Fatal("staging must not claim a result")
	}
	return srcs
}

func TestResultLinksSurviveWorkLifecycle(t *testing.T) {
	ss := stagedResults(t)
	v := work{ID: recordID, Name: "合并", Prompt: "prompt", Cat: "其他", Images: []string{ss[1].URL, ss[0].URL}}
	proposal := change{Rows: []work{v}, FromJobs: ss}
	saveTest(t, 1, proposal, 200)
	check := func(flag string) {
		t.Helper()
		if strings.Count(jobGet(t, 1), `"`+flag+`":true`) != 2 {
			t.Fatal(flag, jobGet(t, 1))
		}
	}
	check("inLibrary")
	proposal.Rev = 1
	saveTest(t, 1, proposal, 409)
	postTest(t, func(w http.ResponseWriter, r *http.Request) { r.URL.RawQuery = "fromJob=1"; upload(w, r, user{ID: 1}) }, map[string]any{"work": ss[0].Work, "attempt": 1}, 404)
	saveTest(t, 1, change{Rev: 1, Remove: []string{v.ID}}, 200)
	check("inTrash")
	saveTest(t, 1, change{Rev: 2, Restore: v.ID}, 200)
	check("inLibrary")
	saveTest(t, 1, change{Rev: 3, Remove: []string{v.ID}}, 200)
	saveTest(t, 1, change{Rev: 4, Purge: v.ID}, 200)
	if strings.Contains(jobGet(t, 1), `"inTrash":true`) || strings.Contains(jobGet(t, 1), `"inLibrary":true`) {
		t.Fatal("stale claim after purge")
	}
	countTest(t, "draw_copies", 1, 0)
	countTest(t, "draw_jobs", 1, 2)
}
func TestResultAppendTracksOnlyCurrentWorkAndPreservesMedia(t *testing.T) {
	ss := stagedResults(t)
	original := work{ID: recordID, Name: "作品", Prompt: "prompt", Cat: "其他", Images: []string{"/media/" + imgID}}
	saveTest(t, 1, change{Rows: []work{original}}, 200)
	scratchExec(t, `INSERT INTO shares(owner,work,token,expires,include_prompt) VALUES(1,?,randomblob(32),1234567890,0)`, original.ID)
	scratchExec(t, `INSERT INTO showcase(id,owner,work,state,title,model,body,images,posted) VALUES(?,1,?,'approved','work','','','[]',1)`, original.ID, original.ID)
	v := original
	v.Images = append(v.Images, ss[0].URL)
	saveTest(t, 1, change{Rev: 1, Rows: []work{v}, FromJobs: ss[:1]}, 200)
	countTest(t, "versions", 1, 1)
	countTest(t, "shares", 1, 0)
	countTest(t, "showcase", 1, 0)
	if strings.Count(jobGet(t, 1), `"inLibrary":true`) != 1 {
		t.Fatal("missing link after append")
	}
	v.Images = []string{original.Images[0], ss[1].URL}
	saveTest(t, 1, change{Rev: 2, Rows: []work{v}, FromJobs: ss[1:]}, 200)
	if strings.Count(jobGet(t, 1), `"inLibrary":true`) != 1 {
		t.Fatal("archived versions should not count as current works")
	}
	scratchExec(t, "DELETE FROM draw_jobs")
	countTest(t, "draw_copies", 1, 0)
	countTest(t, "works", 1, 1)
	countTest(t, "media", 1, 3)
}
func TestResultAtomicImportRejectsStaleInputs(t *testing.T) {
	ss := stagedResults(t)
	rows := make([]work, 2)
	for i, s := range ss {
		rows[i] = work{ID: s.Work, Name: "入库", Prompt: "test", Cat: "其他", Images: []string{s.URL}}
	}
	c := change{Rows: rows, FromJobs: ss}
	saveTest(t, 2, c, 409)
	ss[1].Attempt++
	saveTest(t, 1, c, 409)
	ss[1].Attempt--
	ss[1].URL, ss[0].URL = ss[0].URL, ss[1].URL
	saveTest(t, 1, c, 409)
	ss[1].URL, ss[0].URL = ss[0].URL, ss[1].URL
	c.FromJobs = []resultSource{ss[0], ss[0]}
	saveTest(t, 1, c, 409)
	c.FromJobs = ss
	rows[1].Prompt = ""
	saveTest(t, 1, c, 400)
	rows[1].Prompt = "test"
	scratchExec(t, "DELETE FROM draw_jobs WHERE work=?", ss[1].Work)
	saveTest(t, 1, c, 409)
	countTest(t, "works", 1, 0)
	countTest(t, "draw_copies", 1, 1)
	scratchNumber(t, `SELECT rev FROM users WHERE id=1`, 0)
	saveTest(t, 1, change{Rows: rows[:1], FromJobs: ss[:1]}, 200)
}
func TestResultPreviewIsPrivate(t *testing.T) {
	ss := stagedResults(t)
	render := func(owner int64, status int) []byte {
		t.Helper()
		rec := httptest.NewRecorder()
		drawingResult(rec, httptest.NewRequest("GET", "/api/jobs/image?thumb=1&work="+ss[0].Work, nil), user{ID: owner})
		if rec.Code != status {
			t.Fatal(rec.Code)
		}
		return rec.Body.Bytes()
	}
	render(2, 404)
	if cfg, e := jpeg.DecodeConfig(bytes.NewReader(render(1, 200))); e != nil || cfg.Width != 16 || cfg.Height != 8 {
		t.Fatal(cfg, e)
	}
	scratchExec(t, `UPDATE draw_jobs SET output=x'01'`)
	render(1, 400)
	scratchExec(t, `UPDATE draw_jobs SET state='failed'`)
	render(1, 404)
}

func TestResultToolLoadedSeparatelyAndPrivately(t *testing.T) {
	archiveSetup(t)
	const token = "local-gallery-results-test"
	scratchExec(t, `INSERT INTO sessions VALUES(?,1,5000000000)`, digest(token))
	get := func(path string, loggedIn bool, want int) []byte {
		t.Helper()
		req := httptest.NewRequest("GET", path, nil)
		if loggedIn {
			req.Header.Set("Cookie", "__Host-prompt="+token)
		}
		res := httptest.NewRecorder()
		serve(res, req)
		if res.Code != want {
			t.Fatalf("%s: got %d want %d", path, res.Code, want)
		}
		return res.Body.Bytes()
	}
	get("/results.js", false, 401)
	if !bytes.Equal(get("/results.js", true, 200), resultsJS) {
		t.Fatal("private tool missing")
	}
	script := get("/app.js", true, 200)
	t.Logf("app.js %d bytes, private gallery %d bytes", len(script), len(resultsJS))
	if bytes.Contains(script, resultsJS) || !bytes.Contains(script, []byte("/results.js")) {
		t.Fatal("tool must be loaded on demand")
	}
}
