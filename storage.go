package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/signer/v4"
)

// The media row and private thumbnail stay local. Empty original blobs have a
// separate locator. Purges enqueue deletion in the same SQLite transaction.
const cloudSchema = `CREATE TABLE IF NOT EXISTS cloud_media(owner INTEGER NOT NULL,id TEXT NOT NULL,bytes INTEGER NOT NULL,checksum TEXT NOT NULL,PRIMARY KEY(owner,id));
CREATE TABLE IF NOT EXISTS cloud_expired(id TEXT PRIMARY KEY,at INTEGER NOT NULL);
CREATE TRIGGER IF NOT EXISTS cloud_purge AFTER DELETE ON media BEGIN
 INSERT OR IGNORE INTO cloud_expired SELECT id,unixepoch() FROM cloud_media WHERE owner=old.owner AND id=old.id;
 DELETE FROM cloud_media WHERE owner=old.owner AND id=old.id;
END;`

var privateDir = "data"
var storageLock sync.RWMutex
var objectReaders = make(chan struct{}, 3)
var objectHTTP = &http.Client{Timeout: 10 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Transport: &http.Transport{DialContext: dialPublic, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 60 * time.Second, IdleConnTimeout: 30 * time.Second, MaxResponseHeaderBytes: 32768, DisableCompression: true}}
var bucketRE = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
var regionRE = regexp.MustCompile(`^[a-z0-9-]{1,48}$`)
var keyRE = regexp.MustCompile(`^prompt/v1/(media/[0-9a-f]{32}|check/[0-9a-f]{32}|backups/` + autoPattern + `)$`)
var errStorage = errors.New("object storage unavailable")

type storageConfig struct {
	WebDAV    *webDAVConfig `json:"webdav,omitempty"`
	Endpoint  string        `json:"endpoint"`
	Region    string        `json:"region"`
	Bucket    string        `json:"bucket"`
	Access    string        `json:"access"`
	Secret    string        `json:"secret,omitempty"`
	Originals bool          `json:"originals"`
	Remote    bool          `json:"remote"`
	Hours     int           `json:"hours"`
	Keep      int           `json:"keep"`
	Rev       int           `json:"rev"`
	Since     int64         `json:"since"`
}

