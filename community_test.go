package main

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func communityFixture(t *testing.T) work {
	v := archiveSetup(t)
	v.Memo = "secret-note"
	v.Negative = "hidden-negative"
	v.Prompt = "hidden-prompt"
	v.Engine = "Studio"
	v.Tags = "never-public"
	saveTest(t, 1, change{Rows: []work{v}}, 200)
	_, e := db.Exec(`UPDATE users SET name='login-private' WHERE id=1;UPDATE users SET admin=1 WHERE id=2;UPDATE media SET original=x'010203',thumb=x'040506' WHERE owner=1`)
	if e != nil {
		t.Fatal(e)
	}
	return v
}
func own(t *testing.T, c changeCommunity, want int) string {
	t.Helper()
	return postTest(t, func(w http.ResponseWriter, r *http.Request) { community(w, r, user{ID: 1}) }, c, want)
}
func adminReview(t *testing.T, id, action string, want int) {
	t.Helper()
	postTest(t, func(w http.ResponseWriter, r *http.Request) { moderate(w, r, user{ID: 2, Admin: true}) }, map[string]any{"action": action, "id": id, "reason": "moderator note"}, want)
}
func getPublic(t *testing.T, path string, want int) string {
	t.Helper()
	rec := httptest.NewRecorder()
	serve(rec, httptest.NewRequest("GET", path, nil))
	if rec.Code != want {
		t.Fatalf("%s: %d want %d: %.100s", path, rec.Code, want, rec.Body.String())
	}
	return rec.Body.String()
}
func postID(t *testing.T) string {
	t.Helper()
	var id string
	if e := db.QueryRow(`SELECT id FROM showcase WHERE owner=1 AND work=?`, recordID).Scan(&id); e != nil {
		t.Fatal(e)
	}
	return id
}
func TestShowcaseIsolationAndRevocation(t *testing.T) {
	v := communityFixture(t)
	own(t, changeCommunity{Action: "submit", Work: recordID, WorkRev: 0}, 409)
	own(t, changeCommunity{Action: "submit", Work: recordID, WorkRev: 1}, 200)
	id := postID(t)
	page := "/api/explore?post=" + id
	thumb := "/api/preview?post=" + id + "&i=0"
	getPublic(t, page, 404)
	getPublic(t, thumb, 404)
	getPublic(t, "/api/admin/preview?post="+id+"&i=0", 401)
	getPublic(t, "/api/community", 401)
	adminReview(t, id, "approve", 200)
	adminReview(t, id, "approve", 409)
	b := getPublic(t, page, 200)
	for _, s := range []string{recordID, imgID, v.Memo, v.Negative, v.Prompt, v.Tags, "login-private", "/media/"} {
		if strings.Contains(b, s) {
			t.Fatal("private field leaked", s)
		}
	}
	if getPublic(t, thumb, 200) != "\x04\x05\x06" {
		t.Fatal("not a thumbnail")
	}
	getPublic(t, "/media/"+imgID, 401)
	getPublic(t, thumb+"1", 404)
	v.Star = true
	saveTest(t, 1, change{Rev: 1, Rows: []work{v}}, 200)
	getPublic(t, page, 200)
	v.Prompt = "second-private-text"
	saveTest(t, 1, change{Rev: 2, Rows: []work{v}}, 200)
	getPublic(t, page, 404)
	getPublic(t, thumb, 404)
	own(t, changeCommunity{Action: "submit", Work: recordID, WorkRev: 3, Rev: 1, Prompt: true}, 200)
	id = postID(t)
	adminReview(t, id, "approve", 200)
	if !strings.Contains(getPublic(t, "/api/explore", 200), v.Prompt) {
		t.Fatal("missing opt-in")
	}
	own(t, changeCommunity{Action: "withdraw", ID: id, Rev: 2, WorkRev: 3}, 200)
	getPublic(t, "/api/explore?post="+id, 404)
	own(t, changeCommunity{Action: "submit", Work: recordID, Rev: 3, WorkRev: 3}, 200)
	id = postID(t)
	adminReview(t, id, "approve", 200)
	if _, e := db.Exec("UPDATE users SET disabled=1 WHERE id=1; UPDATE users SET disabled=0 WHERE id=1"); e != nil {
		t.Fatal(e)
	}
	getPublic(t, "/api/explore?post="+id, 404)
}
func TestAlbumPinsModerationAndBackup(t *testing.T) {
	v := communityFixture(t)
	v.ID = otherID
	v.Name = "private second"
	saveTest(t, 1, change{Rev: 1, Rows: []work{v}}, 200)
	own(t, changeCommunity{Action: "album", Title: "Collection", Works: []string{otherID, recordID}, WorkRev: 2}, 200)
	var albumID, token string
	db.QueryRow("SELECT id FROM albums").Scan(&albumID)
	own(t, changeCommunity{Action: "shareAlbum", ID: albumID, Rev: 1, WorkRev: 2}, 409)
	own(t, changeCommunity{Action: "submit", Work: recordID, Rev: 1, WorkRev: 2}, 200)
	id := postID(t)
	adminReview(t, id, "approve", 200)
	own(t, changeCommunity{Action: "shareAlbum", ID: albumID, Rev: 2, WorkRev: 2}, 200)
	db.QueryRow("SELECT token FROM albums").Scan(&token)
	if !publicID.MatchString(token) {
		t.Fatal("album token")
	}
	link := "/api/explore?album=" + token
	own(t, changeCommunity{Action: "submit", Work: otherID, Rev: 3, WorkRev: 2}, 200)
	var second string
	db.QueryRow("SELECT id FROM showcase WHERE work=?", otherID).Scan(&second)
	adminReview(t, second, "approve", 200)
	if b := getPublic(t, link, 200); strings.Contains(b, second) || !strings.Contains(b, id) {
		t.Fatal("link expanded")
	}
	member := func(w http.ResponseWriter, r *http.Request) { social(w, r, user{ID: 2}) }
	for _, action := range []string{"like", "like", "save", "report"} {
		postTest(t, member, map[string]any{"action": action, "on": true, "id": id, "reason": "test report"}, 200)
	}
	if b := getPublic(t, "/api/explore?post="+id, 200); strings.Contains(b, "test report") || !strings.Contains(b, `"likes":1`) {
		t.Fatal(b)
	}
	getPublic(t, "/api/explore?saved=1", 403)
	w := httptest.NewRecorder()
	explore(w, httptest.NewRequest("GET", "/api/admin/review?scope=reported", nil), user{ID: 2, Admin: true}, true)
	if !strings.Contains(w.Body.String(), "test report") {
		t.Fatal(w.Body.String())
	}
	file := filepath.Join(t.TempDir(), "snapshot.db")
	if e := writeSnapshot(file); e != nil {
		t.Fatal(e)
	}
	d, e := sql.Open("sqlite", filepath.ToSlash(file))
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	var n int
	if e = d.QueryRow(`SELECT (SELECT count(*) FROM showcase)+(SELECT count(*) FROM reports)+(SELECT count(token) FROM albums)+(SELECT count(*) FROM reactions)`).Scan(&n); e != nil || n != 0 {
		t.Fatal("snapshot published state", n, e)
	}
	adminReview(t, id, "remove", 200)
	getPublic(t, link, 404)
	getPublic(t, "/api/preview?post="+id+"&i=0", 404)
	adminReview(t, id, "approve", 409)
	postTest(t, member, map[string]any{"action": "like", "id": id}, 404)
	saveTest(t, 1, change{Rev: 2, Remove: []string{otherID}}, 200)
	getPublic(t, "/api/explore?post="+second, 404)
}
func TestOriginalArchiveIsPrivate(t *testing.T) {
	communityFixture(t)
	req := func(owner int64, rev int, ids []string, want int) string {
		return postTest(t, func(w http.ResponseWriter, r *http.Request) { downloadZIP(w, r, user{ID: owner}) }, map[string]any{"ids": ids, "rev": rev}, want)
	}
	req(2, 0, []string{recordID}, 404)
	req(1, 1, []string{recordID, recordID}, 404)
	req(1, 0, []string{recordID}, 409)
	raw := []byte(req(1, 1, []string{recordID}, 200))
	z, e := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if e != nil || len(z.File) != 1 {
		t.Fatal(e)
	}
	f, e := z.File[0].Open()
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	b, e := io.ReadAll(f)
	if e != nil || !bytes.Equal(b, []byte{1, 2, 3}) {
		t.Fatal("wrong original")
	}
	var obj map[string]any
	if json.Unmarshal([]byte(getPublic(t, "/api/explore", 200)), &obj) != nil || len(obj["posts"].([]any)) != 0 {
		t.Fatal("new items public by default")
	}
}

