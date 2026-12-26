package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func visualPhoto(t *testing.T, w, q int, reverse bool) []byte {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, w, w/2))
	for y := 0; y < w/2; y++ {
		for x := 0; x < w; x++ {
			p := x * 255 / w
			if reverse {
				p = 255 - p
			}
			im.SetRGBA(x, y, color.RGBA{byte(p), byte(y * 480 / w), byte(255 - p), 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, im, &jpeg.Options{Quality: q}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
func TestVisualResizingAndCompression(t *testing.T) {
	a := visualGrid(visualPhoto(t, 700, 95, false))
	b := visualGrid(visualPhoto(t, 160, 42, false))
	c := visualGrid(visualPhoto(t, 160, 92, true))
	if len(a) != cells || visualScore(a, b) < 95 || visualScore(a, c) > 75 || visualScore(a, a) != 100 || visualScore(a, b) != visualScore(b, a) {
		t.Fatalf("same %d, different %d", visualScore(a, b), visualScore(a, c))
	}
	if len(visualGrid([]byte("not a jpeg"))) != 0 || len(visualGrid(visualPhoto(t, 1290, 80, false))) != 0 {
		t.Fatal("invalid preview")
	}
}
func visualTestAPI(id int64) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { visualAPI(w, r, user{ID: id}) }
}
func TestVisualAccessVersionsAndRelated(t *testing.T) {
	a := archiveSetup(t)
	imageA := visualPhoto(t, 700, 95, false)
	imageB := visualPhoto(t, 200, 50, false)
	imageC := visualPhoto(t, 320, 80, true)
	if _, err := db.Exec(`UPDATE media SET thumb=? WHERE owner=1`, imageA); err != nil {
		t.Fatal(err)
	}
	const i2 = "aaaabbbbccccdddd0000111122223333"
	const i3 = "ffffeeeeccccdddd0000111122223333"
	for id, b := range map[string][]byte{i2: imageB, i3: imageC} {
		if _, e := db.Exec(`INSERT INTO media VALUES(1,?,'image/jpeg',x'',?,0)`, id, b); e != nil {
			t.Fatal(e)
		}
	}
	b := a
	b.ID = otherID
	b.Images = []string{"/media/" + i3, "/media/" + i2}
	saveTest(t, 1, change{Rows: []work{a, b}}, 200)
	api := visualTestAPI(1)
	postTest(t, api, visualRequest{Action: "index"}, 409)
	idx := visualRequest{Action: "index", Rev: 1}
	postTest(t, api, idx, 200)
	countTest(t, "visual_v1", 1, 3)
	if s := postTest(t, api, idx, 200); !strings.Contains(s, `"count":0`) {
		t.Fatal(s)
	}
	var result struct {
		Hits    []visualItem
		Pairs   []visualPair
		Scanned int
	}
	q := visualRequest{Action: "search", Rev: 1, Image: base64.StdEncoding.EncodeToString(imageA)}
	body := postTest(t, api, q, 200)
	if json.Unmarshal([]byte(body), &result) != nil || result.Scanned != 3 || len(result.Hits) != 2 || result.Hits[0].Work != a.ID || result.Hits[1].Src != b.Images[1] || strings.Contains(body, q.Image) {
		t.Fatal(body)
	}
	q.Image = "bad"
	postTest(t, api, q, 400)
	rel := visualRequest{Action: "related", Rev: 1, Src: a.Images[0], Work: a.ID}
	body = postTest(t, api, rel, 200)
	if strings.Contains(body, a.ID) || !strings.Contains(body, b.Images[1]) {
		t.Fatal(body)
	}
	rel.Rev = 0
	postTest(t, visualTestAPI(2), rel, 404)
	rel.Rev = 1
	pairs := visualRequest{Action: "pairs", Rev: 1, Threshold: 94}
	body = postTest(t, api, pairs, 200)
	if json.Unmarshal([]byte(body), &result) != nil || len(result.Pairs) != 1 || result.Pairs[0].Score < 94 {
		t.Fatal(body)
	}
	pairs.Threshold = 20
	postTest(t, api, pairs, 400)
	// An archived secondary photo and deleted work must not remain searchable.
	b.Images = b.Images[:1]
	saveTest(t, 1, change{Rev: 1, Rows: []work{b}}, 200)
	postTest(t, api, rel, 409)
	rel.Rev = 2
	body = postTest(t, api, rel, 200)
	if strings.Contains(body, i2) || !strings.Contains(body, i3) {
		t.Fatal(body)
	}
	saveTest(t, 1, change{Rev: 2, Remove: []string{a.ID}}, 200)
	rel.Rev = 3
	postTest(t, api, rel, 404)
	saveTest(t, 1, change{Rev: 3, Purge: a.ID}, 200)
	countTest(t, "visual_v1", 1, 2)
	r := httptest.NewRequest("POST", "/api/visual", nil)
	r.Header.Set("X-Prompt", "1")
	w := httptest.NewRecorder()
	serve(w, r)
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
}
func TestVisualPaginationAndFlatCollection(t *testing.T) {
	a := archiveSetup(t)
	a.Images = nil
	photo := visualPhoto(t, 80, 75, false)
	var works []work
	for i := 0; i < visualPage+2; i++ {
		id := fmt.Sprintf("%032x", i+1)
		if _, e := db.Exec(`INSERT INTO media VALUES(1,?,'image/jpeg',x'',?,0)`, id, photo); e != nil {
			t.Fatal(e)
		}
		v := a
		v.Images = []string{"/media/" + id}
		v.ID = fmt.Sprintf("ff123456-1234-1234-1234-%012x", i)
		works = append(works, v)
	}
	saveTest(t, 1, change{Rows: works}, 200)
	for _, want := range []int{visualPage, 2, 0} {
		if n, e := indexVisual(context.Background(), 1); e != nil || n != want {
			t.Fatal(n, e)
		}
	}
	all, skipped, e := visualLibrary(context.Background(), user{ID: 1})
	if e != nil || len(all) != len(works) || skipped != 0 {
		t.Fatal(e, skipped)
	}
	pairs, more := visualPairs(context.Background(), all, 99)
	if !more || len(pairs) != 60 {
		t.Fatal(len(pairs), more)
	}
}
func TestPrivateMarkingAndRename(t *testing.T) {
	v := archiveSetup(t)
	saveTest(t, 1, change{Rows: []work{v}}, 200)
	if _, e := db.Exec(`INSERT INTO shares(owner,work,token,expires,include_prompt) VALUES(1,?,x'01',9999999999,0)`, v.ID); e != nil {
		t.Fatal(e)
	}
	for _, invalid := range []work{{Rating: -1}, {Rating: 6}, {Color: "red"}, {ColorName: "bad"}, {Color: "#FFFFFF", ColorName: strings.Repeat("a", 25)}} {
		w := v
		w.Rating = invalid.Rating
		w.Color = invalid.Color
		w.ColorName = invalid.ColorName
		saveTest(t, 1, change{Rev: 1, Rows: []work{w}}, 400)
	}
	v.Rating = 5
	v.Color = "#ffc080"
	v.ColorName = "客户备选"
	saveTest(t, 1, change{Rev: 1, Rows: []work{v}}, 200)
	countTest(t, "shares", 1, 1)
	countTest(t, "versions", 1, 0)
	v.Name = "风景 001"
	saveTest(t, 1, change{Rev: 2, Rows: []work{v}}, 200)
	countTest(t, "versions", 1, 1)
	countTest(t, "shares", 1, 0)
	var doc string
	if e := db.QueryRow(`SELECT doc FROM works WHERE owner=1`).Scan(&doc); e != nil || !strings.Contains(doc, v.ColorName) || !strings.Contains(doc, `"rating":5`) {
		t.Fatal(e, doc)
	}
}
