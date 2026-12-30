package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"golang.org/x/crypto/argon2"
	"io"
	"log"
	_ "modernc.org/sqlite"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

//go:embed templates.cjs
var templatesJS []byte

//go:embed gallery-window.cjs
var galleryWindowJS []byte

//go:embed viewer.cjs
var viewerJS []byte

//go:embed dashboard.cjs
var dashboardJS []byte

//go:embed merge.cjs
var mergeJS []byte

//go:embed images.js
var imagesJS []byte

//go:embed studio.js
var studioJS []byte

//go:embed results.cjs
var resultsJS []byte

//go:embed jobs.js
var jobsJS []byte

//go:embed organize.js
var organizerJS []byte

//go:embed metadata.cjs
var metadataJS []byte

//go:embed ui.css
var sharedUI string

//go:embed index.html
var home []byte

//go:embed samples/*.webp
var samplePhotos embed.FS

//go:embed cover.webp
var cover []byte

//go:embed login.html
var login []byte
var db *sql.DB
var username = regexp.MustCompile(`^[a-zA-Z0-9_.-]{3,40}$`)
var passLock sync.Mutex
var attempts = map[string][]time.Time{}

type user struct {
	ID    int64
	Name  string
	Admin bool
}
type credentials struct {
	Name, Password, Old, Action string
	ID                          int64
}