func TestProfileChangeRequiresFreshReview(t *testing.T) {
	communityFixture(t)
	own(t, changeCommunity{Action: "submit", Work: recordID, WorkRev: 1}, 200)
	old := postID(t)
	adminReview(t, old, "approve", 200)
	link := "/api/explore?post=" + old
	own(t, changeCommunity{Action: "profile", Nick: "new public name", WorkRev: 1, Rev: 0}, 409)
	if strings.Contains(getPublic(t, link, 200), "new public name") {
		t.Fatal("stale update changed the public profile")
	}
	own(t, changeCommunity{Action: "profile", Nick: "new public name", Bio: "new profile", WorkRev: 1, Rev: 1}, 200)
	getPublic(t, link, 404)
	getPublic(t, "/api/preview?post="+old+"&i=0", 404)
	own(t, changeCommunity{Action: "submit", Work: recordID, WorkRev: 1, Rev: 2}, 200)
	fresh := postID(t)
	if fresh == old {
		t.Fatal("old link was reused")
	}
	getPublic(t, "/api/explore?post="+fresh, 404)
	adminReview(t, fresh, "approve", 200)
	if b := getPublic(t, "/api/explore?post="+fresh, 200); !strings.Contains(b, "new public name") || !strings.Contains(b, "new profile") || strings.Contains(b, "login-private") {
		t.Fatal("wrong public profile")
	}
	getPublic(t, link, 404)
}
