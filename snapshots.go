package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

// Materialize private originals into a portable SQLite snapshot. No credentials,
// active sessions, pending cloud deletions or public links survive restoration.
func writeSnapshot(path string) (err error) {
	if _, e := os.Lstat(path); !os.IsNotExist(e) {
		return errors.New("destination exists or unavailable")
	}
	tmp, e := os.CreateTemp(filepath.Dir(path), ".snapshot-*")
	if e != nil {
		return e
	}
	stage := tmp.Name()
	defer os.Remove(stage)
	if e = tmp.Close(); e != nil {
		return e
	}
	if _, e = db.Exec(`VACUUM INTO ?`, filepath.ToSlash(stage)); e != nil {
		return e
	}
	snap, e := sql.Open("sqlite", filepath.ToSlash(stage))
	if e != nil {
		return e
	}
	defer snap.Close()
	if _, e = snap.Exec(`PRAGMA secure_delete=ON; DELETE FROM draw_jobs; DELETE FROM draw_batches; DELETE FROM sessions; DELETE FROM auth_recovery; DELETE FROM login_policy; DELETE FROM shares; DELETE FROM showcase; DELETE FROM reactions; DELETE FROM reports; UPDATE albums SET token=NULL; UPDATE album_works SET pin=NULL; DELETE FROM cloud_expired;` + clearAudit); e != nil {
		return e
	}
	for {
		var owner int64
		var id string
		e = snap.QueryRow(`SELECT owner,id FROM cloud_media LIMIT 1`).Scan(&owner, &id)
		if errors.Is(e, sql.ErrNoRows) {
			break
		}
		if e != nil {
			return e
		}
		b, e := fetchOriginal(context.Background(), snap, owner, id)
		if e != nil {
			return e
		}
		if _, e = snap.Exec(`UPDATE media SET original=? WHERE owner=? AND id=?`, b, owner, id); e != nil {
			return e
		}
		if _, e = snap.Exec(`DELETE FROM cloud_media WHERE owner=? AND id=?`, owner, id); e != nil {
			return e
		}
	}
	var missing int
	if snap.QueryRow(`SELECT count(*) FROM media WHERE length(original)=0`).Scan(&missing) != nil || missing != 0 {
		return errors.New("incomplete media snapshot")
	}
	if e = snap.Close(); e != nil {
		return e
	}
	if e = checkDB(stage); e != nil {
		return e
	}
	// Publish only after verification and without replacing a pre-existing file.
	return os.Link(stage, path)
}

type backupInfo struct {
	partial   bool
	Encrypted bool   `json:"encrypted"`
	SHA256    string `json:"sha256,omitempty"`
	WebDAV    string `json:"webdav,omitempty"`
	At        int64  `json:"at"`
	File      string `json:"file"`
	Bytes     int64  `json:"bytes"`
	Message   string `json:"message"`
	Running   bool   `json:"running"`
	Next      int64  `json:"next"`
}

var backupBusy atomic.Bool

const statusFile = "snapshot-status.json"

func backupStatus(c storageConfig) backupInfo {
	var v backupInfo
	if b, e := os.ReadFile(filepath.Join(privateDir, statusFile)); e == nil {
		_ = json.Unmarshal(b, &v)
	}
	v.Running = backupBusy.Load()
	v.Next = 0
	if c.Hours > 0 {
		v.Next = max(c.Since, v.At) + int64(c.Hours)*3600
	}
	return v
}

const autoPattern = `auto-\d{8}T\d{6}Z-[a-f0-9]{16}\.db(?:\.age)?`

var autoName = regexp.MustCompile(`^` + autoPattern + `$`)

func pruneSnapshots(dir, current string, keep int) {
	if keep < 1 || keep > 30 {
		return
	}
	files, e := os.ReadDir(dir)
	if e != nil {
		return
	}
	var names []string
	for _, f := range files {
		if f.Type().IsRegular() && autoName.MatchString(f.Name()) && f.Name() != current {
			names = append(names, f.Name())
		}
	}
	sort.Strings(names)
	for len(names) >= keep {
		if os.Remove(filepath.Join(dir, names[0])) != nil {
			log.Print("cannot prune automatic snapshot")
		}
		names = names[1:]
	}
}

