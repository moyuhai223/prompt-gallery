package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// This is the same single save used by the merge dialog (one edited work plus
// optional removals). Failures must undo the earlier discards and their triggers.
func mergeFixture(t *testing.T) (work, work) {
	t.Helper()
	primary := archiveSetup(t)
	secondary := primary
	secondary.ID, secondary.Name, secondary.Prompt = otherID, "夜景", "星空"
	secondImage := strings.Repeat("b", 32)
	secondary.Images = []string{"/media/" + secondImage}
	scratchExec(t, `INSERT INTO media VALUES(1,?,'image/png',x'01',x'02',0)`, secondImage)
	saveTest(t, 1, change{Rows: []work{primary, secondary}}, 200)
	saveTest(t, 2, change{Rows: []work{primary}}, 200)
	scratchExec(t, `INSERT INTO albums(id,owner,title) VALUES('set',1,'my album')`)
	for i, r := range []work{primary, secondary} {
		scratchExec(t, `INSERT INTO shares(owner,work,token,expires,include_prompt) VALUES(1,?,randomblob(32),1234567890,0)`, r.ID)
		scratchExec(t, `INSERT INTO showcase(id,owner,work,state,title,model,body,images,posted) VALUES(?,1,?,'approved','work','','','[]',1)`, r.ID, r.ID)
		scratchExec(t, `INSERT INTO album_works VALUES('set',?,?,?)`, r.ID, i, r.ID)
	}
	primary.Images = append(primary.Images, secondary.Images...)
	primary.Memo = secondary.Prompt
	return primary, secondary
}

func TestMergeWorkArchiveAndPrivacy(t *testing.T) {
	main, other := mergeFixture(t)
	request := change{Rev: 1, Rows: []work{main}, Remove: []string{other.ID}}
	saveTest(t, 1, request, 200)
	saveTest(t, 1, request, 409)
	for table, want := range map[string]int{"works": 1, "versions": 1, "trash": 1, "shares": 0, "showcase": 0, "media": 2} {
		countTest(t, table, 1, want)
	}
	scratchNumber(t, `SELECT count(*) FROM album_works WHERE pin IS NULL`, 1)
	scratchNumber(t, `SELECT rev FROM users WHERE id=1`, 2)
	scratchNumber(t, `SELECT json_array_length(doc,'$.images') FROM versions WHERE owner=1`, 1)
	countTest(t, "works", 2, 1)
	countTest(t, "trash", 2, 0)
	saveTest(t, 1, change{Rev: 2, Purge: other.ID}, 200)
	countTest(t, "media", 1, 2)
	scratchNumber(t, `SELECT count(*) FROM links WHERE owner=1 AND work NOT LIKE 'version:%'`, 2)
	var doc string
	var saved work
	if err := db.QueryRow(`SELECT doc FROM works WHERE owner=1`).Scan(&doc); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(doc), &saved); err != nil || saved.ID != main.ID || len(saved.Images) != 2 || saved.Images[1] != other.Images[0] || saved.Prompt != main.Prompt || saved.Memo != other.Prompt {
		t.Fatal("bad merge", err)
	}
}

func TestMergeWorkRetainSources(t *testing.T) {
	main, _ := mergeFixture(t)
	saveTest(t, 1, change{Rev: 1, Rows: []work{main}}, 200)
	for table, want := range map[string]int{"works": 2, "trash": 0, "versions": 1, "shares": 1, "showcase": 1, "media": 2} {
		countTest(t, table, 1, want)
	}
	scratchNumber(t, `SELECT count(*) FROM album_works WHERE pin IS NOT NULL`, 1)
}

func TestMergeWorkAtomicRejection(t *testing.T) {
	main, other := mergeFixture(t)
	for _, tc := range []struct {
		request change
		code    int
	}{
		{change{Rev: 0, Rows: []work{main}, Remove: []string{other.ID}}, 409},
		{change{Rev: 1, Rows: []work{main}, Remove: []string{other.ID, main.ID}}, 400},
		{change{Rev: 1, Rows: []work{main}, Remove: []string{other.ID, other.ID}}, 409},
	} {
		saveTest(t, 1, tc.request, tc.code)
	}
	// An image owned only by another user fails after versioning and revocation.
	alien := strings.Repeat("c", 32)
	scratchExec(t, `INSERT INTO media VALUES(2,?,'image/png',x'01',x'02',0)`, alien)
	for _, images := range [][]string{{main.Images[0], "/media/" + alien}, make([]string, 21)} {
		bad := main
		bad.Images = images
		saveTest(t, 1, change{Rev: 1, Rows: []work{bad}, Remove: []string{other.ID}}, 400)
	}
	saveTest(t, 2, change{Rev: 1, Rows: []work{main}, Remove: []string{other.ID}}, 409)
	for table, want := range map[string]int{"works": 2, "versions": 0, "trash": 0, "shares": 2, "showcase": 2, "links": 2} {
		countTest(t, table, 1, want)
	}
	scratchNumber(t, `SELECT count(*) FROM album_works WHERE pin IS NOT NULL`, 2)
	scratchNumber(t, `SELECT count(*) FROM users WHERE rev=1`, 2)
}
