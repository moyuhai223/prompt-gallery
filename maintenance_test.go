package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestResetLocalAdmin(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("data", 0700); err != nil {
		t.Fatal(err)
	}
	reset := func(name, pass string) error { return resetLocalAdmin(name, strings.NewReader(pass+"\n")) }
	const pass = "local-test-password!"
	if reset("owner", pass) == nil {
		t.Fatal("created a database")
	}
	if _, err := os.Stat("data/prompt.db"); !os.IsNotExist(err) {
		t.Fatal("recovery created files")
	}
	if err := setup("data/prompt.db"); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(q string) {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO users(id,name,salt,hash,admin,disabled) VALUES (1,'owner',x'11',x'12',1,0),(2,'reader',x'21',x'22',0,0),(3,'inactive',x'31',x'32',1,1);
    INSERT INTO sessions VALUES (x'aa',1,1),(x'bb',2,2),(x'cc',1,3)`)
	for _, name := range []string{"reader", "inactive", "missing"} {
		if reset(name, pass) == nil {
			t.Fatal("accepted ", name)
		}
	}
	for _, pw := range []string{"short", strings.Repeat("x", 257), strings.Repeat(" ", 18)} {
		if reset("owner", pw) == nil {
			t.Fatal("invalid password allowed")
		}
	}
	exec(`CREATE TRIGGER test_rollback BEFORE DELETE ON sessions BEGIN SELECT RAISE(ABORT,'test failure'); END`)
	if reset("owner", pass) == nil {
		t.Fatal("failure ignored")
	}
	countTest(t, "sessions", 1, 2)
	var salt, hash []byte
	read := func() {
		if err := db.QueryRow("SELECT salt,hash FROM users WHERE id=1").Scan(&salt, &hash); err != nil {
			t.Fatal(err)
		}
	}
	read()
	if !bytes.Equal(hash, []byte{0x12}) {
		t.Fatal("partial reset")
	}
	exec(`DROP TRIGGER test_rollback`)
	if err := reset("owner", pass); err != nil {
		t.Fatal(err)
	}
	read()
	if len(salt) != 16 || !bytes.Equal(hash, key(pass, salt)) {
		t.Fatal("new password not usable")
	}
	countTest(t, "sessions", 1, 0)
	countTest(t, "sessions", 2, 1)
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM users WHERE (id=2 AND hash=x'22') OR (id=3 AND hash=x'32')`).Scan(&n); err != nil || n != 2 {
		t.Fatal("changed a different account")
	}
}
