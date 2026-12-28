package main

import (
	"bufio"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

//go:embed upgrade.js
var upgradeJS []byte

// The HTTP process is never a privileged installer. It can only propose a stable
// tag over the OS-protected local socket. The worker makes its own release plan.
const upgradeSocket = "/run/prompt-gallery-update.sock"
const upgradeLedger = "/var/lib/prompt-gallery-update/history"

var jobPattern = regexp.MustCompile(`^[0-9]{10,11}\.[0-9]{1,10}$`)
var errUpgradeBusy = errors.New("busy")

type upgradeItem struct {
	ID     string `json:"id"`
	At     int64  `json:"at"`
	From   string `json:"from"`
	Target string `json:"target"`
	Stage  string `json:"stage"`
	Active bool   `json:"active"`
}

func stableTag(t string) bool { return versionRE.MatchString(t) && !strings.Contains(t, "-") }
func upgradeRows(input io.Reader, now time.Time) []upgradeItem {
	rows := make([]upgradeItem, 0, 20)
	sc := bufio.NewScanner(io.LimitReader(input, 8192))
	for sc.Scan() && len(rows) < 20 {
		f := strings.Fields(sc.Text())
		if len(f) != 4 || !jobPattern.MatchString(f[0]) || !versionRE.MatchString(f[1]) || !stableTag(f[2]) {
			continue
		}
		at, _ := strconv.ParseInt(strings.SplitN(f[0], ".", 2)[0], 10, 64)
		item := upgradeItem{ID: f[0], At: at, From: f[1], Target: f[2], Stage: f[3]}
		switch item.Stage {
		case "checking", "download", "verify", "package", "backup", "restart", "health", "rollback":
			if len(rows) > 0 || now.Unix()-at > 3600 {
				item.Stage = "interrupted"
			} else {
				item.Active = true
			}
		case "done", "failed", "restored", "manual", "changed", "current":
		default:
			continue
		}
		rows = append(rows, item)
	}
	return rows
}
func readUpgrades() []upgradeItem {
	f, e := os.Open(upgradeLedger)
	if e != nil {
		return []upgradeItem{}
	}
	defer f.Close()
	return upgradeRows(f, time.Now())
}
func requestUpgrade(tag string) (string, error) {
	if !stableTag(tag) || !newer(tag, versionTag) {
		return "", errors.New("invalid target")
	}
	c, e := net.DialTimeout("unix", upgradeSocket, 2*time.Second)
	if e != nil {
		return "", e
	}
	defer c.Close()
	return sendUpgrade(c, tag)
}
func sendUpgrade(c net.Conn, tag string) (string, error) {
	if e := c.SetDeadline(time.Now().Add(8 * time.Second)); e != nil {
		return "", e
	}
	if _, e := fmt.Fprintln(c, tag); e != nil {
		return "", e
	}
	s, e := bufio.NewReader(io.LimitReader(c, 40)).ReadString('\n')
	if e != nil {
		return "", e
	}
	s = strings.TrimSuffix(s, "\n")
	if s == "busy" {
		return "", errUpgradeBusy
	}
	if !jobPattern.MatchString(s) {
		return "", errors.New("worker refused")
	}
	return s, nil
}

var submitUpgrade = requestUpgrade

func upgradeAPI(w http.ResponseWriter, r *http.Request, u user) {
	if !u.Admin || r.Header.Get("X-Owner") != fmt.Sprint(u.ID) {
		fail(w, 409, "账号已切换，请刷新页面")
		return
	}
	if r.Method == http.MethodGet {
		fi, e := os.Lstat(upgradeSocket)
		ready := e == nil && fi.Mode()&os.ModeSocket != 0
		reply(w, map[string]any{"enabled": ready, "current": versionTag, "history": readUpgrades()})
		return
	}
	var body struct {
		Target   string `json:"target"`
		Password string `json:"password"`
		BackedUp bool   `json:"backedUp"`
	}
	if !parse(w, r, &body, 2048) {
		return
	}
	if !body.BackedUp || !stableTag(body.Target) || !newer(body.Target, versionTag) || body.Password == "" || len(body.Password) > 256 {
		fail(w, 400, "请核对正式版本、独立备份和管理员密码")
		return
	}
	releaseCache.Lock()
	ok := time.Now().Before(releaseCache.until) && releaseCache.data["stable"] == body.Target
	releaseCache.Unlock()
	if !ok {
		fail(w, 409, "版本信息已过期或发生变化，请重新检查更新")
		return
	}
	if !verifyAdmin(w, u, body.Password) {
		return
	}
	id, e := submitUpgrade(body.Target)
	if errors.Is(e, errUpgradeBusy) {
		fail(w, 409, "已有升级正在进行，请查看进度")
		return
	}
	if e != nil {
		fail(w, 503, "未收到升级服务确认，请先检查升级记录或使用终端更新")
		return
	}
	reply(w, map[string]string{"id": id, "target": body.Target})
}
