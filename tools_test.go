package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
)

type testRoundTrip func(*http.Request) (*http.Response, error)

func (f testRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func postTest(t *testing.T, fn http.HandlerFunc, body any, want int) string {
	t.Helper()
	b, _ := json.Marshal(body)
	w := httptest.NewRecorder()
	fn(w, httptest.NewRequest("POST", "/", bytes.NewReader(b)))
	if w.Code != want {
		t.Fatalf("got %d, expected %d: %s", w.Code, want, w.Body.String())
	}
	return w.Body.String()
}
func TestAIServiceBoundary(t *testing.T) {
	archiveSetup(t)
	aiRate.Lock()
	delete(aiRate.uses, 72)
	aiRate.Unlock()
	oldPath, oldClient := configFile, aiClient
	configFile = filepath.Join(t.TempDir(), "ai.json")
	defer func() { configFile = oldPath; aiClient = oldClient }()
	for _, ip := range []string{"127.0.0.1", "10.0.0.1", "::1", "::ffff:192.168.1.1", "169.254.169.254", "fd00::1"} {
		if publicIP(netip.MustParseAddr(ip)) {
			t.Fatal(ip)
		}
	}
	for _, uri := range []string{"http://example.invalid", "https://user:pass@example.invalid/v1", "https://localhost/v1", "https://127.0.0.1/v1", "https://example.invalid/v1?secret=value"} {
		if aiEndpoint(uri) != "" {
			t.Fatal(uri)
		}
	}
	admin := func(w http.ResponseWriter, r *http.Request) { aiTool(w, r, user{ID: 72, Admin: true}) }
	member := func(w http.ResponseWriter, r *http.Request) { aiTool(w, r, user{ID: 73}) }
	postTest(t, admin, map[string]any{}, 403)
	cfg := aiSettings{Endpoint: "https://provider.invalid/v1/", Secret: "fixture_only", Model: "writing", Vision: "vision", Enabled: true}
	if strings.Contains(postTest(t, configureAI, cfg, 200), cfg.Secret) {
		t.Fatal("credential echoed")
	}
	cfg.Rev = 1
	cfg.Secret = ""
	cfg.Endpoint = "https://new.invalid/v1"
	postTest(t, configureAI, cfg, 400)
	postTest(t, member, map[string]any{}, 403)
	postTest(t, admin, map[string]any{"rev": 0}, 409)
	var b bytes.Buffer
	jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 3, 3)), nil)
	for _, op := range []string{"polish", "expand", "en", "zh", "vision"} {
		aiClient = &http.Client{Transport: testRoundTrip(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != "https://provider.invalid/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer fixture_only" {
				t.Fatal("provider request")
			}
			raw, _ := io.ReadAll(r.Body)
			s := string(raw)
			vis := op == "vision"
			if strings.Contains(s, "data:image/jpeg;base64,") != vis || strings.Contains(s, "original text") == vis || strings.Contains(s, `"model":"vision"`) != vis {
				t.Fatal("wrong modality")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"model response"}}]}`))}, nil
		})}
		if !strings.Contains(postTest(t, admin, map[string]any{"rev": 1, "action": op, "text": "original text", "image": base64.StdEncoding.EncodeToString(b.Bytes())}, 200), "model response") {
			t.Fatal(op)
		}
	}
	postTest(t, configureAI, map[string]any{"clear": true, "rev": 1}, 200)
	postTest(t, admin, map[string]any{}, 403)
}
func TestShareLifecycle(t *testing.T) {
	v := archiveSetup(t)
	v.Memo = "private note"
	v.Prompt = "private prompt"
	saveTest(t, 1, change{Rows: []work{v}}, 200)
	owner := func(w http.ResponseWriter, r *http.Request) { shares(w, r, user{ID: 1}) }
	other := func(w http.ResponseWriter, r *http.Request) { shares(w, r, user{ID: 2}) }
	grant := map[string]any{"id": v.ID, "hours": 24, "rev": 1}
	postTest(t, other, grant, 409)
	makeGrant := func() map[string]string {
		var created struct{ Token string }
		json.Unmarshal([]byte(postTest(t, owner, grant, 200)), &created)
		return map[string]string{"token": created.Token}
	}
	first := makeGrant()
	raw := postTest(t, visit, first, 200)
	if strings.Contains(raw, "private") || strings.Contains(raw, "/media/") || strings.Contains(raw, v.ID) {
		t.Fatal("private fields leaked")
	}
	grant["prompt"] = true
	grant["password"] = "test-password"
	locked := makeGrant()
	postTest(t, visit, first, 404)
	postTest(t, visit, locked, 401)
	locked["password"] = "wrong"
	postTest(t, visit, locked, 401)
	locked["password"] = "test-password"
	if !strings.Contains(postTest(t, visit, locked, 200), v.Prompt) {
		t.Fatal("missing prompt")
	}
	postTest(t, other, map[string]any{"id": v.ID, "revoke": true}, 200)
	postTest(t, visit, locked, 200)
	db.Exec("UPDATE shares SET expires=0")
	postTest(t, visit, locked, 404)
	delete(grant, "password")
	fresh := makeGrant()
	v.Star = true
	saveTest(t, 1, change{Rows: []work{v}, Rev: 1}, 200)
	postTest(t, visit, fresh, 200)
	v.Prompt = "changed"
	saveTest(t, 1, change{Rows: []work{v}, Rev: 2}, 200)
	postTest(t, visit, fresh, 404)
	grant["rev"] = 3
	fresh = makeGrant()
	saveTest(t, 1, change{Remove: []string{v.ID}, Rev: 3}, 200)
	saveTest(t, 1, change{Restore: v.ID, Rev: 4}, 200)
	postTest(t, visit, fresh, 404)
	grant["rev"] = 5
	fresh = makeGrant()
	db.Exec("UPDATE users SET disabled=1 WHERE id=1")
	db.Exec("UPDATE users SET disabled=0 WHERE id=1")
	postTest(t, visit, fresh, 404)
}
func TestReleaseChannels(t *testing.T) {
	if !newer("v1.3.0", "v1.3.0-rc.11") || !newer("v1.10.0", "v1.9.0") || newer("v1.2.0", versionTag) {
		t.Fatal("version ordering")
	}
	r := publishedVersions([]releaseInfo{{Tag: "v1.0.0"}, {Tag: "v99.0.0-rc.2", Prerelease: true}, {Tag: "v99.0.0-rc.12", Prerelease: true}, {Tag: "v2.0.0", Draft: true}, {Tag: "v2.0.0 invalid"}})
	if r["stableURL"] != "" || r["previewURL"] != projectURL+"/releases/tag/v99.0.0-rc.12" {
		t.Fatal(r)
	}
}

func TestReleaseNotesMatchDisplayedChannel(t *testing.T) {
	// The result must not depend on the order of releases returned by GitHub.
	releases := []releaseInfo{{Tag: "v99.0.0-rc.8", Prerelease: true}, {Tag: "v98.0.1"}, {Tag: "v99.0.0-rc.1", Prerelease: true}, {Tag: "v98.0.0"}}
	got := publishedVersions(releases)
	for channel, tag := range map[string]string{"stable": "v98.0.1", "preview": "v99.0.0-rc.8"} {
		if got[channel] != tag || got[channel+"URL"] != projectURL+"/releases/tag/"+tag {
			t.Errorf("%s: version %s links to %s", channel, got[channel], got[channel+"URL"])
		}
	}
}
