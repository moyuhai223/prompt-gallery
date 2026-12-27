package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

// A separate backup destination. WebDAV never backs live media or serves images.
// The configured collection must exist. Only our own short-lived test objects
// are deleted, never a backup or a file supplied by the browser.
type webDAVConfig struct {
	Enabled  bool   `json:"enabled"`
	URL      string `json:"url"`
	Username string `json:"username"`
	Password string `json:"password,omitempty"`
}

var errDAVConfig = errors.New("请填写公网 HTTPS 目录、用户名和应用密码。更改目录或用户名时需重填密码")

func (d *webDAVConfig) normalize() error {
	raw := strings.TrimSpace(d.URL)
	u, e := url.Parse(raw)
	// The same public HTTPS rules as the other outbound services. The transport
	// independently resolves and dials only public IPs, and rejects redirects.
	if e != nil || aiEndpoint(raw) == "" || strings.Contains(raw, "#") || u.Port() != "" && u.Port() != "443" || strings.HasSuffix(u.Host, ":") || strings.Contains(strings.ToLower(u.EscapedPath()), "%2f") || strings.ContainsAny(u.Path, `\%`) || strings.IndexFunc(u.Path, unicode.IsControl) >= 0 {
		return errDAVConfig
	}
	u.Path = strings.TrimRight(u.Path, "/")
	for _, part := range strings.Split(u.Path, "/") {
		if part == "." || part == ".." {
			return errDAVConfig
		}
	}
	u.RawPath = ""
	d.URL = u.String()
	d.Username = strings.TrimSpace(d.Username)
	if len(d.URL) > 512 || d.Username == "" || len(d.Username) > 256 || strings.Contains(d.Username, ":") || len(d.Password) > 512 || strings.IndexFunc(d.Username+d.Password, unicode.IsControl) >= 0 {
		return errDAVConfig
	}
	return nil
}

func prepareDAV(next, old *webDAVConfig) (*webDAVConfig, bool, error) {
	// Old clients do not send this field. Only explicit opt-out removes credentials.
	if next == nil {
		return old, false, nil
	}
	if !next.Enabled {
		return nil, false, nil
	}
	d := *next
	if d.normalize() != nil {
		return nil, false, errDAVConfig
	}
	same := old != nil && old.Enabled && old.URL == d.URL && old.Username == d.Username
	if d.Password == "" && same {
		d.Password = old.Password
	}
	if strings.TrimSpace(d.Password) == "" {
		return nil, false, errDAVConfig
	}
	return &d, !same || old.Password != d.Password, nil
}

func (d webDAVConfig) request(ctx context.Context, method, name string, body io.Reader, n int64) (*http.Response, error) {
	if !d.Enabled || d.Password == "" || d.normalize() != nil || strings.ContainsAny(name, `/\?#%`) || name == "" || name == "." || name == ".." {
		return nil, errStorage
	}
	req, e := http.NewRequestWithContext(ctx, method, d.URL+"/"+name, body)
	if e != nil {
		return nil, errStorage
	}
	req.SetBasicAuth(d.Username, d.Password)
	req.Header.Set("Cache-Control", "no-store")
	if method == http.MethodPut {
		req.ContentLength = n
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("If-None-Match", "*")
	}
	res, e := objectHTTP.Do(req)
	if e != nil {
		return nil, errStorage
	}
	// Never treat redirects, partial downloads or 207 Multi-Status as success.
	ok := res.StatusCode == 200 || method == http.MethodPut && res.StatusCode == 201 || method != http.MethodGet && res.StatusCode == 204
	if !ok {
		res.Body.Close()
		return nil, errStorage
	}
	return res, nil
}

func (d webDAVConfig) put(ctx context.Context, name string, src io.Reader, size int64) error {
	res, e := d.request(ctx, http.MethodPut, name, src, size)
	if e != nil {
		return e
	}
	res.Body.Close()
	return nil
}

// Read back exactly the expected bytes. This also rejects HTML login pages
// returned with status 200. Memory use is independent of the snapshot size.
func (d webDAVConfig) matches(ctx context.Context, name string, n int64, want string) bool {
	res, e := d.request(ctx, http.MethodGet, name, nil, 0)
	if e != nil {
		return false
	}
	defer res.Body.Close()
	h := sha256.New()
	size, e := io.Copy(h, io.LimitReader(res.Body, n+1))
	return e == nil && size == n && hex.EncodeToString(h.Sum(nil)) == want
}

func (d webDAVConfig) probe(parent context.Context) error {
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	name := "prompt-check-" + hex.EncodeToString(random(16)) + ".tmp"
	data := random(32)
	n := int64(len(data))
	if d.put(ctx, name, bytes.NewReader(data), n) != nil {
		return errors.New("WebDAV 写入失败，请检查已有目录、应用密码和写入权限")
	}
	valid := d.matches(ctx, name, n, checksum(data))
	// A short independent cleanup window also covers an interrupted browser test.
	cleanup, stop := context.WithTimeout(context.Background(), 8*time.Second)
	defer stop()
	res, e := d.request(cleanup, http.MethodDelete, name, nil, 0)
	if e != nil {
		return errors.New("WebDAV 测试文件清理失败，请检查删除权限并清理 prompt-check 临时文件")
	}
	res.Body.Close()
	if !valid {
		return errors.New("WebDAV 读取或内容校验失败，请确认目录支持直接下载")
	}
	return nil
}

func testWebDAV(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Rev    int           `json:"rev"`
		WebDAV *webDAVConfig `json:"webdav"`
	}
	if !parse(w, r, &req, 8192) {
		return
	}
	if !storageLock.TryRLock() {
		fail(w, 409, "存储正在使用，请稍后重试")
		return
	}
	defer storageLock.RUnlock()
	c, e := readStorage()
	if e != nil {
		fail(w, 500, "无法读取存储设置")
		return
	}
	if c.Rev != req.Rev {
		fail(w, 409, "设置已更新，请重新打开")
		return
	}
	if req.WebDAV == nil || !req.WebDAV.Enabled {
		fail(w, 400, "请先启用 WebDAV")
		return
	}
	d, _, e := prepareDAV(req.WebDAV, c.WebDAV)
	if e != nil {
		fail(w, 400, e.Error())
		return
	}
	if e = d.probe(r.Context()); e != nil {
		fail(w, 502, e.Error())
		return
	}
	reply(w, true)
}

func (d webDAVConfig) send(path string, n int64, hash string) string {
	name := filepath.Base(path)
	if !autoName.MatchString(name) || n <= 0 || hash == "" {
		return "failed"
	}
	f, e := os.Open(path)
	if e != nil {
		return "failed"
	}
	defer f.Close()
	ctx := context.Background()
	if d.put(ctx, name, f, n) != nil {
		return "failed"
	}
	if !d.matches(ctx, name, n, hash) {
		return "unverified"
	}
	return "verified"
}
