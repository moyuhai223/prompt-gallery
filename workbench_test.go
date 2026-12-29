package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Hold provider responses until the test has observed the real in-flight queue.
func TestWorkbenchThreeProfiles(t *testing.T) {
	c, src := jobSetup(t)
	config, e := readAI()
	if e != nil {
		t.Fatal(e)
	}
	other := config.Others[0]
	other.Drawing = "Paper"
	other.Price = 55
	other.Endpoint = "https://third.invalid/v1/chat/completions"
	config.Others = append(config.Others, other)
	if err := saveAI(config); err != nil {
		t.Fatal(err)
	}
	c.Count = 1
	c.Slots = []int{0, 1, 2}
	postTest(t, jobAPI(1), c, 200)
	started := make(chan string, 3)
	gate := make(chan struct{})
	var wg sync.WaitGroup
	release := sync.OnceFunc(func() { close(gate); wg.Wait() })
	defer release()
	aiClient = &http.Client{Transport: testRoundTrip(func(r *http.Request) (*http.Response, error) {
		started <- r.URL.Host
		<-gate
		return jobResponse(200, src), nil
	})}
	if cap(workers.wake) != 3 {
		t.Fatal("expected three queue workers")
	}
	for range 3 {
		wg.Add(1)
		go func() { defer wg.Done(); runNextJob() }()
	}
	hosts := map[string]bool{}
	for range 3 {
		select {
		case h := <-started:
			hosts[h] = true
		case <-time.After(5 * time.Second):
			t.Fatal("profiles did not overlap")
		}
	}
	if len(hosts) != 3 || strings.Count(jobGet(t, 1), `"stage":"provider"`) != 3 || strings.Contains(jobGet(t, 2), `"provider"`) {
		t.Fatal("invalid running stages or owner isolation")
	}
	release()
	jobCount(t, "done", 3)
	if strings.Contains(jobGet(t, 1), `"stage":"provider"`) {
		t.Fatal("stale stage")
	}
	runningDraws.Range(func(k, v any) bool { t.Errorf("progress entry retained %v", k); return true })
}

func TestWorkbenchPerSlotBound(t *testing.T) {
	c, src := jobSetup(t)
	c.Count = 4
	c.Slots = []int{0}
	postTest(t, jobAPI(1), c, 200)
	entered := make(chan struct{}, 3)
	gate := make(chan struct{})
	var count atomic.Int32
	var wg sync.WaitGroup
	release := sync.OnceFunc(func() { close(gate); wg.Wait() })
	defer release()
	aiClient = &http.Client{Transport: testRoundTrip(func(r *http.Request) (*http.Response, error) {
		if count.Add(1) <= 2 {
			entered <- struct{}{}
			<-gate
		}
		return jobResponse(200, src), nil
	})}
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); runNextJob() }()
	}
	for range 2 {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("original two slots not available")
		}
	}
	if runNextJob() {
		t.Fatal("a third request used the same profile")
	}
	c.Slots = []int{1}
	c.Count = 1
	postTest(t, jobAPI(1), c, 200)
	if !runNextJob() {
		t.Fatal("waiting queue blocked another model")
	}
	jobCount(t, "done", 1)
	release()
	for runNextJob() {
	}
	jobCount(t, "done", 5)
}

