package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSiteRevisionAndBranding(t *testing.T) {
	archiveSetup(t)
	change := func(x identity, code int) {
		b, _ := json.Marshal(x)
		w := httptest.NewRecorder()
		siteAdmin(w, httptest.NewRequest("POST", "/api/admin", bytes.NewReader(b)))
		if w.Code != code {
			t.Fatalf("expected %d; got %d: %s", code, w.Code, w.Body.String())
		}
	}
	change(identity{Name: "  "}, 400)
	change(identity{Name: "Gallery", Logo: "https://example.invalid/remote.png"}, 400)
	change(identity{Name: "A < B & C"}, 200)
	change(identity{Name: "stale"}, 409)
	if got := branded([]byte(`<title>Prompt.</title><!--site-logo-->`)); got != "<title>A &lt; B &amp; C</title>" {
		t.Fatal(got)
	}
	for _, size := range []int{129, 128} {
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, size, size))); err != nil {
			t.Fatal(err)
		}
		code := 200
		if size == 129 {
			code = 400
		}
		change(identity{Name: "Gallery", Logo: "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes()), Rev: 1}, code)
	}
	if !strings.Contains(branded(login), `<img src="data:image/png;base64,`) {
		t.Fatal("logo missing")
	}
	w := httptest.NewRecorder()
	serve(w, httptest.NewRequest("GET", "/api/admin", nil))
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
}

func TestSharedInterfaceAndSiteName(t *testing.T) {
	archiveSetup(t)
	if _, err := db.Exec(`UPDATE branding SET name=? WHERE id=1`, `Gallery <Inbox> & Photos`); err != nil {
		t.Fatal(err)
	}
	for scope, doc := range map[string][]byte{"library": home, "login": login, "explore": explorePage, "share": publicPage} {
		header, _, _ := bytes.Cut(doc, []byte("<script"))
		html := branded(header)
		if !strings.Contains(html, `data-page="`+scope+`"`) || strings.Count(html, "<style>"+sharedUI+"</style>") != 1 || strings.Contains(html, "<!--shared-ui-->") {
			t.Errorf("missing or repeated theme in %s", scope)
		}
		if !strings.Contains(html, `Gallery &lt;Inbox&gt; &amp; Photos`) || strings.Contains(html, "<Inbox>") {
			t.Errorf("wrong branding in %s", scope)
		}
		if scope != "library" && strings.Contains(html, `id="rail"`) {
			t.Errorf("private navigation in %s", scope)
		}
	}
}

