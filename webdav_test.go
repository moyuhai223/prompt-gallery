package main

import (
	"bytes"
	"context"
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type davStore struct {
	files map[string][]byte
	s3    map[string][]byte
	calls []string
	fail  string
}

func davSetup(t *testing.T) (*davStore, *webDAVConfig) {
	t.Helper()
	f := &davStore{files: map[string][]byte{}, s3: cloudFixture(t)}
	old := objectHTTP
	d := &webDAVConfig{Enabled: true, URL: "https://dav.example.invalid/备份/Private Art/", Username: "gallery", Password: "sample-app-password"}
	objectHTTP = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Transport: testRoundTrip(func(r *http.Request) (*http.Response, error) {
		res := &http.Response{StatusCode: 200, Header: make(http.Header), Body: http.NoBody}
		if r.URL.Host == "storage.example.invalid" {
			if f.fail == "s3" {
				res.StatusCode = 503
				return res, nil
			}
			return old.Transport.RoundTrip(r)
		}
		user, pass, ok := r.BasicAuth()
		if !ok || user != "gallery" || pass != "sample-app-password" || r.URL.Scheme != "https" || r.URL.Host != "dav.example.invalid" || !strings.HasPrefix(r.URL.EscapedPath(), "/%E5%A4%87%E4%BB%BD/Private%20Art/") {
			t.Error("wrong request destination or credentials")
			res.StatusCode = 401
			return res, nil
		}
		name := filepath.Base(r.URL.Path)
		f.calls = append(f.calls, r.Method)
		if r.Body != nil {
			defer r.Body.Close()
		}
		if f.fail == r.Method {
			res.StatusCode = 503
			return res, nil
		}
		switch r.Method {
		case "PUT":
			if r.Header.Get("If-None-Match") != "*" || f.files[name] != nil {
				t.Error("unsafe overwrite")
			}
			if f.fail == "redirect" {
				res.StatusCode = 307
				res.Header.Set("Location", "https://example.invalid/other")
				return res, nil
			}
			data, e := io.ReadAll(r.Body)
			if e != nil || int64(len(data)) != r.ContentLength {
				t.Error("bad length")
			}
			f.files[name] = data
			res.StatusCode = 201
		case "GET":
			b := bytes.Clone(f.files[name])
			if len(b) == 0 {
				t.Error("requested missing file")
				res.StatusCode = 404
				return res, nil
			}
			switch f.fail {
			case "corrupt":
				b[0] ^= 1
			case "extra":
				b = append(b, 0)
			case "short":
				b = b[:len(b)-1]
			case "partial":
				res.StatusCode = 206
			}
			res.Body = io.NopCloser(bytes.NewReader(b))
		case "DELETE":
			if !strings.HasPrefix(name, "prompt-check-") || !strings.HasSuffix(name, ".tmp") {
				t.Error("unexpected deletion")
			}
			delete(f.files, name)
			res.StatusCode = 204
		default:
			t.Error("unexpected method")
		}
		return res, nil
	})}
	return f, d
}