func TestWorkbenchCostLedger(t *testing.T) {
	c, src := jobSetup(t)
	c.Count = 1
	c.Slots = []int{0}
	postTest(t, jobAPI(1), c, 200)
	var calls atomic.Int32
	aiClient = &http.Client{Transport: testRoundTrip(func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			return jobResponse(401, ""), nil
		}
		return jobResponse(200, src), nil
	})}
	runNextJob()
	jobCount(t, "failed", 1)
	var id, batch int64
	if err := db.QueryRow("SELECT id,batch FROM draw_jobs WHERE owner=1").Scan(&id, &batch); err != nil {
		t.Fatal(err)
	}
	postTest(t, jobAPI(1), drawCommand{Action: "retry", ID: id, Attempt: 1}, 200)
	runNextJob()
	jobCount(t, "done", 1)
	postTest(t, jobAPI(1), drawCommand{Action: "delete", Batch: batch}, 200)
	if _, p := reserveModelCall(1, "edit", 0, "Unpriced"); p != nil {
		t.Fatal(p)
	}
	if _, p := reserveModelCall(2, "edit", 45, "PrivateOther"); p != nil {
		t.Fatal(p)
	}
	if _, p := reserveCall(1, "generate", 19); p != nil {
		t.Fatal(p)
	} // emulate previous unallocated usage
	w := httptest.NewRecorder()
	usageReport(w, httptest.NewRequest("GET", "/api/usage", nil), user{ID: 1}, false)
	var report struct {
		Users  []accountUsage
		Models []modelUsage
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &report) != nil || len(report.Users) != 1 || len(report.Models) != 2 {
		t.Fatal(w.Body.String())
	}
	a := report.Users[0]
	m := report.Models[0]
	if a.Spent != 89 || a.Unpriced != 1 || a.Draw != 3 || a.Edit != 1 || m.Model != "Ink" || m.Calls != 2 || m.OK != 1 || m.Spent != 70 || report.Models[1].Unpriced != 1 || strings.Contains(w.Body.String(), "PrivateOther") {
		t.Fatal(w.Body.String())
	}
	if _, e := db.Exec(`UPDATE draw_model_usage SET month='2001-01' WHERE owner=1`); e != nil {
		t.Fatal(e)
	}
	w = httptest.NewRecorder()
	usageReport(w, httptest.NewRequest("GET", "/api/usage", nil), user{ID: 1}, false)
	if !strings.Contains(w.Body.String(), `"models":[]`) {
		t.Fatal(w.Body.String())
	}
}

func TestWorkbenchCostReservationIsAtomic(t *testing.T) {
	jobSetup(t)
	if _, err := db.Exec(`INSERT INTO draw_budgets VALUES(1,35);CREATE TRIGGER no_ledger BEFORE INSERT ON draw_model_usage BEGIN SELECT RAISE(ABORT,'synthetic');END`); err != nil {
		t.Fatal(err)
	}
	if _, p := reserveModelCall(1, "generate", 35, "Ink"); p == nil || p.diagnostic.Reason != "usage_unavailable" {
		t.Fatal("incomplete model ledger accepted")
	}
	var n int
	if e := db.QueryRow(`SELECT (SELECT count(*) FROM draw_spend)+(SELECT count(*) FROM ai_calls)`).Scan(&n); e != nil || n != 0 {
		t.Fatal("partial reservation", n, e)
	}
	if _, err := db.Exec("DROP TRIGGER no_ledger"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var won atomic.Int32
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, p := reserveModelCall(1, "generate", 35, "Ink"); p == nil {
				won.Add(1)
			}
		}()
	}
	wg.Wait()
	if e := db.QueryRow(`SELECT calls FROM draw_model_usage WHERE owner=1`).Scan(&n); e != nil || n != 1 || won.Load() != 1 {
		t.Fatal(n, e, won.Load())
	}
}

func TestWorkbenchAssistantSingleRequest(t *testing.T) {
	jobSetup(t)
	config, e := readAI()
	if e != nil {
		t.Fatal(e)
	}
	config.Others[0].Model = "English"
	if e = saveAI(config); e != nil {
		t.Fatal(e)
	}
	var calls int
	aiClient = &http.Client{Transport: testRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		b, err := io.ReadAll(r.Body)
		if err != nil || r.URL.Host != "two.invalid" || !strings.Contains(string(b), `"model":"English"`) || !strings.Contains(string(b), "英文") || strings.Contains(string(b), "image_url") {
			t.Error("wrong text destination or payload")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"A teal boat"}}]}`))}, nil
	})}
	answer := postTest(t, func(w http.ResponseWriter, r *http.Request) { aiTool(w, r, user{ID: 1}) }, map[string]any{"action": "polish_en", "text": "青绿小舟", "rev": 3, "slot": 1}, 200)
	if !strings.Contains(answer, "A teal boat") || calls != 1 {
		t.Fatal(answer, calls)
	}
	jobCount(t, "queued", 0)
}
