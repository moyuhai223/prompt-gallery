package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/png"
	"net/http/httptest"
	"strings"
	"testing"
)

func pwaGET(t *testing.T, path, session, owner string, want int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("GET", path, nil)
	if session != "" {
		r.Header.Set("Cookie", "__Host-prompt="+session)
	}
	if owner != "" {
		r.Header.Set("X-Owner", owner)
	}
	w := httptest.NewRecorder()
	serve(w, r)
	if w.Code != want || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("%s: HTTP %d, cache %s", path, w.Code, w.Header().Get("Cache-Control"))
	}
	return w
}

func TestInstallManifestAndIcons(t *testing.T) {
	archiveSetup(t)
	const site = `旅行 <资料> & "Pictures"`
	if _, err := db.Exec(`UPDATE branding SET name=? WHERE id=1`, site); err != nil {
		t.Fatal(err)
	}
	w := pwaGET(t, "/manifest.webmanifest", "", "", 200)
	var manifest struct {
		Name, Display, Scope, ID string
		Start                    string `json:"start_url"`
		Icons                    []struct{ Src, Sizes, Type, Purpose string }
	}
	if !strings.HasPrefix(w.Header().Get("Content-Type"), "application/manifest+json") || json.Unmarshal(w.Body.Bytes(), &manifest) != nil || manifest.Name != site || manifest.Start != "/" || manifest.Scope != "/" || manifest.ID != "/" || manifest.Display != "standalone" || len(manifest.Icons) != 3 {
		t.Fatalf("invalid manifest: %s", w.Body)
	}
	sizes := map[string]int{"/pwa/icon-192.png": 192, "/pwa/icon-512.png": 512, "/pwa/maskable.png": 512, "/pwa/icon-180.png": 180}
	for path, size := range sizes {
		w := pwaGET(t, path, "", "", 200)
		im, err := png.Decode(bytes.NewReader(w.Body.Bytes()))
		if err != nil || im.Bounds().Dx() != size || im.Bounds().Dy() != size || w.Header().Get("Content-Type") != "image/png" {
			t.Errorf("wrong icon %s", path)
		}
	}
	seen := map[string]bool{}
	for _, i := range manifest.Icons {
		size := sizes[i.Src]
		expected := "any"
		if i.Src == "/pwa/maskable.png" {
			expected = "maskable"
		}
		if seen[i.Src] || size < 192 || i.Sizes != fmt.Sprintf("%dx%d", size, size) || i.Purpose != expected || i.Type != "image/png" {
			t.Errorf("bad icon %+v", i)
		}
		seen[i.Src] = true
	}
	for _, path := range []string{"/pwa/client.js", "/pwa/panel.html", "/pwa/worker.js", "/pwa/other.png"} {
		pwaGET(t, path, "", "", 401)
	}
}

func TestPWAShellAndSessionBoundaries(t *testing.T) {
	archiveSetup(t)
	const token = "local-window-test"
	if _, err := db.Exec(`INSERT INTO sessions VALUES(?,1,5000000000)`, digest(token)); err != nil {
		t.Fatal(err)
	}
	var offline []byte
	for _, session := range []string{"", token} {
		w := pwaGET(t, "/", session, "", 200)
		html := w.Body.String()
		csp := w.Header().Get("Content-Security-Policy")
		for _, word := range []string{`rel="manifest"`, `rel="apple-touch-icon"`, `id="pwaOpen"`, `id="pwaLock"`, versionTag} {
			if !strings.Contains(html, word) {
				t.Errorf("missing %s", word)
			}
		}
		for _, word := range []string{"default-src 'none'", "worker-src 'self'", "script-src 'self';", "manifest-src 'self'"} {
			if !strings.Contains(csp, word) {
				t.Errorf("missing %s", word)
			}
		}
		js := pwaGET(t, "/app.js", session, "", 200).Body.Bytes()
		if !bytes.Contains(js, pwaClient) || bytes.Contains(js, galleryWindowJS) != (session != "") {
			t.Fatal("bad JS bundle")
		}
		sw := pwaGET(t, "/sw.js", session, "", 200)
		if !strings.HasPrefix(sw.Header().Get("Content-Type"), "text/javascript") || !bytes.Contains(sw.Body.Bytes(), pwaWorker) || !strings.Contains(sw.Body.String(), versionTag) {
			t.Fatal("worker missing")
		}
		if offline != nil && !bytes.Equal(offline, sw.Body.Bytes()) {
			t.Fatal("worker depends on account")
		}
		offline = sw.Body.Bytes()
	}
	if pwaGET(t, "/healthz", "", "", 200).Header().Get("X-Prompt-Version") != versionTag {
		t.Fatal("version check")
	}
	pwaGET(t, "/api/session", "", "1", 401)
	pwaGET(t, "/api/session", token, "", 409)
	pwaGET(t, "/api/session", token, "2", 409)
	session := pwaGET(t, "/api/session", token, "1", 204)
	if session.Header().Get("X-Prompt-Version") != versionTag {
		t.Fatal("signed-in tabs need the deployed version on resume")
	}
	if session.Body.Len() != 0 {
		t.Fatal("session check exposed data")
	}
	if _, err := db.Exec(`UPDATE sessions SET expires=0`); err != nil {
		t.Fatal(err)
	}
	pwaGET(t, "/api/session", token, "1", 401)
}
