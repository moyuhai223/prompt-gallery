package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func TestProviderProfilesAndDrawing(t *testing.T) {
	archiveSetup(t)
	oldFile, oldClient := configFile, aiClient
	defer func() { configFile = oldFile; aiClient = oldClient }()
	configFile = filepath.Join(t.TempDir(), "ai.json")
	aiRate.Lock()
	delete(aiRate.uses, 92)
	aiRate.Unlock()
	if err := saveAI(aiSettings{Endpoint: "https://first.invalid/v1/chat/completions", Secret: "legacy-key", Model: "text-a", Enabled: true, Rev: 9}); err != nil {
		t.Fatal(err)
	}
	cfg := map[string]any{"endpoint": "https://second.invalid/v1", "label": "Studio", "secret": "second-key", "drawing": "canvas", "slot": 1, "rev": 9, "enabled": true, "members": true, "base64": true}
	out := postTest(t, configureAI, cfg, 200)
	if strings.Contains(out, "legacy-key") || strings.Contains(out, "second-key") {
		t.Fatal("secret returned")
	}
	postTest(t, configureAI, cfg, 409)
	cfg["rev"] = 10
	cfg["secret"] = ""
	cfg["endpoint"] = "https://third.invalid/v1"
	postTest(t, configureAI, cfg, 400)
	member := func(w http.ResponseWriter, r *http.Request) { aiTool(w, r, user{ID: 92}) }
	postTest(t, member, map[string]any{"slot": 0, "rev": 10, "action": "generate"}, 403)
	postTest(t, member, map[string]any{"slot": 1, "rev": 10, "action": "generate", "size": "invalid", "text": "show"}, 400)
	var img bytes.Buffer
	png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 5, 7)))
	calls := 0
	aiClient = &http.Client{Transport: testRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != "https://second.invalid/v1/images/generations" || r.Header.Get("Authorization") != "Bearer second-key" {
			t.Fatal("unexpected provider")
		}
		var req map[string]any
		json.NewDecoder(r.Body).Decode(&req)
		if req["response_format"] != "b64_json" || req["model"] != "canvas" || req["prompt"] != "a boat" || req["size"] != "1536x1024" {
			t.Fatal(req)
		}
		body := `{"data":[{"b64_json":"` + base64.StdEncoding.EncodeToString(img.Bytes()) + `"}]}`
		if calls > 1 {
			body = `{"data":[{"url":"https://example.invalid/a"}]}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	ask := map[string]any{"slot": 1, "rev": 10, "action": "generate", "size": "1536x1024", "text": "a boat"}
	out = postTest(t, member, ask, 200)
	if !strings.Contains(out, "data:image/png;base64,") || !strings.Contains(out, `"height":7`) {
		t.Fatal("invalid image")
	}
	postTest(t, member, ask, 502)
	if calls != 2 {
		t.Fatal(calls)
	}
	postTest(t, configureAI, map[string]any{"slot": 0, "clear": true, "rev": 10}, 200)
	remaining, e := readAI()
	if e != nil || remaining.Secret != "second-key" || remaining.Rev != 11 || len(remaining.Others) != 0 {
		t.Fatal("lost second provider")
	}
}
func TestPromptFoldersAndIsolation(t *testing.T) {
	archiveSetup(t)
	owner := func(w http.ResponseWriter, r *http.Request) { library(w, r, user{ID: 1}) }
	member := func(w http.ResponseWriter, r *http.Request) { library(w, r, user{ID: 2}) }
	l := libraryData{Folders: []libraryFolder{{ID: recordID, Name: "Light"}}, Notes: []libraryNote{{ID: otherID, Name: "sun", Folder: recordID, Body: "the sea", Star: true}}}
	postTest(t, owner, l, 200)
	postTest(t, owner, l, 409)
	countTest(t, "prompt_library", 2, 0)
	postTest(t, member, l, 200)
	l.Rev = 1
	l.Folders[0].Parent = recordID
	postTest(t, owner, l, 400)
	l.Folders = nil
	postTest(t, owner, l, 400)
	l.Notes[0].Folder = ""
	postTest(t, owner, l, 200)
	var rev int
	if db.QueryRow("SELECT rev FROM prompt_library WHERE owner=2").Scan(&rev) != nil || rev != 1 {
		t.Fatal("member revision changed")
	}
}
