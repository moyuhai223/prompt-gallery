package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConsoleCodesAndPrivacy(t *testing.T) {
	for _, tc := range []struct {
		http       int
		hint, want string
		unknown    bool
	}{
		{401, "invalid_api_key", "authentication", false}, {403, "", "permission", false}, {402, "", "provider_quota", false}, {404, "", "endpoint", false}, {429, "", "rate_limit", false}, {429, "insufficient_quota", "provider_quota", false}, {422, "invalid_size", "size", false}, {400, "content_policy_violation", "content_policy", false}, {400, "unsupported_parameter", "parameters", false}, {400, "invalid_image", "reference", false}, {400, "output_format", "format", false}, {400, "complexity", "advanced_options", false}, {502, "", "provider_unavailable", true}, {504, "", "timeout", true}, {408, "", "timeout", true}, {503, "auth_unavailable", "gateway_auth", true}, {403, "image generation is disabled for this credential", "gateway_images_disabled", false}, {429, "model_cooldown", "gateway_cooldown", false}, {400, "unknown provider for model", "gateway_model", false},
	} {
		p := providerProblem(tc.http, []byte(`{"error":{"code":"`+tc.hint+`","message":"private_fixture"}}`))
		if p.code != 502 || p.diagnostic.Reason != tc.want || p.diagnostic.Unknown != tc.unknown || strings.Contains(p.encoded(), "private_fixture") {
			t.Fatal(tc.want, p.encoded())
		}
	}
}
func TestConsoleDirectAndMalformed(t *testing.T) {
	c, _ := jobSetup(t)
	cfg, _ := readAI()
	count := 0
	for _, tc := range []struct {
		status     int
		body, want string
	}{
		{401, `{"error":{"message":"not-in-results"}}`, "authentication"}, {200, `{"error":{"code":"model_not_found"}}`, "model"}, {200, `{"data":[{"url":"https://example.invalid/img"}]}`, "url_only"}, {200, "<html>private</html>", "invalid_response"}, {200, `{"data":[]}`, "missing_image"}, {200, `{"data":[{"b64_json":"#"}]}`, "invalid_base64"}, {200, `{"data":[{"b64_json":"YWJjZA=="}]}`, "image_decode"}, {0, "", "timeout"},
	} {
		aiClient = &http.Client{Timeout: 75 * time.Second, Transport: testRoundTrip(func(r *http.Request) (*http.Response, error) {
			count++
			if tc.status == 0 {
				return nil, context.DeadlineExceeded
			}
			return &http.Response{Header: http.Header{"X-Request-Id": {"req_not-in-results"}}, StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		})}
		_, p := executeDrawing(context.Background(), cfg, 1, c.Prompt, c.Size, nil, drawOptions{}, nil)
		if p == nil || p.code != 502 || p.diagnostic.Reason != tc.want || p.diagnostic.Upstream != tc.status || strings.Contains(p.encoded(), cfg.Secret) || strings.Contains(p.encoded(), "example.invalid") {
			t.Fatal(tc.want, p)
		}
	}
	if count != 8 || aiClient.Timeout != 75*time.Second || drawClient(0, 300).Timeout != 300*time.Second {
		t.Fatal("unexpected repeat or timeout change")
	}
}
func TestConsoleSunburstWireAndIdempotency(t *testing.T) {
	c, img := jobSetup(t)
	c.Count = 1
	c.Slots = []int{0}
	c.Token = recordID
	c.Size = "1536x864"
	v := 84
	c.Options = drawOptions{Quality: "xhigh", Format: "webp", Background: "transparent", Complexity: "high", Compression: &v}
	cfg, _ := readAI()
	cfg.Drawing = "gpt-image-2.6-sunburst"
	cfg.Base64 = true
	cfg.DrawTimeout = 407
	cfg.Capabilities = drawCapabilities{Sizes: []string{c.Size}, Qualities: []string{"xhigh"}, Formats: []string{"webp"}, Background: true, Complexity: true, Compression: true}
	if saveAI(cfg) != nil {
		t.Fatal("save")
	}
	for _, size := range []string{"1024x1024", "1536x864", "864x1536", "1152x864", "3840x2160", "auto"} {
		if !sunburstSize(size) {
			t.Fatal(size)
		}
	}
	for _, size := range []string{"256x256", "1920x512", "1025x1024", "3840x3840", "1024X1024", ""} {
		if sunburstSize(size) {
			t.Fatal(size)
		}
	}
	bad := c
	bad.Options.Format = "jpeg"
	postTest(t, jobAPI(1), bad, 400)
	bad = c
	bad.Slots = []int{1}
	postTest(t, jobAPI(1), bad, 400)
	bad = c
	bad.Options.Complexity = "max"
	postTest(t, jobAPI(1), bad, 400)
	postTest(t, jobAPI(1), c, 200)
	if !strings.Contains(postTest(t, jobAPI(1), c, 200), "reused") {
		t.Fatal("duplicate submission")
	}
	jobCount(t, "queued", 1)
	called := 0
	aiClient = &http.Client{Transport: testRoundTrip(func(r *http.Request) (*http.Response, error) {
		called++
		if r.URL.Path != "/v1/images/generations" || r.Header.Get("Content-Type") != "application/json" {
			t.Fatal("route")
		}
		var p map[string]any
		json.NewDecoder(r.Body).Decode(&p)
		if p["response_format"] != nil || p["output_compression"] != float64(84) || p["n"] != float64(1) || p["size"] != c.Size || p["model"] != cfg.Drawing || p["complexity"] != "high" || p["quality"] != "xhigh" || p["output_format"] != "webp" || p["background"] != "transparent" {
			t.Fatal("unexpected fields")
		}
		d, ok := r.Context().Deadline()
		if !ok || time.Until(d) < 400*time.Second {
			t.Fatal("timeout override missing")
		}
		return jobResponse(200, img), nil
	})}
	runNextJob()
	jobCount(t, "done", 1)
	if runNextJob() || called != 1 {
		t.Fatal("replayed")
	}
	s := jobGet(t, 1)
	if !strings.Contains(s, `"quality":"xhigh"`) || strings.Contains(s, recordID) || strings.Contains(s, img) {
		t.Fatal("bad history")
	}
}
func TestConsoleMaskWireAndCleanup(t *testing.T) {
	c, src := jobSetup(t)
	c.Count = 1
	c.Slots = []int{0}
	c.Refs = []string{src}
	cfg, _ := readAI()
	cfg.Capabilities = drawCapabilities{Mask: true, Formats: []string{"png"}, Complexity: true}
	c.Options = drawOptions{Format: "png", Complexity: "low"}
	if saveAI(cfg) != nil {
		t.Fatal("save")
	}
	mask := image.NewNRGBA(image.Rect(0, 0, 16, 8))
	mask.Set(0, 0, color.NRGBA{R: 250, A: 255})
	var out bytes.Buffer
	png.Encode(&out, mask)
	c.Mask = "wrong"
	postTest(t, jobAPI(1), c, 400)
	c.Mask = base64.StdEncoding.EncodeToString(out.Bytes())
	postTest(t, jobAPI(1), c, 200)
	aiClient = &http.Client{Transport: testRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/v1/images/edits" || r.ParseMultipartForm(4<<20) != nil || r.FormValue("output_format") != "png" || r.FormValue("complexity") != "low" || r.FormValue("size") != c.Size {
			t.Fatal("edit")
		}
		for _, key := range []string{"image", "mask"} {
			f, h, e := r.FormFile(key)
			if e != nil || h.Header.Get("Content-Type") != "image/png" {
				t.Fatal(key)
			}
			defer f.Close()
			im, e := png.Decode(f)
			if e != nil || im.Bounds().Dx() != 16 || im.Bounds().Dy() != 8 {
				t.Fatal("shape")
			}
			if key == "mask" {
				red, _, _, alpha := im.At(0, 0).RGBA()
				_, _, _, clear := im.At(1, 0).RGBA()
				if red != 0 || alpha == 0 || clear != 0 {
					t.Fatal("mask color or alpha")
				}
			}
		}
		return jobResponse(200, src), nil
	})}
	runNextJob()
	jobCount(t, "done", 1)
	var n int
	if db.QueryRow(`SELECT count(*) FROM draw_options WHERE mask IS NOT NULL`).Scan(&n) != nil || n != 0 {
		t.Fatal("mask was retained")
	}
	postTest(t, jobAPI(1), drawCommand{Action: "delete", Batch: 1}, 200)
	if db.QueryRow(`SELECT (SELECT count(*) FROM draw_options)+(SELECT count(*) FROM draw_attempts)`).Scan(&n) != nil || n != 0 {
		t.Fatal("orphans")
	}
}
func TestConsoleAtomicRetryAndSnapshot(t *testing.T) {
	c, src := jobSetup(t)
	postTest(t, jobAPI(1), c, 200)
	count := 0
	aiClient = &http.Client{Transport: testRoundTrip(func(r *http.Request) (*http.Response, error) {
		count++
		if count == 2 {
			return nil, context.DeadlineExceeded
		}
		if count == 1 || count == 3 {
			return jobResponse(401, src), nil
		}
		return jobResponse(200, src), nil
	})}
	for range 4 {
		runNextJob()
	}
	jobCount(t, "failed", 3)
	retry := drawCommand{Action: "retryFailed", Batch: 1, Rev: 3, Retry: []retryItem{{1, 1}, {2, 1}}}
	postTest(t, jobAPI(1), retry, 409)
	jobCount(t, "queued", 0)
	retry.Retry[1].ID = 4
	postTest(t, jobAPI(1), retry, 409)
	retry.Retry[1].ID = 3
	postTest(t, jobAPI(2), retry, 409)
	postTest(t, jobAPI(1), retry, 200)
	jobCount(t, "queued", 2)
	postTest(t, jobAPI(1), retry, 409)
	runNextJob()
	runNextJob()
	jobCount(t, "done", 3)
	if count != 6 || runNextJob() {
		t.Fatal("paid replay")
	}
	s := jobGet(t, 1)
	if !strings.Contains(s, `"unknown":true`) || !strings.Contains(s, `"reason":"authentication"`) || strings.Contains(s, src) || strings.Contains(jobGet(t, 2), "timeout") {
		t.Fatal("diagnostic or isolation")
	}
	path := filepath.Join(t.TempDir(), "copy.db")
	if _, err := db.Exec(`UPDATE users SET admin=1 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if err := writeSnapshot(path); err != nil {
		t.Fatal(err)
	}
	snap, e := sql.Open("sqlite", path)
	if e != nil {
		t.Fatal(e)
	}
	defer snap.Close()
	var n int
	if snap.QueryRow(`SELECT (SELECT count(*) FROM draw_options)+(SELECT count(*) FROM draw_attempts)`).Scan(&n) != nil || n != 0 {
		t.Fatal("snapshot has private job data")
	}
}
func TestConsolePrivateModelCheck(t *testing.T) {
	jobSetup(t)
	admin := func(w http.ResponseWriter, r *http.Request) { checkDrawing(w, r, user{ID: 1, Admin: true}) }
	postTest(t, admin, map[string]int{"rev": 4}, 409)
	count := 0
	aiClient = &http.Client{Transport: testRoundTrip(func(r *http.Request) (*http.Response, error) {
		count++
		if r.URL.Path != "/v1/models" || r.Method != "GET" || r.Header.Get("Authorization") != "Bearer not-in-results" {
			t.Fatal("not read only")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":[{"id":"Ink"},{"id":"private-marker"}]}`))}, nil
	})}
	out := postTest(t, admin, map[string]int{"rev": 3}, 200)
	if count != 1 || !strings.Contains(out, `"found":true`) || strings.Contains(out, "marker") {
		t.Fatal("invalid model check")
	}
	cfg, _ := readAI()
	cfg.Others = nil
	cfg.DrawTimeout = 601
	postTest(t, configureAI, cfg, 400)
}