func TestDashboardAndTemplatesRequireLogin(t *testing.T) {
	archiveSetup(t)
	if bytes.Count(home, []byte(`id="dashboardHome"`)) != 1 || !bytes.Contains(dashboardJS, []byte(`const dashboard =`)) {
		t.Fatal("missing dashboard shell or private module")
	}
	if bytes.Count(home, []byte(`id="templateDialog"`)) != 1 || !bytes.Contains(templatesJS, []byte(`const promptTemplates =`)) {
		t.Fatal("missing prompt composer or private module")
	}
	for _, path := range []string{"/", "/app.js", "/explore/", "/explore.js", "/share/", "/share.js"} {
		w := httptest.NewRecorder()
		serve(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 || strings.Contains(w.Body.String(), "dashboardHome") || bytes.Contains(w.Body.Bytes(), galleryWindowJS) || bytes.Contains(w.Body.Bytes(), dashboardJS) || strings.Contains(w.Body.String(), "tplSelectAll") || bytes.Contains(w.Body.Bytes(), templatesJS) {
			t.Errorf("unexpected response or private interface at %s: %d", path, w.Code)
		}
	}
}

func TestSamplePhotosAreSeparateAndPrivate(t *testing.T) {
	archiveSetup(t)
	const token = "local-example-test"
	if _, err := db.Exec(`INSERT INTO sessions VALUES(?,1,5000000000)`, digest(token)); err != nil {
		t.Fatal(err)
	}
	get := func(path string, loggedIn bool, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest("GET", path, nil)
		if loggedIn {
			req.Header.Set("Cookie", "__Host-prompt="+token)
		}
		w := httptest.NewRecorder()
		serve(w, req)
		if w.Code != want {
			t.Fatalf("GET %s: got %d, want %d", path, w.Code, want)
		}
		return w
	}
	script := get("/app.js", true, 200).Body.Bytes()
	if !bytes.Contains(script, galleryWindowJS) || !bytes.Contains(script, []byte("gallerySentinel")) {
		t.Fatal("signed-in script lacks the gallery window")
	}
	if !bytes.Contains(script, templatesJS) || !bytes.Contains(script, []byte(`tplSelectAll`)) {
		t.Fatal("signed-in script lacks template controls")
	}
	if bytes.Contains(script, []byte("data:image/webp;base64,UklGR")) || len(script) > 300<<10 {
		t.Fatalf("unexpected embedded photos or large script: %d bytes", len(script))
	}
	files, err := samplePhotos.ReadDir("samples")
	if err != nil || len(files) != 9 {
		t.Fatalf("example photos: %d, %v", len(files), err)
	}
	for _, f := range files {
		path := "/samples/" + f.Name()
		if !bytes.Contains(script, []byte(path)) {
			t.Errorf("missing reference to %s", path)
		}
		get(path, false, 401)
		w := get(path, true, 200)
		_, kind, err := image.DecodeConfig(w.Body)
		if err != nil || kind != "webp" || w.Header().Get("Content-Type") != "image/webp" || w.Header().Get("Cross-Origin-Resource-Policy") != "same-origin" {
			t.Errorf("invalid photo at %s: %s, %v", path, kind, err)
		}
	}
	get("/samples/missing.webp", true, 404)
	get("/samples/../index.html", true, 404)
}

func TestCoverGeometryUsesOnlyOwnerThumbnails(t *testing.T) {
	v := archiveSetup(t)
	for _, id := range []int64{1, 2} {
		saveTest(t, id, change{Rows: []work{v}}, 200)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 35, 19))); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE media SET thumb=?,original=x'' WHERE owner=1`, buf.Bytes()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{1, 2} {
		w := httptest.NewRecorder()
		state(w, user{ID: id})
		var result struct {
			Shapes map[string]string
			Sizes  map[string][2]int
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != 200 {
			t.Fatalf("state: %v (%d)", err, w.Code)
		}
		if id == 1 && (result.Shapes[v.Images[0]] != "wide" || result.Sizes[v.Images[0]] != [2]int{35, 19}) {
			t.Fatalf("wrong geometry: %+v", result)
		}
		if id == 2 && (len(result.Shapes) != 0 || len(result.Sizes) != 0) {
			t.Fatalf("unexpected size for an invalid thumbnail: %+v", result)
		}
	}
}

func TestMenuVersionAndAdminUpdates(t *testing.T) {
	archiveSetup(t)
	const token = "menu-test"
	if _, err := db.Exec(`INSERT INTO sessions VALUES(?,1,5000000000)`, digest(token)); err != nil {
		t.Fatal(err)
	}
	get := func(path string) string {
		t.Helper()
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Cookie", "__Host-prompt="+token)
		w := httptest.NewRecorder()
		serve(w, req)
		if w.Code != 200 {
			t.Fatalf("GET %s: %d", path, w.Code)
		}
		return w.Body.String()
	}
	shell := get("/")
	if !strings.Contains(shell, `id="menuVersion">Prompt · `+strings.TrimPrefix(versionTag, "v")+`</span>`) ||
		!strings.Contains(shell, `id="runningVersion">`+versionTag+`</span>`) || strings.Contains(shell, "<!--prompt-version-->") {
		t.Fatal("menu and version pane must use the running server version")
	}
	if !strings.Contains(shell, `id="menuUpdate" hidden`) || strings.Contains(get("/app.js"), "admin/updates") {
		t.Fatal("ordinary accounts must not see or check for updates")
	}
	if _, err := db.Exec(`UPDATE users SET admin=1 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if script := get("/app.js"); !strings.Contains(script, string(upgradeJS)) || !strings.Contains(script, "admin/updates") {
		t.Fatal("missing admin release checker")
	}
}

func TestPrivateViewerAndMediaProgress(t *testing.T) {
	archiveSetup(t)
	const token = "test-viewer"
	if _, err := db.Exec(`INSERT INTO sessions VALUES(?,1,5000000000)`, digest(token)); err != nil {
		t.Fatal(err)
	}
	const id = "deadbeef000000000000000000000001"
	if _, err := db.Exec(`INSERT INTO media(owner,id,mime,original,thumb,created) VALUES(1,?,'image/png',?,?,1)`, id, []byte("original"), []byte("sm")); err != nil {
		t.Fatal(err)
	}
	get := func(path string, loggedIn bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		if loggedIn {
			r.Header.Set("Cookie", "__Host-prompt="+token)
		}
		w := httptest.NewRecorder()
		serve(w, r)
		return w
	}
	for _, private := range []bool{true, false} {
		if bytes.Contains(get("/app.js", private).Body.Bytes(), viewerJS) != private {
			t.Fatal("viewer should be bundled only for authenticated users")
		}
	}
	for suffix, length := range map[string]string{"": "8", "?thumb=1": "2"} {
		path := "/media/" + id + suffix
		if got := get(path, false); got.Code != 401 {
			t.Fatalf("anonymous media request: %d", got.Code)
		}
		got := get(path, true)
		if got.Code != 200 || got.Header().Get("Content-Length") != length || got.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("bad content length or cache policy for %s: %d %v", suffix, got.Code, got.Header())
		}
	}
}
