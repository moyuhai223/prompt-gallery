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
