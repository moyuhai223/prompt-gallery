package main

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"strings"
)

// These operations are available only from the local CLI, never an HTTP handler.
func printReleases() error {
	versions, err := fetchVersions(context.Background())
	if err != nil {
		return errors.New("暂时无法读取版本，请手动查看 " + projectURL + "/releases")
	}
	fmt.Println("当前版本：", versionTag)
	for _, channel := range []string{"stable", "preview"} {
		if tag := versions[channel]; tag != "" {
			label := "稳定版"
			if channel == "preview" {
				label = "预览版"
			}
			fmt.Printf("%s：%s %s\n", label, tag, versions[channel+"URL"])
		}
	}
	return nil
}

func resetLocalAdmin(name string, input io.Reader) error {
	line, err := bufio.NewReader(io.LimitReader(input, 259)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	pass := strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	if !username.MatchString(name) || !validPass(pass) {
		return errors.New("账号或密码格式不正确，密码至少 12 个字符、最多 256 字节")
	}
	// Don't create, initialize or migrate a database from a recovery command.
	d, err := sql.Open("sqlite", "file:data/prompt.db?mode=rw&_pragma=busy_timeout(8000)")
	if err != nil {
		return err
	}
	defer d.Close()
	salt := random(16)
	hash := key(pass, salt)
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id int64
	err = tx.QueryRow(`UPDATE users SET salt=?,hash=? WHERE name=? AND admin=1 AND disabled=0 RETURNING id`, salt, hash, name).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("未找到已启用的管理员，未修改账号")
	}
	if err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM sessions WHERE owner=?", id); err != nil {
		return err
	}
	var hasAudit int
	if err = tx.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='security_audit'`).Scan(&hasAudit); err != nil {
		return err
	}
	if hasAudit == 1 {
		writeAudit(tx, id, "local_reset", "ok")
	}
	return tx.Commit()
}
