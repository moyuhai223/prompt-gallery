package main

import (
	"database/sql"
	"fmt"
	"net/http"
)

// A generated image can belong to a work whose ID is not the job's UUID.
// Staging an upload alone never counts as an import. Follow live media links
// so editing, merging, trash, restore and purge require no flag maintenance.
const resultSchema = `
CREATE TABLE IF NOT EXISTS draw_copies(
 owner INTEGER NOT NULL, work TEXT NOT NULL, attempt INTEGER NOT NULL, image TEXT NOT NULL,
 PRIMARY KEY(owner,work,attempt,image));
CREATE UNIQUE INDEX IF NOT EXISTS draw_copy_image ON draw_copies(owner,image);
CREATE TRIGGER IF NOT EXISTS release_draw_copies AFTER DELETE ON draw_jobs
 BEGIN DELETE FROM draw_copies WHERE owner=OLD.owner AND work=OLD.work; END;
CREATE TRIGGER IF NOT EXISTS release_media_copy AFTER DELETE ON media
 BEGIN DELETE FROM draw_copies WHERE owner=OLD.owner AND image=OLD.id; END;`

// The UUID checks also recognize pre-gallery imports, which have no copy row.
const resultLinks = ` FROM draw_copies c JOIN links l ON l.owner=c.owner AND l.image=c.image `
const sameResult = ` WHERE c.owner=j.owner AND c.work=j.work AND c.attempt=j.attempt)`
const resultInLibrary = `(EXISTS(SELECT 1 FROM works WHERE owner=j.owner AND id=j.work) OR EXISTS(SELECT 1` + resultLinks + `JOIN works w ON w.owner=l.owner AND w.id=l.work` + sameResult + `)`
const resultInTrash = `(EXISTS(SELECT 1 FROM trash WHERE owner=j.owner AND work=j.work) OR EXISTS(SELECT 1` + resultLinks + `JOIN trash t ON t.owner=l.owner AND t.work=l.work` + sameResult + `)`
const importableResult = `j.state='done' AND length(j.output) BETWEEN 1 AND 31457280 AND NOT ` + resultInLibrary + ` AND NOT ` + resultInTrash

type resultSource struct {
	Work    string
	Attempt int
	URL     string
}

// Called inside the revision-locked save transaction. A concurrent cleanup,
// import, or stale/mismatched upload must not produce a partial collection.
func currentResults(tx *sql.Tx, owner int64, c change) bool {
	if len(c.FromJobs) < 1 || len(c.FromJobs) > 20 || len(c.Rows) < 1 || len(c.Rows) > len(c.FromJobs) || len(c.Remove) > 0 || c.Purge != "" || c.Restore != "" {
		return false
	}
	used := map[string]bool{}
	links := map[string]int{}
	for i, row := range c.Rows {
		if len(row.Images) > 20 {
			return false
		}
		for _, url := range row.Images {
			if _, ok := links[url]; ok {
				// Existing works can contain repeated media. Only a new
				// result's staged URL must belong to exactly one slot.
				links[url] = -1
			} else {
				links[url] = i
			}
		}
	}
	matched := map[int]bool{}
	for _, s := range c.FromJobs {
		row, ok := links[s.URL]
		if !ok || row < 0 || !imageURL.MatchString(s.URL) || !validID.MatchString(s.Work) || s.Attempt < 1 || used[s.Work] {
			return false
		}
		used[s.Work] = true
		matched[row] = true
		var one int
		if tx.QueryRow(`SELECT 1 FROM draw_jobs j JOIN draw_copies c ON c.owner=j.owner AND c.work=j.work AND c.attempt=j.attempt
    WHERE j.owner=? AND j.work=? AND j.attempt=? AND c.image=? AND `+importableResult, owner, s.Work, s.Attempt, s.URL[7:]).Scan(&one) != nil {
			return false
		}
	}
	return len(matched) == len(c.Rows)
}

// Limit source reads as well as decoding. Do not compete for the upload slot.
var previewSlot = make(chan struct{}, 1)

func resultPreview(w http.ResponseWriter, r *http.Request, owner int64, key string) {
	select {
	case previewSlot <- struct{}{}:
		defer func() { <-previewSlot }()
	case <-r.Context().Done():
		return
	}
	var raw []byte
	if !validID.MatchString(key) || db.QueryRowContext(r.Context(), `SELECT output FROM draw_jobs WHERE owner=? AND work=? AND state='done' AND length(output) BETWEEN 1 AND 31457280`, owner, key).Scan(&raw) != nil {
		fail(w, 404, "结果不存在或已清理")
		return
	}
	cfg, _, thumb := makeThumb(w, raw, 420)
	if thumb == nil {
		return
	}
	w.Header().Set("X-Original-Size", fmt.Sprintf("%dx%d", cfg.Width, cfg.Height))
	w.Header().Set("Content-Type", "image/jpeg")
	w.Write(thumb)
}
