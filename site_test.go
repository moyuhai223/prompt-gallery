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

func TestDashboardRequiresLogin(t *testing.T) {
	archiveSetup(t)
	if bytes.Count(home, []byte(`id="dashboardHome"`)) != 1 || !bytes.Contains(dashboardJS, []byte(`const dashboard =`)) {
		t.Fatal("missing dashboard shell or private module")
	}
	for _, path := range []string{"/", "/app.js", "/explore/", "/explore.js", "/share/", "/share.js"} {
		w := httptest.NewRecorder()
		serve(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 || strings.Contains(w.Body.String(), "dashboardHome") || bytes.Contains(w.Body.Bytes(), dashboardJS) {
			t.Errorf("unexpected response or private dashboard at %s: %d", path, w.Code)
		}
	}
}
