package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"time"
)

// The original works table stays unchanged. Archive rows and their image links
// are written in the same transaction as the user's revision check.
const archiveSchema = `
CREATE TABLE IF NOT EXISTS versions(
 seq INTEGER PRIMARY KEY AUTOINCREMENT, owner INTEGER NOT NULL, work TEXT NOT NULL,
 doc TEXT NOT NULL, archived INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS versions_for_work ON versions(owner,work,seq DESC);
CREATE TABLE IF NOT EXISTS trash(
 owner INTEGER NOT NULL, work TEXT NOT NULL, doc TEXT NOT NULL, deleted INTEGER NOT NULL,
 PRIMARY KEY(owner,work));
CREATE INDEX IF NOT EXISTS trash_age ON trash(deleted);
CREATE TRIGGER IF NOT EXISTS drop_version_links AFTER DELETE ON versions BEGIN
 DELETE FROM links WHERE owner=OLD.owner AND work='version:' || OLD.seq;
END;`
const retention = 30 * 24 * time.Hour

func saveVersion(tx *sql.Tx, owner int64, next work) error {
	var doc string
	err := tx.QueryRow(`SELECT doc FROM works WHERE owner=? AND id=?`, owner, next.ID).Scan(&doc)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var old work
	if err = json.Unmarshal([]byte(doc), &old); err != nil {
		return err
	}
	// Private organization changes must not create a version or revoke a share.
	old.Rating, old.Color, old.ColorName = next.Rating, next.Color, next.ColorName
	old.Star, old.Time, old.Updated = next.Star, next.Time, next.Updated
	if reflect.DeepEqual(old, next) {
		return nil
	}
	// Revoke before persisting a new creative version, even if its ID stays the same.
	if _, err = tx.Exec("DELETE FROM shares WHERE owner=? AND work=?", owner, next.ID); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM showcase WHERE owner=? AND work=?", owner, next.ID); err != nil {
		return err
	}
	var seq int64
	err = tx.QueryRow(`INSERT INTO versions(owner,work,doc,archived) VALUES(?,?,?,?) RETURNING seq`, owner, next.ID, doc, time.Now().UnixMilli()).Scan(&seq)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO links SELECT owner,'version:' || ?,image FROM links WHERE owner=? AND work=?`, seq, owner, next.ID); err != nil {
		return err
	}
	_, err = tx.Exec(`DELETE FROM versions WHERE seq IN (SELECT seq FROM versions WHERE owner=? AND work=? ORDER BY seq DESC LIMIT -1 OFFSET 20)`, owner, next.ID)
	return err
}

type snapshot struct {
	Doc      json.RawMessage `json:"doc"`
	Archived int64           `json:"archived"`
}

func history(w http.ResponseWriter, r *http.Request, u user) {
	id := r.URL.Query().Get("id")
	if !validID.MatchString(id) {
		fail(w, 400, "作品编号无效")
		return
	}
	rows, err := db.Query(`SELECT v.doc,v.archived FROM versions v JOIN works w ON w.owner=v.owner AND w.id=v.work WHERE v.owner=? AND v.work=? ORDER BY v.seq DESC LIMIT 20`, u.ID, id)
	if err != nil {
		fail(w, 500, "无法读取版本")
		return
	}
	defer rows.Close()
	result := []snapshot{}
	for rows.Next() {
		var doc string
		var stamp int64
		if rows.Scan(&doc, &stamp) != nil {
			fail(w, 500, "版本读取失败")
			return
		}
		result = append(result, snapshot{json.RawMessage(doc), stamp})
	}
	if rows.Err() != nil {
		fail(w, 500, "版本读取失败")
		return
	}
	rows.Close()
	reply(w, result)
}

type discarded struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Cover   string `json:"cover"`
	Expires int64  `json:"expires"`
}

func trashList(tx *sql.Tx, owner int64) ([]discarded, error) {
	rows, err := tx.Query(`SELECT work,json_extract(doc,'$.name'),json_extract(doc,'$.images[0]'),deleted FROM trash WHERE owner=? AND deleted>? ORDER BY deleted DESC`, owner, time.Now().Add(-retention).UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []discarded{}
	for rows.Next() {
		var v discarded
		if err = rows.Scan(&v.ID, &v.Name, &v.Cover, &v.Expires); err != nil {
			return nil, err
		}
		v.Expires += retention.Milliseconds()
		out = append(out, v)
	}
	return out, rows.Err()
}
func discard(tx *sql.Tx, owner int64, id string) error {
	res, err := tx.Exec(`INSERT INTO trash SELECT owner,id,doc,? FROM works WHERE owner=? AND id=?`, time.Now().UnixMilli(), owner, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return sql.ErrNoRows
	}
	_, err = tx.Exec(`DELETE FROM works WHERE owner=? AND id=?`, owner, id)
	return err
}
func recoverWork(tx *sql.Tx, owner int64, id string) error {
	// A custom category may have been removed while the work was in the bin.
	res, err := tx.Exec(`INSERT INTO works SELECT t.owner,t.work,CASE WHEN json_extract(t.doc,'$.cat') IN ('自然','人像','建筑','静物','艺术','其他') OR EXISTS(SELECT 1 FROM json_each(u.prefs,'$.custom') WHERE value=json_extract(t.doc,'$.cat')) THEN t.doc ELSE json_set(t.doc,'$.cat','其他') END FROM trash t JOIN users u ON u.id=t.owner WHERE t.owner=? AND t.work=? AND t.deleted>?`, owner, id, time.Now().Add(-retention).UnixMilli())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return sql.ErrNoRows
	}
	_, err = tx.Exec(`DELETE FROM trash WHERE owner=? AND work=?`, owner, id)
	return err
}
func purgeWork(tx *sql.Tx, owner int64, id string) error {
	res, err := tx.Exec(`DELETE FROM trash WHERE owner=? AND work=?`, owner, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return sql.ErrNoRows
	}
	// Revoke access to unshared originals immediately, including archived versions.
	_, err = tx.Exec(`DELETE FROM media WHERE owner=? AND id IN (
 SELECT image FROM links WHERE owner=? AND (work=? OR work IN (SELECT 'version:'||seq FROM versions WHERE owner=? AND work=?))
 EXCEPT SELECT image FROM links WHERE owner=? AND work<>? AND work NOT IN (SELECT 'version:'||seq FROM versions WHERE owner=? AND work=?))`, owner, owner, id, owner, id, owner, id, owner, id)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(`DELETE FROM versions WHERE owner=? AND work=?`, owner, id); err != nil {
		return err
	}
	_, err = tx.Exec(`DELETE FROM links WHERE owner=? AND work=?`, owner, id)
	return err
}
func expireTrash(now time.Time) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	cutoff := now.Add(-retention).UnixMilli()
	for _, query := range []string{
		`DELETE FROM links WHERE (owner,work) IN (SELECT owner,work FROM trash WHERE deleted<=?)`,
		`DELETE FROM versions WHERE (owner,work) IN (SELECT owner,work FROM trash WHERE deleted<=?)`,
		`DELETE FROM trash WHERE deleted<=?`,
	} {
		if _, err = tx.Exec(query, cutoff); err != nil {
			return err
		}
	}
	return tx.Commit()
}
