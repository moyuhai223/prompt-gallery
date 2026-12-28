package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const auditRoute = "/api/admin/audit"

type auditPage struct {
	Events []auditRow
	Next   int64
}

func getAuditPage(t *testing.T, query string) auditPage {
	t.Helper()
	w := pwaGET(t, auditRoute+query, loginToken, "1", 200)
	var page auditPage
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || page.Events == nil {
		t.Fatal("missing audit page")
	}
	return page
}

func TestAuditAdminOnly(t *testing.T) {
	setupLoginTest(t)
	deviceFixture(t, 2, "foreign", "Chrome", time.Now().Unix())
	pwaGET(t, auditRoute, "", "", 401)
	pwaGET(t, auditRoute, "foreign", "2", 404)
	pwaGET(t, auditRoute, loginToken, "", 409)
	pwaGET(t, auditRoute, loginToken, "2", 409)
	for _, q := range []string{"?kind=missing", "?result=missing", "?before=0", "?before=-1", "?before=invalid"} {
		pwaGET(t, auditRoute+q, loginToken, "1", 400)
	}
	for token, owner := range map[string]string{loginToken: "1", "foreign": "2", "": ""} {
		body := pwaGET(t, "/app.js", token, owner, 200).Body.String()
		if strings.Contains(body, "$('adminAudit')") != (token == loginToken) {
			t.Fatal("wrong audience for audit controls")
		}
	}
	if p := getAuditPage(t, ""); len(p.Events) != 0 || p.Next != 0 {
		t.Fatal("reads should not be logged")
	}
}

func TestAuditMinimization(t *testing.T) {
	setupLoginTest(t)
	req := httptest.NewRequest("POST", "/api/login?ref=private-ref", strings.NewReader(`{"name":"private-user","password":"private-password"}`))
	req.Header.Set("X-Prompt", "1")
	req.Header.Set("User-Agent", "private-agent")
	req.Header.Set("X-Forwarded-For", "192.0.2.44")
	w := httptest.NewRecorder()
	serve(w, req)
	if w.Code != 401 {
		t.Fatal("expected rejected login")
	}
	login := tryLoginTest(t, "", 200)
	raw := pwaGET(t, auditRoute, loginToken, "1", 200).Body.String()
	for _, s := range []string{"private-user", "private-password", "private-agent", "private-ref", "192.0.2.44", loginName, policyPass, loginToken, login.Result().Cookies()[0].Value} {
		if strings.Contains(raw, s) {
			t.Fatal("private value in audit")
		}
	}
	p := getAuditPage(t, "?kind=access")
	if len(p.Events) != 2 || p.Events[0].Result != "ok" || p.Events[0].Actor != 1 || p.Events[1].Result != "failed" || p.Events[1].Actor != 0 {
		t.Fatal("wrong login results or identity")
	}
}

func TestAuditLoginStages(t *testing.T) {
	setupLoginTest(t)
	secret, _, codes := enableTest(t)
	tryLoginTest(t, "", 200)
	tryLoginTest(t, "invalid", 401)
	tryLoginTest(t, codes[0], 200)
	p := getAuditPage(t, "?kind=access")
	if len(p.Events) != 3 {
		t.Fatal("unexpected login stages")
	}
	for i, want := range []string{"recovery_login:ok", "otp_login:failed", "second_step:pending"} {
		x := p.Events[i]
		if x.Event+":"+x.Result != want || x.Actor != 1 {
			t.Fatal("wrong stage", x)
		}
	}
	raw := pwaGET(t, auditRoute, loginToken, "1", 200).Body.String()
	if strings.Contains(raw, secret) || strings.Contains(raw, codes[0]) {
		t.Fatal("logged authentication material")
	}
	if p := getAuditPage(t, "?kind=account&result=ok"); len(p.Events) != 2 || p.Events[0].Event != "enable" || p.Events[1].Event != "begin" {
		t.Fatal("account filter")
	}
}

func TestAuditPagination(t *testing.T) {
	setupLoginTest(t)
	for i := 0; i < 35; i++ {
		writeAudit(db, 1, "private_on", "ok")
	}
	writeAudit(db, 0, "scheduled_backup", "partial")
	first := getAuditPage(t, "?kind=admin&result=ok")
	if len(first.Events) != 30 || first.Next != first.Events[29].ID {
		t.Fatal("incorrect cursor")
	}
	writeAudit(db, 1, "private_off", "ok")
	second := getAuditPage(t, fmt.Sprint("?kind=admin&before=", first.Next))
	if len(second.Events) != 5 || second.Next != 0 || second.Events[0].ID != first.Next-1 {
		t.Fatal("duplicate or missed event")
	}
	if p := getAuditPage(t, "?kind=backup&result=partial"); len(p.Events) != 1 || p.Events[0].Event != "scheduled_backup" {
		t.Fatal("backup filter")
	}
}

func TestAuditRetentionAndLimits(t *testing.T) {
	setupLoginTest(t)
	writeAudit(db, 1, "unspecified", "ok")
	writeAudit(db, 1, "login", "unspecified")
	writeAudit(db, -1, "login", "ok")
	writeAudit(db, 0, "login", "limited")
	writeAudit(db, 0, "login", "limited")
	if testValueP1(t, `SELECT count(*) FROM security_audit`) != 1 {
		t.Fatal("vocabulary or rate-limit coalescing")
	}
	testExecP1(t, `UPDATE security_audit SET at=unixepoch()-91*86400`)
	if len(getAuditPage(t, "").Events) != 0 {
		t.Fatal("expired event still visible")
	}
	writeAudit(db, 0, "login", "limited")
	if testValueP1(t, `SELECT count(*) FROM security_audit`) != 1 || len(getAuditPage(t, "").Events) != 1 {
		t.Fatal("expired event not replaced")
	}
	testExecP1(t, `WITH RECURSIVE c(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM c WHERE n<2010) INSERT INTO security_audit(at,actor,kind,event,result) SELECT unixepoch(),1,'access','login','ok' FROM c`)
	if testValueP1(t, `SELECT count(*) FROM security_audit`) != 2000 || testValueP1(t, `SELECT count(*) FROM security_audit WHERE result='limited'`) != 0 {
		t.Fatal("retention cap")
	}
}

func TestAuditRestorePreservesOnlyLiveHistory(t *testing.T) {
	setupLoginTest(t)
	writeAudit(db, 1, "login", "ok")
	path := filepath.Join(t.TempDir(), "snapshot.db")
	if err := writeSnapshot(path); err != nil {
		t.Fatal(err)
	}
	staged, err := sql.Open("sqlite", filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	defer staged.Close()
	var count int
	if err = staged.QueryRow(`SELECT count(*) FROM security_audit`).Scan(&count); err != nil || count != 0 {
		t.Fatal("snapshot contains audit history")
	}
	writeAudit(staged, 1, "private_off", "ok")
	writeAudit(db, 1, "password", "ok")
	if err = prepareRestore(path); err != nil {
		t.Fatal(err)
	}
	var events string
	if err = staged.QueryRow(`SELECT group_concat(event,',') FROM (SELECT event FROM security_audit ORDER BY id)`).Scan(&events); err != nil || events != "login,password,restore_prepared" {
		t.Fatalf("incorrect staged history %q: %v", events, err)
	}
	if testValueP1(t, `SELECT count(*) FROM security_audit`) != 2 {
		t.Fatal("live history mutated")
	}
}