// Hash the checked local snapshot once for both independent destinations.
func snapshotHash(path string, n int64) string {
	f, e := os.Open(path)
	if e != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	size, e := io.Copy(h, f)
	if e != nil || size != n {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}
func sendSnapshot(c storageConfig, path string, n int64, hash string) error {
	if hash == "" {
		return errStorage
	}
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	_, e = c.object(context.Background(), "PUT", "prompt/v1/backups/"+filepath.Base(path), f, n, hash)
	return e
}
func performBackup(c storageConfig) backupInfo {
	policyLock.RLock()
	defer policyLock.RUnlock()
	dir := filepath.Join(privateDir, "snapshots")
	v := backupInfo{Message: "备份失败，请检查存储空间及云端原图访问权限"}
	if os.MkdirAll(dir, 0700) != nil {
		return v
	}
	name := "auto-" + time.Now().UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(random(8)) + ".db"
	path, err := makeSnapshot(filepath.Join(dir, name))
	if err != nil {
		v.Message = "备份失败，请检查安全设置、存储空间及原图访问权限"
		return v
	}
	name = filepath.Base(path)
	v.Encrypted = strings.HasSuffix(name, ".age")
	f, e := os.Stat(path)
	if e != nil {
		return v
	}
	v.File = name
	v.Bytes = f.Size()
	v.Message = "本地快照已校验 · 未加密"
	if v.Encrypted {
		v.Message = "本地快照已校验 · 已加密"
	}
	pruneSnapshots(dir, name, c.Keep)
	dav := c.WebDAV != nil && c.WebDAV.Enabled
	if c.Remote || dav || v.Encrypted {
		v.SHA256 = snapshotHash(path, v.Bytes)
	}
	if c.Remote {
		if sendSnapshot(c, path, v.Bytes, v.SHA256) != nil {
			v.partial = true
			v.Message += "，S3/R2 远程上传失败，已保留本地副本"
		} else {
			v.Message += "，已上传 S3/R2 私有桶"
		}
	}
	if dav {
		v.WebDAV = c.WebDAV.send(path, v.Bytes, v.SHA256)
		if v.WebDAV != "verified" {
			v.partial = true
		}
		switch v.WebDAV {
		case "verified":
			v.Message += "，WebDAV 回读校验通过"
		case "unverified":
			v.Message += "，WebDAV 回读校验失败，请使用本地副本"
		default:
			v.Message += "，WebDAV 上传失败，已保留本地副本"
		}
	}
	return v
}
func launchBackup(manual bool, rev int) bool {
	if !backupBusy.CompareAndSwap(false, true) {
		return false
	}
	storageLock.RLock()
	c, e := readStorage()
	due := backupStatus(c).Next
	if e != nil || manual && c.Rev != rev || !manual && (due == 0 || time.Now().Unix() < due) {
		storageLock.RUnlock()
		backupBusy.Store(false)
		return false
	}
	go func() {
		defer backupBusy.Store(false)
		defer storageLock.RUnlock()
		v := performBackup(c)
		v.At = time.Now().Unix()
		event := "scheduled_backup"
		if manual {
			event = "manual_backup"
		}
		result := "ok"
		if v.File == "" {
			result = "failed"
		} else if v.partial {
			result = "partial"
		}
		if savePrivate(statusFile, v) != nil {
			if result == "ok" {
				result = "partial"
			}
			log.Print("backup status write failed")
		}
		writeAudit(db, 0, event, result)
		log.Print("snapshot: ", strings.TrimSpace(v.Message))
	}()
	return true
}
func startBackup(w http.ResponseWriter, r *http.Request) {
	var req struct{ Rev int }
	if !parse(w, r, &req, 256) {
		return
	}
	if !launchBackup(true, req.Rev) {
		fail(w, 409, "备份进行中或配置有变，请刷新检查")
		return
	}
	reply(w, true)
}
func backupLoop() {
	for {
		launchBackup(false, 0)
		time.Sleep(time.Minute)
	}
}
