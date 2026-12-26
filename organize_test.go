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
	"path/filepath"
	"strings"
	"testing"
)

func TestExactDuplicatesAreOwnerScoped(t *testing.T) {
	v := archiveSetup(t)
	saveTest(t, 1, change{Rows: []work{v}}, 200)
	probe := func(owner, rev int64, files []filePrint, want int) string {
		return postTest(t, func(w http.ResponseWriter, r *http.Request) { duplicates(w, r, user{ID: owner}) }, map[string]any{"rev": rev, "files": files}, want)
	}
	q := []filePrint{{checksum([]byte{0}), 1}, {checksum([]byte{1}), 1}}
	probe(1, 1, nil, 400)
	probe(1, 1, make([]filePrint, 51), 400)
	probe(1, 1, []filePrint{{"oops", 1}}, 400)
	probe(1, 0, q, 409)
	if s := probe(1, 1, q, 200); !strings.Contains(s, `["`+recordID+`",""]`) {
		t.Fatal(s)
	}
	if s := probe(2, 0, q, 200); !strings.Contains(s, `["",""]`) {
		t.Fatal(s)
	}
	saveTest(t, 1, change{Rev: 1, Remove: []string{recordID}}, 200)
	if s := probe(1, 2, q, 200); !strings.Contains(s, `["",""]`) {
		t.Fatal(s)
	}
	saveTest(t, 1, change{Rev: 2, Restore: recordID}, 200)
	if _, e := db.Exec(`UPDATE media SET original=x'' WHERE owner=1`); e != nil {
		t.Fatal(e)
	}
	if _, e := db.Exec(`INSERT INTO cloud_media VALUES(?,?,?,?)`, 1, imgID, 1, q[1].SHA256); e != nil {
		t.Fatal(e)
	}
	if s := probe(1, 3, q, 200); !strings.Contains(s, `["","`+recordID+`"]`) {
		t.Fatal(s)
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/duplicates", nil)
	req.Header.Set("X-Prompt", "1")
	serve(w, req)
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
}
func TestOrganizeValidation(t *testing.T) {
	for _, s := range []string{`{}`, `{"name":"n","prompt":"p","tags":"a"}`, `{"name":"n","prompt":"p","tags":[]}`, `{"name":" ","prompt":"p","tags":["w"]}`, `{"name":"n","prompt":"","tags":["w"]}`, `{"name":"n","prompt":"p","tags":["w"]} trailing`} {
		if _, ok := parseOrganization(s); ok {
			t.Fatal(s)
		}
	}
	out, ok := parseOrganization("```json\n" + `{"name":"  蓝调  ","category":"私人标签","tags":["#海景","海景","BLUE","blue",""],"style":"电影感","prompt":" 海浪 ","id":"untrusted"}` + "\n```")
	if !ok || out.Category != "其他" || out.Name != "蓝调" || out.Prompt != "海浪" || strings.Join(out.Tags, ",") != "电影感,海景,BLUE" {
		t.Fatal(out)
	}
}
func TestOrganizeProviderAndConsentBoundary(t *testing.T) {
	archiveSetup(t)
	oldPath, client := configFile, aiClient
	configFile = filepath.Join(t.TempDir(), "ai.json")
	defer func() { configFile = oldPath; aiClient = client }()
	cfg := aiSettings{Endpoint: "https://provider.invalid/v1", Model: "text-model", Vision: "image-model", Enabled: true, Secret: "mock-credential-123"}
	postTest(t, configureAI, cfg, 200)
	fn := func(w http.ResponseWriter, r *http.Request) { aiTool(w, r, user{ID: 1, Admin: true}) }
	var buf bytes.Buffer
	jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 4)), nil)
	buf.WriteString("private-original")
	pic := base64.StdEncoding.EncodeToString(buf.Bytes())
	args := map[string]any{"action": "organize", "rev": 1, "text": "never-send-this", "image": "invalid"}
	postTest(t, fn, args, 400)
	args["image"] = pic
	postTest(t, func(w http.ResponseWriter, r *http.Request) { aiTool(w, r, user{ID: 2}) }, args, 403)
	calls := 0
	aiClient = &http.Client{Transport: testRoundTrip(func(req *http.Request) (*http.Response, error) {
		calls++
		b, _ := io.ReadAll(req.Body)
		s := string(b)
		if strings.Contains(s, "never-send-this") || strings.Contains(s, pic) || strings.Contains(s, "仅输出提示词正文") || !strings.Contains(s, `"model":"image-model"`) || !strings.Contains(s, "data:image/jpeg;base64,") {
			t.Fatal("unexpected data passed to provider")
		}
		content := `{"name":"雾中","category":"自然","tags":["光","湖"],"style":"胶片","prompt":"湖面薄雾","images":["no"],"id":"bad"}`
		if calls == 2 {
			content = "not a JSON object"
		}
		x, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": content}}}, "usage": map[string]int{"total_tokens": 42}})
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(x))}, nil
	})}
	s := postTest(t, fn, args, 200)
	if strings.Contains(s, "bad") || strings.Contains(s, "images") || !strings.Contains(s, "湖面薄雾") {
		t.Fatal(s)
	}
	postTest(t, fn, args, 502)
	if _, err := db.Exec(`INSERT INTO ai_limits(owner,cap,rev) VALUES(1,2,1)`); err != nil {
		t.Fatal(err)
	}
	postTest(t, fn, args, 429)
	var n, ok, tokens int
	if err := db.QueryRow(`SELECT calls,ok,tokens FROM ai_calls WHERE owner=1 AND kind='organize'`).Scan(&n, &ok, &tokens); err != nil || n != 2 || ok != 1 || tokens != 42 || calls != 2 {
		t.Fatal(n, ok, tokens, calls, err)
	}
	countTest(t, "works", 1, 0)
}
