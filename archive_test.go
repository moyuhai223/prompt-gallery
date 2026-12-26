package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

const recordID = "11223344-1234-1234-1234-123456789abc"
const otherID = "11223344-1234-1234-1234-123456789def"
const imgID = "0123456789abcdef0123456789abcdef"

func archiveSetup(t *testing.T) work {
	t.Helper()
	if err := setup(filepath.Join(t.TempDir(), "gallery.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for i := 1; i <= 2; i++ {
		if _, err := db.Exec(`INSERT INTO users(id,name,salt,hash) VALUES(?,?,x'00',x'00')`, i, fmt.Sprint(i)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO media VALUES(?,?,'image/png',x'00',x'00',0)`, i, imgID); err != nil {
			t.Fatal(err)
		}
	}
	return work{ID: recordID, Cat: "自然", Name: "初稿", Prompt: "海岸", Images: []string{"/media/" + imgID}}
}
func saveTest(t *testing.T, owner int64, c change, want int) {
	t.Helper()
	data, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	res := httptest.NewRecorder()
	save(res, httptest.NewRequest("POST", "/api/save", bytes.NewReader(data)), user{ID: owner})
	if res.Code != want {
		t.Fatalf("save: got %d: %s; want %d", res.Code, res.Body.String(), want)
	}
}
func countTest(t *testing.T, table string, owner int, want int) {
	t.Helper()
	var n int
	if err := db.QueryRow("SELECT count(*) FROM "+table+" WHERE owner=?", owner).Scan(&n); err != nil || n != want {
		t.Fatalf("%s owner %d: got %d want %d (err: %v)", table, owner, n, want, err)
	}
}
func TestVersionRetentionAndIsolation(t *testing.T) {
	v := archiveSetup(t)
	for i := 0; i <= 24; i++ {
		v.Prompt = fmt.Sprint(i)
		saveTest(t, 1, change{Rev: int64(i), Rows: []work{v}}, 200)
	}
	countTest(t, "versions", 1, 20)
	countTest(t, "links", 1, 21)
	v.Star = true
	saveTest(t, 1, change{Rev: 25, Rows: []work{v}}, 200)
	for _, o := range []int64{1, 2} {
		res := httptest.NewRecorder()
		history(res, httptest.NewRequest("GET", "/api/history?id="+recordID, nil), user{ID: o})
		var vs []struct {
			Doc work `json:"doc"`
		}
		if err := json.Unmarshal(res.Body.Bytes(), &vs); err != nil {
			t.Fatal(err)
		}
		if o == 2 && len(vs) != 0 {
			t.Fatal("history exposed across owners")
		}
		if o == 1 && (len(vs) != 20 || vs[0].Doc.Prompt != "23" || vs[19].Doc.Prompt != "4") {
			t.Fatal("incorrect history order or favorite-only revision")
		}
	}
	v.Images = []string{"/media/not-valid"}
	saveTest(t, 1, change{Rev: 26, Rows: []work{v}}, 400)
	countTest(t, "versions", 1, 20)
	countTest(t, "links", 1, 21)
	saveTest(t, 1, change{Rev: 26, Remove: []string{v.ID}}, 200)
	saveTest(t, 2, change{Restore: v.ID}, 409)
	saveTest(t, 2, change{Purge: v.ID}, 409)
	saveTest(t, 1, change{Rev: 26, Purge: v.ID}, 409)
	countTest(t, "trash", 1, 1)
	if err := expireTrash(time.Now().Add(29 * 24 * time.Hour)); err != nil {
		t.Fatal(err)
	}
	countTest(t, "trash", 1, 1)
	if err := expireTrash(time.Now().Add(31 * 24 * time.Hour)); err != nil {
		t.Fatal(err)
	}
	countTest(t, "trash", 1, 0)
	countTest(t, "links", 1, 0)
	countTest(t, "versions", 1, 0)
}
func TestRestoreAndPurgeSharedImage(t *testing.T) {
	v := archiveSetup(t)
	v.Cat = "已移除的分类"
	v.Star = true
	v2 := v
	v2.ID = otherID
	saveTest(t, 1, change{Rows: []work{v, v2}}, 200)
	v.Prompt = "二稿"
	saveTest(t, 1, change{Rev: 1, Rows: []work{v}}, 200)
	saveTest(t, 1, change{Rev: 2, Remove: []string{v.ID}}, 200)
	saveTest(t, 1, change{Rev: 3, Rows: []work{v}}, 409)
	saveTest(t, 1, change{Rev: 3, Restore: v.ID}, 200)
	var doc string
	var got work
	if err := db.QueryRow(`SELECT doc FROM works WHERE owner=1 AND id=?`, v.ID).Scan(&doc); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(doc), &got); err != nil || got.Cat != "其他" || !got.Star {
		t.Fatal("restore failed", err)
	}
	saveTest(t, 1, change{Rev: 4, Remove: []string{v.ID}}, 200)
	saveTest(t, 1, change{Rev: 5, Purge: v.ID}, 200)
	countTest(t, "media", 1, 1)
	countTest(t, "links", 1, 1)
	countTest(t, "versions", 1, 0)
	saveTest(t, 1, change{Rev: 6, Remove: []string{v2.ID}}, 200)
	saveTest(t, 1, change{Rev: 7, Purge: v2.ID}, 200)
	countTest(t, "media", 1, 0)
	countTest(t, "media", 2, 1)
}