func savePrivate(name string, v any) error {
	data, e := json.Marshal(v)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(privateDir, ".settings-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(data)
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	return os.Rename(f.Name(), filepath.Join(privateDir, name))
}
func readStorage() (storageConfig, error) {
	c := storageConfig{Keep: 3}
	b, e := os.ReadFile(filepath.Join(privateDir, "storage.json"))
	if os.IsNotExist(e) {
		return c, nil
	}
	if e == nil {
		e = json.Unmarshal(b, &c)
	}
	return c, e
}
func (c storageConfig) valid() bool {
	u, e := url.Parse(c.Endpoint)
	if e != nil || aiEndpoint(c.Endpoint) == "" || u.Path != "" || u.RawPath != "" || u.Port() != "" && u.Port() != "443" || strings.Contains(c.Endpoint, "#") {
		return false
	}
	return bucketRE.MatchString(c.Bucket) && !strings.Contains(c.Bucket, "..") && regionRE.MatchString(c.Region) && len(c.Access) > 0 && len(c.Access) <= 256 && len(c.Secret) > 0 && len(c.Secret) <= 512 && strings.IndexFunc(c.Access+c.Secret, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) < 0
}
func checksum(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }

// Path-style, private S3 API only. No HTTP redirects, public URLs or arbitrary
// paths. The SDK signs just this request; the browser never sees credentials.
func (c storageConfig) object(ctx context.Context, method, key string, body io.Reader, size int64, hash string) ([]byte, error) {
	if !c.valid() || !keyRE.MatchString(key) {
		return nil, errStorage
	}
	req, e := http.NewRequestWithContext(ctx, method, c.Endpoint+"/"+c.Bucket+"/"+key, body)
	if e != nil {
		return nil, errStorage
	}
	if method == "PUT" {
		req.ContentLength = size
		req.Header.Set("Content-Type", "application/octet-stream")
	} else {
		hash = checksum(nil)
	}
	req.Header.Set("X-Amz-Content-Sha256", hash)
	if e = v4.NewSigner().SignHTTP(ctx, aws.Credentials{AccessKeyID: c.Access, SecretAccessKey: c.Secret}, req, hash, "s3", c.Region, time.Now()); e != nil {
		return nil, errStorage
	}
	res, e := objectHTTP.Do(req)
	if e != nil {
		return nil, errStorage
	}
	defer res.Body.Close()
	if method == "DELETE" && res.StatusCode == 404 {
		return nil, nil
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, errStorage
	}
	if method != "GET" {
		return nil, nil
	}
	if size < 1 || size > 30<<20 {
		return nil, errStorage
	}
	b, e := io.ReadAll(io.LimitReader(res.Body, size+1))
	if e != nil || int64(len(b)) != size {
		return nil, errStorage
	}
	return b, nil
}
func (c storageConfig) probe(ctx context.Context) bool {
	key := "prompt/v1/check/" + hex.EncodeToString(random(16))
	b := random(32)
	size := int64(len(b))
	if _, e := c.object(ctx, "PUT", key, bytes.NewReader(b), size, checksum(b)); e != nil {
		return false
	}
	data, e := c.object(ctx, "GET", key, nil, size, "")
	_, d := c.object(ctx, "DELETE", key, nil, 0, "")
	return e == nil && d == nil && bytes.Equal(b, data)
}
func cloudCount() (int, error) {
	var n int
	e := db.QueryRow(`SELECT (SELECT count(*) FROM cloud_media)+(SELECT count(*) FROM cloud_expired)`).Scan(&n)
	return n, e
}
func storageAdmin(w http.ResponseWriter, r *http.Request) {
	if r.Method == "POST" {
		if !storageLock.TryLock() {
			fail(w, 409, "正在上传或备份，请稍候再保存")
			return
		}
		defer storageLock.Unlock()
	} else {
		storageLock.RLock()
		defer storageLock.RUnlock()
	}
	c, e := readStorage()
	n, ce := cloudCount()
	if e != nil || ce != nil {
		fail(w, 500, "无法读取存储设置")
		return
	}
	if r.Method == "POST" {
		var next storageConfig
		if !parse(w, r, &next, 16384) {
			return
		}
		if c.Rev != next.Rev {
			fail(w, 409, "设置已更新，请重新打开")
			return
		}
		if (next.Hours != 0 && next.Hours != 6 && next.Hours != 12 && next.Hours != 24 && next.Hours != 168) || next.Keep < 1 || next.Keep > 30 {
			fail(w, 400, "请检查备份频率与保留份数")
			return
		}
		dav, probeDAV, de := prepareDAV(next.WebDAV, c.WebDAV)
		if de != nil {
			fail(w, 400, de.Error())
			return
		}
		next.WebDAV = dav
		next.Endpoint = strings.TrimRight(strings.TrimSpace(next.Endpoint), "/")
		next.Region = strings.TrimSpace(next.Region)
		next.Bucket = strings.TrimSpace(next.Bucket)
		next.Access = strings.TrimSpace(next.Access)
		next.Secret = strings.TrimSpace(next.Secret)
		changed := c.Endpoint != next.Endpoint || c.Region != next.Region || c.Bucket != next.Bucket
		if n > 0 && changed {
			fail(w, 409, "仍有云端原图或待清理对象，不能切换存储位置")
			return
		}
		if next.Endpoint == "" && !next.Originals && !next.Remote && n == 0 {
			next.Region = ""
			next.Access = ""
			next.Bucket = ""
			next.Secret = ""
		} else {
			if next.Secret == "" && !changed && c.Access == next.Access {
				next.Secret = c.Secret
			}
			if !next.valid() {
				fail(w, 400, "请检查公网 HTTPS 地址、区域、桶名和密钥。变更地址或账号时需重填密钥")
				return
			}
			if changed || next.Secret != c.Secret || next.Access != c.Access || next.Remote && !c.Remote || next.Originals && !c.Originals {
				ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
				defer cancel()
				if !next.probe(ctx) {
					fail(w, 502, "对象存储读写删除测试失败，未更改设置")
					return
				}
			}
		}
		if probeDAV {
			if de = dav.probe(r.Context()); de != nil {
				fail(w, 502, de.Error()+"，未更改设置")
				return
			}
		}
		next.Rev++
		next.Since = c.Since
		if next.Hours != c.Hours || next.Since == 0 {
			next.Since = time.Now().Unix()
		}
		if savePrivate("storage.json", next) != nil {
			fail(w, 500, "保存失败")
			return
		}
		c = next
	}
	has := c.Secret != ""
	c.Secret = ""
	hasDAV := c.WebDAV != nil && c.WebDAV.Password != ""
	if c.WebDAV != nil {
		c.WebDAV.Password = ""
	}
	policy, err := readPolicy(db)
	if err != nil {
		fail(w, 500, "无法读取安全设置")
		return
	}
	reply(w, map[string]any{"encrypted": policy.Recipient != "", "config": c, "hasKey": has, "hasDAVPassword": hasDAV, "objects": n, "backup": backupStatus(c)})
}

const mediaPrefix = "prompt/v1/media/"

func storeOriginal(ctx context.Context, owner int64, id, mime string, b, thumb []byte, created int64) error {
	storageLock.RLock()
	defer storageLock.RUnlock()
	c, e := readStorage()
	if e != nil {
		return e
	}
	const insert = `INSERT INTO media VALUES(?,?,?,?,?,?)`
	if !c.Originals {
		_, e = db.Exec(insert, owner, id, mime, b, thumb, created)
		return e
	}
	sum := checksum(b)
	size := int64(len(b))
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	// A pending row survives crashes, and is cleared only after the media commit.
	if _, e = db.Exec(`INSERT INTO cloud_expired VALUES(?,unixepoch())`, id); e != nil {
		return e
	}
	if _, e = c.object(ctx, "PUT", mediaPrefix+id, bytes.NewReader(b), size, sum); e != nil {
		return e
	}
	tx, e := db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.Exec(insert, owner, id, mime, []byte{}, thumb, created); e != nil {
		return e
	}
	if _, e = tx.Exec(`INSERT INTO cloud_media VALUES(?,?,?,?)`, owner, id, size, sum); e != nil {
		return e
	}
	if _, e = tx.Exec(`DELETE FROM cloud_expired WHERE id=?`, id); e != nil {
		return e
	}
	return tx.Commit()
}
func fetchOriginal(ctx context.Context, d *sql.DB, owner int64, id string) ([]byte, error) {
	select {
	case objectReaders <- struct{}{}:
		defer func() { <-objectReaders }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	var size int64
	var hash string
	if d.QueryRow(`SELECT bytes,checksum FROM cloud_media WHERE owner=? AND id=?`, owner, id).Scan(&size, &hash) != nil {
		return nil, errStorage
	}
	c, e := readStorage()
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	data, e := c.object(ctx, "GET", mediaPrefix+id, nil, size, "")
	if e != nil || checksum(data) != hash {
		return nil, errStorage
	}
	return data, nil
}
func cleanObjects() {
	storageLock.RLock()
	defer storageLock.RUnlock()
	c, e := readStorage()
	if e != nil || !c.valid() {
		return
	}
	rows, e := db.Query(`SELECT id FROM cloud_expired WHERE at<unixepoch()-86400 AND NOT EXISTS(SELECT 1 FROM cloud_media WHERE id=cloud_expired.id) LIMIT 100`)
	if e != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	for _, id := range ids {
		if _, e = c.object(ctx, "DELETE", mediaPrefix+id, nil, 0, ""); e != nil {
			return
		}
		db.Exec(`DELETE FROM cloud_expired WHERE id=?`, id)
	}
}