const schema = `
CREATE TABLE IF NOT EXISTS users(id INTEGER PRIMARY KEY,name TEXT UNIQUE COLLATE NOCASE NOT NULL,salt BLOB NOT NULL,hash BLOB NOT NULL,admin INTEGER NOT NULL DEFAULT 0,disabled INTEGER NOT NULL DEFAULT 0,rev INTEGER NOT NULL DEFAULT 0,prefs TEXT NOT NULL DEFAULT '{}');
CREATE TABLE IF NOT EXISTS sessions(token BLOB PRIMARY KEY,owner INTEGER NOT NULL,expires INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS session_owner ON sessions(owner);
CREATE TABLE IF NOT EXISTS works(owner INTEGER NOT NULL,id TEXT NOT NULL,doc TEXT NOT NULL,PRIMARY KEY(owner,id));
CREATE TABLE IF NOT EXISTS media(owner INTEGER NOT NULL,id TEXT NOT NULL,mime TEXT NOT NULL,original BLOB NOT NULL,thumb BLOB NOT NULL,created INTEGER NOT NULL,PRIMARY KEY(owner,id));
CREATE TABLE IF NOT EXISTS links(owner INTEGER NOT NULL,work TEXT NOT NULL,image TEXT NOT NULL,PRIMARY KEY(owner,work,image));
CREATE INDEX IF NOT EXISTS media_links ON links(owner,image);`

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
func setup(path string) error {
	var err error
	db, err = sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`PRAGMA busy_timeout=8000; PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL; PRAGMA secure_delete=ON;` + schema + archiveSchema + siteSchema + shareSchema + librarySchema + usageSchema + cloudSchema + communitySchema + jobsSchema + visualSchema + deviceSchema + loginSchema + auditSchema)
	if err != nil {
		return err
	}
	return initializePolicy(db)
}
func main() {
	addr := flag.String("listen", "127.0.0.1:8899", "loopback address")
	initName := flag.String("init", "", "create first administrator, password via stdin")
	backup := flag.String("backup", "", "new snapshot filename")
	check := flag.String("check", "", "validate snapshot (.age: recovery key on stdin)")
	decrypt := flag.String("decrypt", "", "decrypt age snapshot using recovery key on stdin")
	output := flag.String("out", "", "new file for validated decrypted snapshot")
	stage := flag.String("prepare-restore", "", "apply active security settings to staging database")
	version := flag.Bool("version", false, "show release")
	reset := flag.String("reset-admin", "", "reset an existing administrator, new password on stdin (stop service first)")
	checkUpdates := flag.Bool("check-updates", false, "list public stable and preview releases")
	from := flag.String("upgrade-from", "", "validate an installed version before upgrading or reattaching")
	plan := flag.String("plan-update", "", "select an upgrade from GitHub release JSON on stdin")
	flag.Parse()
	if *plan != "" {
		if flag.NArg() != 1 {
			log.Fatal("需要提供已装版本")
		}
		result, err := planUpdate(*plan, flag.Arg(0), os.Stdin)
		must(err)
		fmt.Println(result)
		return
	}
	if *checkUpdates {
		must(printReleases())
		return
	}
	if *from != "" {
		if *from != versionTag && !newer(versionTag, *from) {
			log.Fatal("无法识别已安装版本或目标版本过旧，已中止")
		}
		return
	}
	if *reset != "" {
		must(resetLocalAdmin(*reset, os.Stdin))
		fmt.Println("管理员密码已重置，该账号的旧登录已失效。")
		return
	}
	if *version {
		fmt.Println("Prompt " + strings.TrimPrefix(versionTag, "v"))
		return
	}
	if *stage != "" {
		must(prepareRestore(*stage))
		return
	}
	if *decrypt != "" || *output != "" {
		if *decrypt == "" || *output == "" {
			log.Fatal("解密需要同时指定 -decrypt 和 -out")
		}
		must(recoverSnapshot(*decrypt, *output, os.Stdin))
		fmt.Println("snapshot OK")
		return
	}
	if *check != "" {
		must(checkSnapshot(*check, os.Stdin))
		fmt.Println("snapshot OK")
		return
	}
	must(os.MkdirAll("data", 0700))
	must(setup("data/prompt.db"))
	defer db.Close()
	if *backup != "" {
		name, err := makeSnapshot(*backup)
		if err == nil {
			writeAudit(db, 0, "cli_backup", "ok")
		} else {
			writeAudit(db, 0, "cli_backup", "failed")
		}
		must(err)
		fmt.Println("snapshot OK", name)
		return
	}
	var n int
	must(db.QueryRow(`SELECT count(*) FROM users WHERE admin=1 AND disabled=0`).Scan(&n))
	if *initName != "" {
		if n > 0 {
			log.Fatal("administrator already initialized")
		}
		pass, e := bufio.NewReader(os.Stdin).ReadString('\n')
		if e != nil && e != io.EOF {
			log.Fatal(e)
		}
		must(create(*initName, strings.TrimRight(pass, "\r\n"), true))
		_, e = db.Exec(`UPDATE security_settings SET private=1,rev=rev+1 WHERE id=1`)
		must(e)
		fmt.Println("administrator created")
		return
	}
	if n == 0 {
		log.Fatal("run -init USER first")
	}
	if !strings.HasPrefix(*addr, "127.0.0.1:") {
		log.Fatal("listen on 127.0.0.1 only")
	}
	go cleanup()
	go backupLoop()
	must(startJobs())
	srv := http.Server{Addr: *addr, Handler: http.HandlerFunc(serve), ReadHeaderTimeout: 8 * time.Second, ReadTimeout: 2 * time.Minute, WriteTimeout: 3 * time.Minute, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32768}
	log.Println("Prompt listening on", *addr)
	log.Fatal(srv.ListenAndServe())
}
func checkDB(path string) error {
	if _, e := os.Stat(path); e != nil {
		return e
	}
	d, e := sql.Open("sqlite", filepath.ToSlash(path))
	if e != nil {
		return e
	}
	defer d.Close()
	var v string
	if e = d.QueryRow("PRAGMA integrity_check").Scan(&v); e != nil || v != "ok" {
		return errors.New("invalid database")
	}
	var n int
	if e = d.QueryRow(`SELECT count(*) FROM users WHERE admin=1 AND disabled=0`).Scan(&n); e != nil || n == 0 {
		return errors.New("missing administrator")
	}
	for _, t := range []string{"works", "sessions", "media", "links"} {
		if _, e = d.Exec("SELECT 1 FROM " + t + " LIMIT 0"); e != nil {
			return e
		}
	}
	return nil
}
func cleanup() {
	for {
		now := time.Now().Unix()
		_, _ = db.Exec(`DELETE FROM security_audit WHERE at<unixepoch()-7776000`)
		_, _ = db.Exec("DELETE FROM shares WHERE expires<=?", now)
		if err := expireTrash(time.Unix(now, 0)); err != nil {
			log.Print("trash cleanup: ", err)
		}
		_, _ = db.Exec(`DELETE FROM sessions WHERE token NOT IN (SELECT token FROM valid_sessions)`)
		_, _ = db.Exec(`DELETE FROM media WHERE created<? AND NOT EXISTS(SELECT 1 FROM links WHERE links.owner=media.owner AND image=media.id)`, now-86400)
		cleanObjects()
		time.Sleep(time.Hour)
	}
}
func random(n int) []byte           { a := make([]byte, n); rand.Read(a); return a }
func key(p string, s []byte) []byte { return argon2.IDKey([]byte(p), s, 3, 64*1024, 2, 32) }
func validPass(p string) bool {
	return len([]rune(p)) >= 12 && len(p) <= 256 && strings.TrimSpace(p) != ""
}
func create(name, p string, admin bool) error {
	if !username.MatchString(name) || !validPass(p) {
		return errors.New("invalid username or password (12+ characters, max 256 bytes)")
	}
	salt := random(16)
	_, e := db.Exec("INSERT INTO users(name,salt,hash,admin) VALUES(?,?,?,?)", name, salt, key(p, salt), admin)
	return e
}
func reply(w http.ResponseWriter, val any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(val)
}
func fail(w http.ResponseWriter, status int, msg string) { http.Error(w, msg, status) }
func parse(w http.ResponseWriter, r *http.Request, dst any, limit int64) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	decoder.DisallowUnknownFields()
	if decoder.Decode(dst) != nil || decoder.Decode(new(any)) != io.EOF {
		fail(w, 400, "请求格式或大小不符合要求")
		return false
	}
	return true
}
func digest(token string) []byte { v := sha256.Sum256([]byte(token)); return v[:] }
func serve(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self' data: blob:; connect-src 'self' blob: data:; style-src 'unsafe-inline'; script-src 'self'; worker-src 'self'; manifest-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	post := r.Method == "POST"
	path := r.URL.Path
	if r.Method != "GET" && !post {
		fail(w, 405, "方法不支持")
		return
	}
	if post && (r.Header.Get("X-Prompt") != "1" || r.Header.Get("Sec-Fetch-Site") == "cross-site") {
		fail(w, 403, "请求被拒绝")
		return
	}
	if publicFeature(path) || path == "/api/community" {
		policyLock.RLock()
		defer policyLock.RUnlock()
		if path != "/api/community" {
			p, err := readPolicy(db)
			if err != nil || p.Private {
				fail(w, 404, "此页面未开放")
				return
			}
		}
	}
	if !post && servePWA(w, path) {
		return
	}
	if !post && (path == "/explore/" || path == "/explore.js") {
		exploreAssets(w, path)
		return
	}
	if !post && (path == "/share/" || path == "/share.js") {
		h.Set("X-Robots-Tag", "noindex, nofollow, noarchive")
		if path == "/share.js" {
			h.Set("Content-Type", "text/javascript; charset=utf-8")
			w.Write(publicJS)
		} else {
			h.Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(w, branded(publicPage))
		}
		return
	}
	if post && path == "/api/shared" {
		visit(w, r)
		return
	}
	if !post && path == "/healthz" {
		if db.Ping() != nil {
			fail(w, 503, "database unavailable")
			return
		}
		h.Set("X-Prompt-Version", versionTag)
		io.WriteString(w, "prompt-ready")
		return
	}
	if !post && path == "/cover.webp" {
		h.Set("Content-Type", "image/webp")
		w.Write(cover)
		return
	}
	if post && path == "/api/login" {
		a := &auditResponse{ResponseWriter: w, event: "login"}
		defer a.finish()
		loginUser(a, r)
		return
	}
	var u user
	var token []byte
	if c, e := r.Cookie("__Host-prompt"); e == nil {
		token = digest(c.Value)
		var idle int64
		u, idle = sessionUser(r, token)
		if u.ID != 0 && (path == "/api/state" || path == "/api/session") {
			h.Set("X-Idle-Seconds", fmt.Sprint(idle))
			h.Set("X-Prompt-Version", versionTag)
		}
	}
	if !post && path == "/api/explore" {
		explore(w, r, u, false)
		return
	}
	if !post && path == "/api/preview" {
		preview(w, r, u, false)
		return
	}
	if !post && (path == "/" || path == "/app.js") {
		body := home
		if u.ID == 0 {
			body = login
		}
		start := bytes.Index(body, []byte("<script>"))
		end := bytes.LastIndex(body, []byte("</script>"))
		if path == "/app.js" {
			h.Set("Content-Type", "text/javascript; charset=utf-8")
			if u.ID != 0 {
				w.Write(metadataJS)
				io.WriteString(w, "\n;")
				w.Write(templatesJS)
				io.WriteString(w, "\n;")
				w.Write(galleryWindowJS)
				io.WriteString(w, "\n;")
				w.Write(viewerJS)
				io.WriteString(w, "\n;")
				w.Write(dashboardJS)
				io.WriteString(w, "\n;")
			}
			w.Write(body[start+8 : end])
			if u.ID != 0 {
				io.WriteString(w, "\n;")
				w.Write(organizerJS)
				io.WriteString(w, "\n;")
				w.Write(studioJS)
				io.WriteString(w, "\n;")
				w.Write(jobsJS)
				io.WriteString(w, "\n;")
				w.Write(mergeJS)
				io.WriteString(w, "\n;")
				w.Write(imagesJS)
				io.WriteString(w, "\n;")
				w.Write(securityJS)
				io.WriteString(w, "\n;")
				w.Write(sessionsJS)
				io.WriteString(w, "\n;")
				w.Write(loginSecurityJS)
				if u.Admin {
					io.WriteString(w, "\n;")
					w.Write(auditJS)
					io.WriteString(w, "\n;")
					w.Write(upgradeJS)
				}
			}
			io.WriteString(w, "\n;")
			w.Write(pwaClient)
		} else {
			h.Set("Content-Type", "text/html; charset=utf-8")
			shell := branded(bytes.ReplaceAll(body[:start], []byte("<!--prompt-version-->"), []byte(strings.TrimPrefix(versionTag, "v"))))
			policy, err := readPolicy(db)
			if err != nil || policy.Private {
				shell = strings.Replace(shell, `<html lang="zh-CN">`, `<html lang="zh-CN" data-private>`, 1)
			} else if u.ID == 0 {
				shell = strings.Replace(shell, `<!--explore-link-->`, `<a class="exploreLink" href="/explore/"><span>免登录浏览作品广场</span> ↗</a>`, 1)
			}
			io.WriteString(w, shell)
			io.WriteString(w, strings.Replace(pwaPanel, "{{version}}", versionTag, 1))
			io.WriteString(w, `<script src="/app.js"></script>`)
			w.Write(body[end+9:])
		}
		return
	}
	if u.ID == 0 {
		fail(w, 401, "登录已过期")
		return
	}
	if post && r.Header.Get("X-Owner") != fmt.Sprint(u.ID) {
		fail(w, 409, "账号已切换，请刷新页面")
		return
	}
	// Record only selected mutations, after handler transactions release their DB connection.
	if event := auditRoutes[path]; post && event != "" && (u.Admin || (!strings.HasPrefix(path, "/api/admin") && path != "/api/users")) {
		a := &auditResponse{ResponseWriter: w, actor: u.ID, event: event}
		defer a.finish()
		w = a
	}
	switch {
	case !post && path == "/results.js":
		h.Set("Content-Type", "text/javascript; charset=utf-8")
		w.Write(resultsJS)
	case !post && path == "/api/admin/audit" && u.Admin:
		listAudit(w, r, u)
	case path == "/api/login-security":
		loginSecurity(w, r, u, token)
	case post && path == "/api/activity":
		markActive(w, u, token)
	case path == "/api/sessions":
		manageDevices(w, r, u, token)
	case !post && path == "/api/session":
		// Restore a suspended window only for the same signed-in owner.
		if r.Header.Get("X-Owner") != fmt.Sprint(u.ID) {
			fail(w, 409, "账号已切换")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case !post && strings.HasPrefix(path, "/samples/"):
		// This filesystem contains only the bundled, credited example photos.
		data, err := samplePhotos.ReadFile(strings.TrimPrefix(path, "/"))
		if err != nil {
			fail(w, 404, "示例不存在")
			return
		}
		h.Set("Content-Type", "image/webp")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Write(data)
	case path == "/api/usage" && !post:
		usageReport(w, r, u, false)
	case path == "/api/admin/draw-storage" && u.Admin:
		drawStorage(w, r)
	case path == "/api/admin/usage" && u.Admin:
		usageReport(w, r, u, true)
	case path == "/api/admin/security" && u.Admin:
		securityAdmin(w, r, u)
	case post && path == "/api/admin/backup-key" && u.Admin:
		newRecoveryFile(w)
	case path == "/api/admin/storage" && u.Admin:
		storageAdmin(w, r)
	case path == "/api/admin/webdav/test" && post && u.Admin:
		testWebDAV(w, r)
	case path == "/api/admin/backup" && post && u.Admin:
		startBackup(w, r)
	case path == "/api/community":
		community(w, r, u)
	case post && path == "/api/social":
		social(w, r, u)
	case post && path == "/api/export":
		downloadZIP(w, r, u)
	case path == "/api/admin/review" && u.Admin:
		moderate(w, r, u)
	case !post && path == "/api/admin/preview" && u.Admin:
		preview(w, r, u, true)
	case path == "/api/library":
		library(w, r, u)
	case post && path == "/api/jobs/discard":
		discardResult(w, r, u)
	case post && path == "/api/jobs/export":
		exportResults(w, r, u)
	case path == "/api/jobs":
		drawingJobs(w, r, u)
	case path == "/api/jobs/image" && !post:
		drawingResult(w, r, u)
	case path == "/api/ai":
		aiTool(w, r, u)
	case path == "/api/admin/ai/check" && post && u.Admin:
		checkDrawing(w, r, u)
	case path == "/api/admin/ai" && u.Admin:
		configureAI(w, r)
	case path == "/api/admin/upgrade" && u.Admin:
		upgradeAPI(w, r, u)
	case post && path == "/api/admin/updates" && u.Admin:
		updates(w, r)
	case path == "/api/shares":
		shares(w, r, u)
	case !post && path == "/api/history":
		history(w, r, u)
	case !post && path == "/api/state":
		state(w, u)
	case post && path == "/api/save":
		save(w, r, u)
	case post && path == "/api/visual":
		visualAPI(w, r, u)
	case post && path == "/api/duplicates":
		duplicates(w, r, u)
	case post && path == "/api/upload":
		upload(w, r, u)
	case !post && strings.HasPrefix(path, "/media/"):
		media(w, r, u)
	case post && path == "/api/logout":
		if _, e := db.Exec("DELETE FROM sessions WHERE token=?", token); e != nil {
			fail(w, 500, "退出失败")
			return
		}
		cookie(w, "", -1)
		reply(w, true)
	case post && path == "/api/password":
		manage(w, r, u, true)
	case path == "/api/admin" && u.Admin:
		siteAdmin(w, r)
	case path == "/api/users" && u.Admin:
		if post {
			manage(w, r, u, false)
		} else {
			users(w)
		}
	default:
		fail(w, 404, "未找到")
	}
}
func cookie(w http.ResponseWriter, token string, age int) {
	http.SetCookie(w, &http.Cookie{Name: "__Host-prompt", Value: token, Path: "/", MaxAge: age, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}
func loginUser(w http.ResponseWriter, r *http.Request) {
	var c struct{ Name, Password, Code string }
	if !parse(w, r, &c, 2048) {
		return
	}
	if !passLock.TryLock() {
		fail(w, 429, "请稍后重试")
		return
	}
	defer passLock.Unlock()
	name := strings.ToLower(c.Name)
	if !username.MatchString(name) {
		fail(w, 401, "账号或密码错误")
		return
	}
	var id int64
	var s, hash []byte
	var disabled bool
	e := db.QueryRow("SELECT id,salt,hash,disabled FROM users WHERE name=?", name).Scan(&id, &s, &hash, &disabled)
	now := time.Now()
	if e != nil {
		name = "<unknown>"
		s = make([]byte, 16)
	}
	a := attempts[name]
	for len(a) > 0 && now.Sub(a[0]) > 10*time.Minute {
		a = a[1:]
	}
	if len(a) >= 8 && id != 0 {
		fail(w, 429, "登录尝试过多，请稍后重试")
		return
	}
	if subtle.ConstantTimeCompare(key(c.Password, s), hash) != 1 || disabled || e != nil {
		if id != 0 {
			attempts[name] = append(a, now)
		}
		fail(w, 401, "账号或密码错误")
		return
	}
	tx, err := db.Begin()
	if err != nil {
		fail(w, 500, "登录失败")
		return
	}
	defer tx.Rollback()
	policy, err := getLoginPolicy(tx, id)
	if err != nil {
		fail(w, 500, "登录失败")
		return
	}
	recovered := false
	if policy.enabled() {
		if c.Code == "" {
			auditLogin(w, id, "second_step")
			reply(w, map[string]bool{"requiresOTP": true})
			return
		}
		var valid bool
		auditLogin(w, id, "otp_login")
		valid, recovered = consumeFactor(tx, id, name, policy, c.Code, time.Now())
		if !valid {
			attempts[name] = append(a, now)
			fail(w, 401, "验证码无效或已使用，请使用新验证码或恢复码")
			return
		}
	}
	token := hex.EncodeToString(random(32))
	if insertSession(tx, r, id, digest(token), time.Now().Unix(), recovered) != nil || tx.Commit() != nil {
		fail(w, 500, "登录失败")
		return
	}
	if recovered {
		auditLogin(w, id, "recovery_login")
	} else if !policy.enabled() {
		auditLogin(w, id, "login")
	}
	delete(attempts, name)
	cookie(w, token, loginLifetime)
	if recovered {
		reply(w, map[string]bool{"recovered": true})
		return
	}
	reply(w, true)
}
func users(w http.ResponseWriter) {
	rows, e := db.Query("SELECT id,name,admin,disabled FROM users ORDER BY id")
	if e != nil {
		fail(w, 500, "查询失败")
		return
	}
	defer rows.Close()
	out := []any{}
	for rows.Next() {
		var u user
		var off bool
		if rows.Scan(&u.ID, &u.Name, &u.Admin, &off) != nil {
			fail(w, 500, "查询失败")
			return
		}
		out = append(out, map[string]any{"id": u.ID, "name": u.Name, "admin": u.Admin, "disabled": off})
	}
	reply(w, out)
}
func manage(w http.ResponseWriter, r *http.Request, u user, self bool) {
	var c credentials
	if !parse(w, r, &c, 2048) {
		return
	}
	if !passLock.TryLock() {
		fail(w, 429, "请稍后重试")
		return
	}
	defer passLock.Unlock()
	if !self {
		switch c.Action {
		case "create", "disable", "enable", "reset":
			auditAction(w, "user_"+c.Action)
		}
	}
	if self {
		var s, h []byte
		if db.QueryRow("SELECT salt,hash FROM users WHERE id=?", u.ID).Scan(&s, &h) != nil || subtle.ConstantTimeCompare(key(c.Old, s), h) != 1 {
			fail(w, 400, "原密码不正确")
			return
		}
		c.ID = u.ID
		c.Action = "reset"
	} else if c.Action == "create" {
		if create(c.Name, c.Password, false) != nil {
			fail(w, 400, "账号已存在、格式错误或密码过短")
			return
		}
		reply(w, true)
		return
	} else if c.ID == u.ID {
		fail(w, 400, "请使用修改密码")
		return
	}
	tx, e := db.Begin()
	if e != nil {
		fail(w, 500, "数据库忙")
		return
	}
	defer tx.Rollback()
	var res sql.Result
	switch c.Action {
	case "reset":
		if !validPass(c.Password) {
			fail(w, 400, "密码至少 12 个字符，最多 256 字节")
			return
		}
		s := random(16)
		res, e = tx.Exec("UPDATE users SET salt=?,hash=? WHERE id=?", s, key(c.Password, s), c.ID)
	case "disable", "enable":
		res, e = tx.Exec("UPDATE users SET disabled=? WHERE id=? AND admin=0", c.Action == "disable", c.ID)
	default:
		fail(w, 400, "操作无效")
		return
	}
	if e == nil {
		if n, _ := res.RowsAffected(); n != 1 {
			fail(w, 400, "账号不可修改")
			return
		}
		_, e = tx.Exec("DELETE FROM sessions WHERE owner=?", c.ID)
	}
	if e != nil || tx.Commit() != nil {
		fail(w, 500, "未保存")
		return
	}
	reply(w, true)
}
