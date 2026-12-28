package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

const upgradePath = "/api/admin/upgrade"

func TestUpgradeWebBoundary(t *testing.T) {
	setupLoginTest(t)
	deviceFixture(t, 2, "member-device", "Chrome", time.Now().Unix())
	pwaGET(t, upgradePath, "", "", 401)
	pwaGET(t, upgradePath, "member-device", "2", 404)
	pwaGET(t, upgradePath, loginToken, "2", 409)
	pwaGET(t, upgradePath, loginToken, "1", 200)
	for token, owner := range map[string]string{loginToken: "1", "member-device": "2"} {
		s := pwaGET(t, "/app.js", token, owner, 200).Body.String()
		if strings.Contains(s, "api('admin/upgrade'") != (token == loginToken) {
			t.Fatal("wrong upgrade audience")
		}
	}
	old, oldUntil, oldData := submitUpgrade, releaseCache.until, releaseCache.data
	t.Cleanup(func() { submitUpgrade = old; releaseCache.until = oldUntil; releaseCache.data = oldData })
	calls := 0
	var workerErr error
	submitUpgrade = func(tgt string) (string, error) {
		if tgt != "v99.0.3" {
			t.Fatal("wrong target")
		}
		calls++
		return "1800000000.10", workerErr
	}
	releaseCache.until = time.Now().Add(time.Minute)
	releaseCache.data = map[string]string{"stable": "v99.0.3", "stableReady": "1"}
	body := map[string]any{"target": "v99.0.3", "password": policyPass, "backedUp": true}
	postLoginTest(t, upgradePath, "", body, 401)
	postLoginTest(t, upgradePath, "member-device", body, 409)
	post := func(want int) string { return postLoginTest(t, upgradePath, loginToken, body, want).Body.String() }
	for _, tag := range []string{"latest", "v2.0.0", versionTag, "v99.0.3-rc.1", "v99.0.3\n", "v00.3.1"} {
		body["target"] = tag
		post(400)
	}
	body["target"] = "v99.0.5"
	post(409)
	body["target"] = "v99.0.3"
	body["url"] = "not accepted"
	post(400)
	delete(body, "url")
	body["backedUp"] = false
	post(400)
	body["backedUp"] = true
	body["password"] = "wrong"
	post(403)
	body["password"] = policyPass
	releaseCache.until = time.Now().Add(-time.Minute)
	post(409)
	if calls != 0 {
		t.Fatal("worker called on rejected input")
	}
	releaseCache.until = time.Now().Add(time.Minute)
	workerErr = errUpgradeBusy
	post(409)
	workerErr = errors.New("raw worker output")
	if strings.Contains(post(503), "raw worker") {
		t.Fatal("leaked error")
	}
	workerErr = nil
	if !strings.Contains(post(200), "1800000000.10") || calls != 3 {
		t.Fatal("request not acknowledged")
	}
	page := getAuditPage(t, "")
	if len(page.Events) == 0 || page.Events[0].Event != "upgrade_request" || page.Events[0].Result != "ok" {
		t.Fatal("missing upgrade audit")
	}
}
func TestUpgradeHistoryBoundaries(t *testing.T) {
	now := time.Unix(1800000000, 0)
	line := "1800000000.246 v2.9.1 v2.9.2 "
	s := line + "health\n" + line + "untrusted text\n" + line + "unknown\n" + strings.Repeat(line+"restored\n", 30)
	rows := upgradeRows(strings.NewReader(s), now)
	if len(rows) != 20 || !rows[0].Active || rows[1].Active || rows[1].Stage != "restored" {
		t.Fatal(rows)
	}
	if rows = upgradeRows(strings.NewReader(s), now.Add(2*time.Hour)); rows[0].Active || rows[0].Stage != "interrupted" {
		t.Fatal(rows)
	}
	for _, invalid := range []string{"", "1", "v78.0.1-rc.0", "v78.0.1-rc.01", "1.0.0", versionTag} {
		if _, e := requestUpgrade(invalid); e == nil || e.Error() != "invalid target" {
			t.Fatal(invalid)
		}
	}
}
func TestUpgradeLocalProtocol(t *testing.T) {
	for _, v := range []string{"busy", "untrusted", "1800000000.10"} {
		a, b := net.Pipe()
		go func() {
			defer b.Close()
			p := make([]byte, len("v99.0.3\n"))
			if _, e := io.ReadFull(b, p); e == nil && string(p) == "v99.0.3\n" {
				fmt.Fprintln(b, v)
			}
		}()
		id, e := sendUpgrade(a, "v99.0.3")
		a.Close()
		if (v == "busy") != errors.Is(e, errUpgradeBusy) || (v == "1800000000.10") != (id == v && e == nil) {
			t.Fatal(v, id, e)
		}
	}
}
