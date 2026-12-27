package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestEditAndMonthlyQuota(t *testing.T) {
	archiveSetup(t)
	oldClient, oldPath := aiClient, configFile
	configFile = filepath.Join(t.TempDir(), "ai.json")
	defer func() { aiClient, configFile = oldClient, oldPath }()
	aiRate.Lock()
	delete(aiRate.uses, 1)
	aiRate.Unlock()
	c := aiSettings{Secret: "test-only", Endpoint: "https://art.example.invalid/v1/chat/completions", Drawing: "image-edit", Members: true, Enabled: true, Rev: 3}
	if e := saveAI(c); e != nil {
		t.Fatal(e)
	}
	var pic bytes.Buffer
	jpeg.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 18, 9)), nil)
	raw := base64.StdEncoding.EncodeToString(pic.Bytes())
	aiClient = &http.Client{Transport: testRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/v1/images/edits" || r.Header.Get("Authorization") != "Bearer test-only" || r.ParseMultipartForm(1<<20) != nil || r.FormValue("model") != "image-edit" || r.FormValue("prompt") != "blue" || r.FormValue("size") != "1024x1024" {
			t.Fatal("invalid image edit")
		}
		part, header, e := r.FormFile("image")
		if e != nil || header.Header.Get("Content-Type") != "image/jpeg" {
			t.Fatal("missing reference")
		}
		defer part.Close()
		if _, e = jpeg.Decode(part); e != nil {
			t.Fatal(e)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":[{"b64_json":"` + raw + `"}],"usage":{"total_tokens":645}}`))}, nil
	})}
	call := func(w http.ResponseWriter, r *http.Request) { aiTool(w, r, user{ID: 1}) }
	admin := func(w http.ResponseWriter, r *http.Request) { usageReport(w, r, user{ID: 2, Admin: true}, true) }
	limit := map[string]int{"id": 1, "cap": 1}
	postTest(t, admin, limit, 200)
	postTest(t, admin, limit, 409)
	req := map[string]any{"action": "edit", "text": "blue", "size": "1024x1024", "rev": 3, "image": "bad"}
	postTest(t, call, req, 400)
	req["image"] = raw
	postTest(t, call, req, 200)
	postTest(t, call, req, 429)
	get := func(owner int64) string {
		w := httptest.NewRecorder()
		usageReport(w, httptest.NewRequest("GET", "/", nil), user{ID: owner}, false)
		return w.Body.String()
	}
	report := get(1)
	if !strings.Contains(report, `"tokens":645`) || !strings.Contains(report, `"edit":1`) || !strings.Contains(report, `"ok":1`) || strings.Contains(get(2), `"tokens":645`) {
		t.Fatal("quota isolation", report)
	}
	if _, e := db.Exec(`UPDATE ai_calls SET month='2000-01'`); e != nil {
		t.Fatal(e)
	}
	var got atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if reserve(httptest.NewRecorder(), 1, "edit") != nil {
				got.Add(1)
			}
		}()
	}
	wg.Wait()
	if got.Load() != 1 {
		t.Fatal("concurrent monthly cap", got.Load())
	}
}
func cloudFixture(t *testing.T) map[string][]byte {
	t.Helper()
	archiveSetup(t)
	if _, e := db.Exec(`UPDATE users SET admin=1 WHERE id=1; INSERT INTO sessions VALUES(x'AB',1,5000000000)`); e != nil {
		t.Fatal(e)
	}
	old, dir := objectHTTP, privateDir
	privateDir = t.TempDir()
	t.Cleanup(func() { privateDir = dir; objectHTTP = old })
	objects := map[string][]byte{}
	objectHTTP = &http.Client{Transport: testRoundTrip(func(r *http.Request) (*http.Response, error) {
		key := r.URL.Path
		if !strings.HasPrefix(key, "/private-art/prompt/v1/") || !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=example/") || r.URL.Host != "storage.example.invalid" {
			t.Error("unexpected object request")
		}
		var body []byte
		status := 200
		switch r.Method {
		case "PUT":
			b, _ := io.ReadAll(r.Body)
			if checksum(b) != r.Header.Get("X-Amz-Content-Sha256") {
				t.Error("payload hash")
			}
			objects[key] = b
		case "GET":
			var ok bool
			body, ok = objects[key]
			if !ok {
				status = 404
			}
		case "DELETE":
			delete(objects, key)
			status = 204
		default:
			t.Error(r.Method)
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(body))}, nil
	})}
	return objects
}
func TestCloudOriginalAndPortableBackup(t *testing.T) {
	objects := cloudFixture(t)
	cfg := storageConfig{Endpoint: "https://storage.example.invalid", Bucket: "private-art", Access: "example", Secret: "test-fixture-only", Region: "auto", Originals: true, Remote: true, Hours: 24, Keep: 1}
	invalid := cfg
	invalid.Endpoint = "https://127.0.0.1"
	postTest(t, storageAdmin, invalid, 400)
	if s := postTest(t, storageAdmin, cfg, 200); strings.Contains(s, cfg.Secret) || len(objects) != 0 {
		t.Fatal("config leaked or probe not cleaned")
	}
	cfg.Rev = 1
	cfg.Secret = ""
	id := hex.EncodeToString(random(16))
	path := "/private-art/" + mediaPrefix + id
	raw := []byte("private-test-bytes")
	if e := storeOriginal(context.Background(), 1, id, "image/png", raw, []byte("thumb"), 42); e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(objects[path], raw) {
		t.Fatal("no uploaded original")
	}
	var n int
	if e := db.QueryRow(`SELECT length(original) FROM media WHERE owner=1 AND id=?`, id).Scan(&n); e != nil || n != 0 {
		t.Fatal("original left in local db")
	}
	read := func(uid int64, query string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		media(w, httptest.NewRequest("GET", "/media/"+id+query, nil), user{ID: uid})
		return w
	}
	if read(2, "").Code != 404 || !bytes.Equal(read(1, "").Body.Bytes(), raw) || read(1, "?thumb=1").Body.String() != "thumb" {
		t.Fatal("private read failed")
	}
	invalid = cfg
	invalid.Bucket = "other-bucket"
	postTest(t, storageAdmin, invalid, 409)
	cfg.Originals = false
	postTest(t, storageAdmin, cfg, 200)
	if read(1, "").Code != 200 {
		t.Fatal("existing media unavailable when off")
	}
	objects[path] = []byte("bad")
	if read(1, "").Code != 502 {
		t.Fatal("corrupt remote response accepted")
	}
	if v := performBackup(cfg); v.File != "" {
		t.Fatal("incomplete backup published")
	}
	objects[path] = raw
	cfg, _ = readStorage()
	v := performBackup(cfg)
	if v.File == "" || len(objects["/private-art/prompt/v1/backups/"+v.File]) == 0 {
		t.Fatalf("remote snapshot failed %+v", v)
	}
	file := filepath.Join(privateDir, "snapshots", v.File)
	d, e := sql.Open("sqlite", filepath.ToSlash(file))
	if e != nil {
		t.Fatal(e)
	}
	var data []byte
	if e = d.QueryRow(`SELECT original FROM media WHERE id=?`, id).Scan(&data); e != nil || !bytes.Equal(data, raw) {
		t.Fatal("not self-contained", e)
	}
	if e = d.QueryRow(`SELECT (SELECT count(*) FROM cloud_media)+(SELECT count(*) FROM sessions)`).Scan(&n); e != nil || n != 0 {
		t.Fatal("sensitive state")
	}
	d.Close()
	if _, e = db.Exec(`DELETE FROM media WHERE id=?`, id); e != nil {
		t.Fatal(e)
	}
	cleanObjects()
	if len(objects[path]) == 0 {
		t.Fatal("missing grace period")
	}
	db.Exec(`UPDATE cloud_expired SET at=0`)
	cleanObjects()
	if len(objects[path]) > 0 {
		t.Fatal("queued delete not applied")
	}
	if v = performBackup(cfg); v.File == "" {
		t.Fatal(v)
	}
	if _, e = os.Stat(file); !os.IsNotExist(e) {
		t.Fatal("did not limit local copies")
	}
}
func TestBackupSchedule(t *testing.T) {
	cloudFixture(t)
	if launchBackup(false, 0) {
		t.Fatal("enabled by default")
	}
	c := storageConfig{Keep: 2, Hours: 6, Since: time.Now().Unix() - 21610, Rev: 1}
	if e := savePrivate("storage.json", c); e != nil {
		t.Fatal(e)
	}
	if !launchBackup(false, 0) {
		t.Fatal("missed due time")
	}
	for i := 0; i < 300 && backupBusy.Load(); i++ {
		time.Sleep(20 * time.Millisecond)
	}
	v := backupStatus(c)
	b, _ := json.Marshal(v)
	if v.Running || v.File == "" || v.Next != v.At+21600 || launchBackup(false, 0) {
		t.Fatal(string(b))
	}
	if checkDB(filepath.Join(privateDir, "snapshots", v.File)) != nil {
		t.Fatal("invalid scheduled copy")
	}
}
func TestAdminOperationsRequireAdmin(t *testing.T) {
	cloudFixture(t)
	token := "isolated-member-session"
	if _, e := db.Exec(`INSERT INTO sessions VALUES(?,2,5000000000)`, digest(token)); e != nil {
		t.Fatal(e)
	}
	for _, path := range []string{"/api/admin/storage", "/api/admin/usage", "/api/admin/backup", "/api/admin/webdav/test"} {
		for _, method := range []string{"GET", "POST"} {
			r := httptest.NewRequest(method, path, strings.NewReader(`{}`))
			r.AddCookie(&http.Cookie{Name: "__Host-prompt", Value: token})
			r.Header.Set("X-Owner", "2")
			r.Header.Set("X-Prompt", "1")
			w := httptest.NewRecorder()
			serve(w, r)
			if w.Code != 404 {
				t.Fatal(method, path, w.Code)
			}
		}
	}
}
func TestRemoteFailureKeepsLocalCopy(t *testing.T) {
	cloudFixture(t)
	objectHTTP = &http.Client{Transport: testRoundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 503, Body: http.NoBody}, nil
	})}
	cfg := storageConfig{Endpoint: "https://storage.example.invalid", Bucket: "private-art", Access: "example", Secret: "test-fixture-only", Region: "auto", Remote: true, Keep: 1}
	postTest(t, storageAdmin, cfg, 502)
	c, e := readStorage()
	if e != nil || c.Rev != 0 || c.Remote {
		t.Fatal("saved failed probe")
	}
	v := performBackup(cfg)
	if !strings.Contains(v.Message, "远程上传失败") || checkDB(filepath.Join(privateDir, "snapshots", v.File)) != nil {
		t.Fatal(v)
	}
}