func TestWebDAVSettings(t *testing.T) {
	f, d := davSetup(t)
	cfg := storageConfig{Keep: 3, WebDAV: d}
	postTest(t, testWebDAV, map[string]any{"rev": cfg.Rev, "webdav": cfg.WebDAV}, 200)
	if c, e := readStorage(); e != nil || c.WebDAV != nil || c.Rev != 0 || len(f.files) != 0 || strings.Join(f.calls, " ") != "PUT GET DELETE" {
		t.Fatal("test persisted or did not clean up")
	}
	s := postTest(t, storageAdmin, cfg, 200)
	w := httptest.NewRecorder()
	storageAdmin(w, httptest.NewRequest("GET", "/", nil))
	for _, text := range []string{s, w.Body.String()} {
		if strings.Contains(text, d.Password) || strings.Contains(text, `"password"`) || !strings.Contains(text, `"hasDAVPassword":true`) {
			t.Fatal("unsafe settings response")
		}
	}
	postTest(t, testWebDAV, map[string]any{"rev": cfg.Rev, "webdav": cfg.WebDAV}, 409)
	postTest(t, storageAdmin, cfg, 409)
	cfg.Rev = 1
	d.Password = ""
	d.URL = "https://dav.example.invalid/%E5%A4%87%E4%BB%BD/Private%20Art"
	cfg.Hours = 24
	postTest(t, storageAdmin, cfg, 200)
	if len(f.calls) != 6 {
		t.Fatal("retested unchanged settings")
	}
	cfg.Rev = 2
	d.Username = "changed"
	postTest(t, storageAdmin, cfg, 400)
	d.Username = "gallery"
	d.URL += "/new"
	postTest(t, testWebDAV, map[string]any{"rev": cfg.Rev, "webdav": cfg.WebDAV}, 400)
	postTest(t, storageAdmin, cfg, 400)
	postTest(t, storageAdmin, storageConfig{Keep: 4, Rev: 2}, 200)
	c, e := readStorage()
	if e != nil || c.WebDAV == nil || c.WebDAV.Password != "sample-app-password" || c.Keep != 4 || len(f.calls) != 6 {
		t.Fatal("legacy client lost settings or credentials reused across targets")
	}
	cfg.Rev = 3
	d.Enabled = false
	postTest(t, storageAdmin, cfg, 200)
	if c, e := readStorage(); e != nil || c.WebDAV != nil || len(f.calls) != 6 {
		t.Fatal("explicit opt-out failed")
	}
}
func TestWebDAVValidation(t *testing.T) {
	f, d := davSetup(t)
	for _, url := range []string{"http://dav.example.invalid/", "https://dav.example.invalid:444/", "https://user@dav.example.invalid/", "https://127.0.0.1/", "https://[::1]/", "https://192.168.0.1/", "https://localhost/", "https://dav.example.invalid/../x", "https://dav.example.invalid/%2E%2e", "https://dav.example.invalid/a%2fb", "https://dav.example.invalid/?query", "https://dav.example.invalid/#fragment"} {
		v := *d
		v.URL = url
		postTest(t, testWebDAV, map[string]any{"webdav": &v}, 400)
	}
	postTest(t, testWebDAV, map[string]any{}, 400)
	if len(f.calls) != 0 {
		t.Fatal("invalid request sent")
	}
	for _, failure := range []string{"PUT", "redirect", "GET", "short", "extra", "corrupt", "partial", "DELETE"} {
		f.fail = failure
		msg := postTest(t, storageAdmin, storageConfig{WebDAV: d, Keep: 2}, 502)
		if strings.Contains(msg, d.Password) || failure != "DELETE" && len(f.files) != 0 {
			t.Fatal(failure, "leak or cleanup")
		}
		if c, e := readStorage(); e != nil || c.WebDAV != nil || c.Rev != 0 {
			t.Fatal(failure, "invalid config committed")
		}
	}
}
func TestWebDAVScheduledRecovery(t *testing.T) {
	f, d := davSetup(t)
	c := storageConfig{Keep: 2, Hours: 6, Since: time.Now().Unix() - 21610, WebDAV: d, Rev: 1}
	id := strings.Repeat("e", 32)
	raw := []byte("independent private media")
	if e := storeOriginal(context.Background(), 1, id, "image/png", raw, []byte("thumbnail"), 42); e != nil {
		t.Fatal(e)
	}
	if e := savePrivate("storage.json", c); e != nil {
		t.Fatal(e)
	}
	if !launchBackup(false, 0) {
		t.Fatal("missed WebDAV schedule")
	}
	for i := 0; i < 500 && backupBusy.Load(); i++ {
		time.Sleep(20 * time.Millisecond)
	}
	v := backupStatus(c)
	if v.Running || v.Next != v.At+21600 || v.WebDAV != "verified" || v.File == "" || launchBackup(false, 0) {
		t.Fatalf("schedule %+v", v)
	}
	payload := f.files[v.File]
	if int64(len(payload)) != v.Bytes || checksum(payload) != v.SHA256 || bytes.Contains(payload, []byte(d.Password)) || len(f.s3) != 0 {
		t.Fatal("backup contents")
	}
	dest := filepath.Join(t.TempDir(), "restored.db")
	if e := os.WriteFile(dest, payload, 0600); e != nil {
		t.Fatal(e)
	}
	if e := checkDB(dest); e != nil {
		t.Fatal(e)
	}
	restored, e := sql.Open("sqlite", filepath.ToSlash(dest))
	if e != nil {
		t.Fatal(e)
	}
	defer restored.Close()
	var b []byte
	var sessions int
	if e = restored.QueryRow(`SELECT original,(SELECT count(*) FROM sessions) FROM media WHERE id=?`, id).Scan(&b, &sessions); e != nil || !bytes.Equal(b, raw) || sessions != 0 {
		t.Fatal("restored media or sessions", e)
	}
}
func TestWebDAVIndependentDestinations(t *testing.T) {
	f, d := davSetup(t)
	cfg := storageConfig{Endpoint: "https://storage.example.invalid", Bucket: "private-art", Access: "example", Secret: "test-fixture-only", Region: "auto", Remote: true, Keep: 1, WebDAV: d}
	for _, tc := range []struct{ failure, status string }{{"", "verified"}, {"corrupt", "unverified"}, {"PUT", "failed"}, {"s3", "verified"}} {
		f.fail = tc.failure
		v := performBackup(cfg)
		local := filepath.Join(privateDir, "snapshots", v.File)
		if v.File == "" || v.WebDAV != tc.status || checkDB(local) != nil || len(v.SHA256) != 64 || snapshotHash(local, v.Bytes) != v.SHA256 {
			t.Fatalf("local fallback: %+v", v)
		}
		if (len(f.s3["/private-art/prompt/v1/backups/"+v.File]) > 0) != (tc.failure != "s3") || (len(f.files[v.File]) > 0) != (tc.failure != "PUT") {
			t.Fatal("destination did not run independently")
		}
	}
	if len(f.files) != 3 {
		t.Fatal("local retention pruned remote")
	}
}
