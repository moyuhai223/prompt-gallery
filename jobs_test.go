package main

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func jobSetup(t *testing.T) (drawCommand, string) {
	t.Helper()
	archiveSetup(t)
	oldFile, oldClient := configFile, aiClient
	configFile = filepath.Join(t.TempDir(), "ai.json")
	aiRate.Lock()
	delete(aiRate.uses, 1)
	aiRate.Unlock()
	t.Cleanup(func() { configFile, aiClient = oldFile, oldClient })
	profile := aiSettings{Endpoint: "https://one.invalid/v1/chat/completions", Drawing: "Ink", Price: 35, Members: true, Enabled: true, Secret: "not-in-results", Rev: 3}
	second := profile
	second.Drawing = "Oil"
	second.Endpoint = "https://two.invalid/v1/chat/completions"
	second.Price = 45
	profile.Others = []aiSettings{second}
	if e := saveAI(profile); e != nil {
		t.Fatal(e)
	}
	var buf bytes.Buffer
	if e := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 16, 8)), nil); e != nil {
		t.Fatal(e)
	}
	src := base64.StdEncoding.EncodeToString(buf.Bytes())
	return drawCommand{Action: "create", Rev: 3, Prompt: "海边", Size: "1536x1024", Count: 2, Slots: []int{0, 1}}, src
}
func jobAPI(owner int64) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { drawingJobs(w, r, user{ID: owner}) }
}
func jobGet(t *testing.T, owner int64) string {
	t.Helper()
	w := httptest.NewRecorder()
	jobAPI(owner)(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	return w.Body.String()
}
func jobResponse(code int, src string) *http.Response {
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(`{"data":[{"b64_json":"` + src + `"}]}`))}
}
func jobCount(t *testing.T, state string, want int) {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM draw_jobs WHERE state=?`, state).Scan(&n); err != nil || n != want {
		t.Fatal(state, n, want, err)
	}
}
func TestJobsModelsRefsAndHistory(t *testing.T) {
	c, src := jobSetup(t)
	c.Refs = []string{src, src}
	api := jobAPI(1)
	postTest(t, api, c, 200)
	jobCount(t, "queued", 4)
	if body := jobGet(t, 2); strings.Contains(body, c.Prompt) {
		t.Fatal("foreign job in list")
	}
	for _, action := range []string{"cancel", "retry", "delete"} {
		postTest(t, jobAPI(2), drawCommand{ID: 1, Batch: 1, Action: action}, 409)
	}
	postTest(t, api, drawCommand{Action: "delete", Batch: 1}, 409)
	var calls int
	aiClient = &http.Client{Transport: testRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/v1/images/edits" || r.ParseMultipartForm(4<<20) != nil || len(r.MultipartForm.File["image[]"]) != 2 || r.FormValue("prompt") != c.Prompt || r.FormValue("model") != []string{"Ink", "Oil"}[calls%2] {
			t.Fatal("wrong model or reference delivery")
		}
		calls++
		return jobResponse(200, src), nil
	})}
	for range 4 {
		if !runNextJob() {
			t.Fatal("lost job")
		}
	}
	if calls != 4 || runNextJob() {
		t.Fatal(calls)
	}
	jobCount(t, "done", 4)
	if x := jobGet(t, 1); strings.Contains(x, "not-in-results") || strings.Contains(x, src) || !strings.Contains(x, `"refs":2`) {
		t.Fatal("invalid history")
	}
	var key string
	if db.QueryRow(`SELECT work FROM draw_jobs WHERE id=1`).Scan(&key) != nil {
		t.Fatal("missing work id")
	}
	for owner, want := range map[int64]int{1: 200, 2: 404} {
		w := httptest.NewRecorder()
		drawingResult(w, httptest.NewRequest("GET", "/?work="+key, nil), user{ID: owner})
		if w.Code != want {
			t.Fatal(w.Code, want)
		}
		if owner == 1 && base64.StdEncoding.EncodeToString(w.Body.Bytes()) != src {
			t.Fatal("result bytes changed")
		}
	}
	postTest(t, api, drawCommand{Action: "delete", Batch: 1}, 200)
	jobCount(t, "done", 0)
	var spent int
	if db.QueryRow(`SELECT spent FROM draw_spend WHERE owner=1`).Scan(&spent) != nil || spent != 160 {
		t.Fatal("lost usage after delete", spent)
	}
}
func TestJobsCancelRetryAndRecovery(t *testing.T) {
	c, src := jobSetup(t)
	api := jobAPI(1)
	postTest(t, api, c, 200)
	postTest(t, api, drawCommand{Action: "cancel", ID: 4}, 200)
	started := make(chan struct{})
	finished := make(chan bool, 1)
	aiClient = &http.Client{Transport: testRoundTrip(func(r *http.Request) (*http.Response, error) {
		close(started)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})}
	go func() { finished <- runNextJob() }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("no task started")
	}
	postTest(t, api, drawCommand{Action: "cancel", ID: 1}, 200)
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("did not abort request")
	}
	jobCount(t, "cancelled", 2)
	calls := 0
	aiClient = &http.Client{Transport: testRoundTrip(func(*http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return jobResponse(500, src), nil
		}
		return jobResponse(200, src), nil
	})}
	runNextJob()
	jobCount(t, "failed", 1)
	postTest(t, api, drawCommand{Action: "retry", ID: 2}, 200)
	postTest(t, api, drawCommand{Action: "retry", ID: 2}, 409)
	runNextJob()
	jobCount(t, "done", 1)
	if _, e := db.Exec(`UPDATE draw_jobs SET state='running' WHERE id=3`); e != nil {
		t.Fatal(e)
	}
	if e := recoverJobs(); e != nil || runNextJob() || calls != 2 {
		t.Fatal("unexpected replay", e, calls)
	}
	jobCount(t, "failed", 1)
	postTest(t, api, c, 200)
	if _, e := db.Exec(`UPDATE users SET admin=1 WHERE id=1`); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(t.TempDir(), "snapshot.db")
	if e := writeSnapshot(path); e != nil {
		t.Fatal(e)
	}
	snap, e := sql.Open("sqlite", path)
	if e != nil {
		t.Fatal(e)
	}
	defer snap.Close()
	var n int
	if e = snap.QueryRow(`SELECT (SELECT count(*) FROM draw_jobs)+(SELECT count(*) FROM draw_batches)`).Scan(&n); e != nil || n != 0 {
		t.Fatal("snapshot could replay jobs", e, n)
	}
	jobCount(t, "queued", 4)
	if _, e = db.Exec(`UPDATE draw_batches SET created=1`); e != nil {
		t.Fatal(e)
	}
	if e = cleanJobs(); e != nil {
		t.Fatal(e)
	}
	jobCount(t, "done", 0)
	jobCount(t, "queued", 4)
}
func TestJobsConfigurationBoundsAndThrottle(t *testing.T) {
	c, _ := jobSetup(t)
	api := jobAPI(1)
	for _, bad := range []int{-1, 0, 3, 9} {
		v := c
		v.Count = bad
		postTest(t, api, v, 400)
	}
	bad := c
	bad.Refs = []string{"x"}
	postTest(t, api, bad, 400)
	bad.Refs = nil
	bad.Slots = []int{0, 0}
	postTest(t, api, bad, 403)
	bad.Rev = 2
	postTest(t, api, bad, 409)
	c.Count = 8
	postTest(t, api, c, 200)
	postTest(t, api, c, 409)
	jobCount(t, "queued", 16)
	for range 10 {
		aiAllowed(1)
	}
	aiClient = &http.Client{Transport: testRoundTrip(func(*http.Request) (*http.Response, error) {
		t.Fatal("unexpected dispatch")
		return nil, fmt.Errorf("blocked")
	})}
	runNextJob()
	jobCount(t, "queued", 16)
	if !strings.Contains(jobGet(t, 1), "等待每分钟额度") {
		t.Fatal("throttle lost")
	}
	root, _ := readAI()
	root.Rev++
	if e := saveAI(root); e != nil {
		t.Fatal(e)
	}
	runNextJob()
	jobCount(t, "failed", 1)
	postTest(t, api, drawCommand{Action: "retry", ID: 2}, 409)
	if _, e := db.Exec(`UPDATE users SET disabled=1 WHERE id=1`); e != nil {
		t.Fatal(e)
	}
	runNextJob()
	jobCount(t, "failed", 2)
}
func TestDrawingBudgetAtomicDirectAndQueued(t *testing.T) {
	c, src := jobSetup(t)
	admin := func(w http.ResponseWriter, r *http.Request) { usageReport(w, r, user{ID: 2, Admin: true}, true) }
	postTest(t, admin, map[string]int{"id": 1, "cap": 20, "budget": 70}, 200)
	postTest(t, admin, map[string]int{"id": 1, "cap": 20, "budget": -1}, 409)
	var calls atomic.Int32
	aiClient = &http.Client{Transport: testRoundTrip(func(r *http.Request) (*http.Response, error) { calls.Add(1); return jobResponse(200, src), nil })}
	c.Slots = []int{0}
	c.Count = 4
	postTest(t, jobAPI(1), c, 200)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for runNextJob() {
			}
		}()
	}
	wg.Wait()
	jobCount(t, "done", 2)
	jobCount(t, "failed", 2)
	postTest(t, func(w http.ResponseWriter, r *http.Request) { aiTool(w, r, user{ID: 1}) }, map[string]any{"action": "generate", "size": c.Size, "text": c.Prompt, "rev": 3}, 429)
	if calls.Load() != 2 {
		t.Fatal("budget bypass")
	}
	if _, problem := reserveCall(1, "generate", 0); problem == nil {
		t.Fatal("accepted missing price")
	}
	w := httptest.NewRecorder()
	usageReport(w, httptest.NewRequest("GET", "/", nil), user{ID: 1}, false)
	for _, expect := range []string{`"budget":70`, `"spent":70`, `"calls":2`, `"ok":2`} {
		if !strings.Contains(w.Body.String(), expect) {
			t.Fatal(w.Body.String())
		}
	}
	if _, p := reserveCall(2, "edit", 0); p != nil {
		t.Fatal(p)
	}
	if _, err := db.Exec(`UPDATE draw_spend SET month='2001-01'`); err != nil {
		t.Fatal(err)
	}
	if _, p := reserveCall(1, "generate", 35); p != nil {
		t.Fatal("new month", p)
	}
}
func TestJobsRejectReusedRevisionAndExpiredQueue(t *testing.T) {
	c, _ := jobSetup(t)
	postTest(t, jobAPI(1), c, 200)
	aiClient = &http.Client{Transport: testRoundTrip(func(*http.Request) (*http.Response, error) {
		t.Fatal("stale task dispatched")
		return nil, fmt.Errorf("blocked")
	})}
	settings, _ := readAI()
	settings.Endpoint = "https://restored.invalid/v1/chat/completions"
	settings.Others[0].Price++
	if err := saveAI(settings); err != nil {
		t.Fatal(err)
	}
	runNextJob()
	runNextJob()
	jobCount(t, "failed", 2)
	if _, err := db.Exec(`UPDATE draw_batches SET created=1`); err != nil {
		t.Fatal(err)
	}
	if e := recoverJobs(); e != nil || runNextJob() {
		t.Fatal("stale work replayed", e)
	}
	jobCount(t, "queued", 0)
}
