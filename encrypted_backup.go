package main

import (
	"bufio"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"filippo.io/age"
)

// Write to a private file on the destination filesystem. An authenticated EOF,
// close and DB validation (on recovery) must all succeed before publication.
func publishStream(path string, write func(io.Writer) error, verify bool) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".pg-stream-*")
	if err != nil {
		return err
	}
	stage := f.Name()
	defer os.Remove(stage)
	err = write(f)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if verify {
		if err = checkDB(stage); err != nil {
			return err
		}
	}
	return os.Link(stage, path)
}

// The caller holds policyLock while the site performs a backup and any remote
// deliveries. The CLI reads the same persisted policy. Never retry as plaintext.
func makeSnapshot(path string) (string, error) {
	p, err := readPolicy(db)
	if err != nil {
		return "", err
	}
	if p.Recipient == "" {
		if strings.HasSuffix(path, ".age") {
			return "", errors.New("未启用加密，不能使用 .age 文件名")
		}
		return path, writeSnapshot(path)
	}
	recipient, err := age.ParseX25519Recipient(p.Recipient)
	if err != nil {
		return "", errors.New("备份公钥无效")
	}
	if !strings.HasSuffix(path, ".age") {
		path += ".age"
	}
	dir, err := os.MkdirTemp(filepath.Dir(path), ".pg-snapshot-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(dir)
	plain := filepath.Join(dir, "snapshot.db")
	defer os.Remove(plain)
	if err = writeSnapshot(plain); err != nil {
		return "", err
	}
	src, err := os.Open(plain)
	if err != nil {
		return "", err
	}
	defer src.Close()
	err = publishStream(path, func(dst io.Writer) error {
		stream, e := age.Encrypt(dst, recipient)
		if e != nil {
			return e
		}
		if _, e = io.Copy(stream, src); e != nil {
			return e
		}
		return stream.Close()
	}, false)
	return path, err
}

// A recovery key is accepted only on stdin. Ignore age-keygen comment lines.
// No supplied values are ever echoed, put in argv, or included in errors.
func recoverSnapshot(path, dest string, keyFile io.Reader) error {
	invalid := errors.New("恢复密钥无效或不匹配，或加密文件不完整；未还原")
	scanner := bufio.NewScanner(io.LimitReader(keyFile, 4096))
	var id *age.X25519Identity
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		var e error
		id, e = age.ParseX25519Identity(line)
		if e != nil {
			return invalid
		}
		break
	}
	if id == nil {
		return invalid
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	src, err := age.Decrypt(f, id)
	if err != nil {
		return invalid
	}
	return publishStream(dest, func(out io.Writer) error {
		if _, e := io.Copy(out, src); e != nil {
			return invalid
		}
		return nil
	}, true)
}
func checkSnapshot(path string, keyFile io.Reader) error {
	if !strings.HasSuffix(path, ".age") {
		return checkDB(path)
	}
	dir, err := os.MkdirTemp("", "prompt-verify-*")
	if err != nil {
		return err
	}
	defer os.Remove(dir)
	dst := filepath.Join(dir, "snapshot.db")
	defer os.Remove(dst)
	return recoverSnapshot(path, dst, keyFile)
}
