package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const versionTag = "v2.9.1"
const projectURL = "https://github.com/moyuhai223/prompt-gallery"

var versionRE = regexp.MustCompile(`^v(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})(?:-rc\.([1-9][0-9]{0,5}))?$`)

func newer(a, b string) bool {
	x, y := versionRE.FindStringSubmatch(a), versionRE.FindStringSubmatch(b)
	if x == nil || y == nil {
		return false
	}
	for i := 1; i <= 4; i++ {
		if x[i] == y[i] {
			continue
		}
		if i == 4 && (x[i] == "" || y[i] == "") {
			return x[i] == ""
		}
		m, _ := strconv.Atoi(x[i])
		n, _ := strconv.Atoi(y[i])
		return m > n
	}
	return false
}

type releaseInfo struct {
	Tag               string `json:"tag_name"`
	Draft, Prerelease bool
}

func publishedVersions(list []releaseInfo) map[string]string {
	result := map[string]string{"current": versionTag}
	for _, v := range list {
		parts := versionRE.FindStringSubmatch(v.Tag)
		if v.Draft || parts == nil || v.Prerelease != (parts[4] != "") {
			continue
		}
		channel := "stable"
		if v.Prerelease {
			channel = "preview"
		}
		if result[channel] == "" || newer(v.Tag, result[channel]) {
			result[channel] = v.Tag
		}
	}
	// Build links only after choosing the displayed version for each channel.
	for _, channel := range []string{"stable", "preview"} {
		if tag := result[channel]; newer(tag, versionTag) {
			result[channel+"URL"] = projectURL + "/releases/tag/" + tag
		}
	}
	return result
}

var releaseCache struct {
	sync.Mutex
	until time.Time
	data  map[string]string
}

func fetchVersions(ctx context.Context) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://api.github.com/repos/moyuhai223/prompt-gallery/releases?per_page=50", nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Prompt-Gallery/"+versionTag)
	resp, err := aiClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var releases []struct {
		releaseInfo
		Body string `json:"body"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&releases) != nil || len(releases) == 0 {
		return nil, errors.New("no release information")
	}
	list := make([]releaseInfo, len(releases))
	for i, v := range releases {
		list[i] = v.releaseInfo
	}
	data := publishedVersions(list)
	for _, v := range releases {
		if v.Draft || v.Prerelease || v.Tag == "" || v.Tag != data["stable"] {
			continue
		}
		// Never render release Markdown as HTML or trust URLs supplied by a release.
		notes := []rune(strings.TrimSpace(v.Body))
		if len(notes) > 2600 {
			notes = append(notes[:2600], '…')
		}
		data["notes"] = string(notes)
		break
	}
	if len(data) == 1 {
		return nil, errors.New("unrecognized release")
	}
	return data, nil
}
func updates(w http.ResponseWriter, r *http.Request) {
	releaseCache.Lock()
	defer releaseCache.Unlock()
	if time.Now().After(releaseCache.until) {
		data, err := fetchVersions(r.Context())
		if err != nil {
			fail(w, 502, "暂时无法读取 GitHub 版本，请稍后重试或打开发布页")
			return
		}
		releaseCache.data = data
		releaseCache.until = time.Now().Add(5 * time.Minute)
	}
	reply(w, releaseCache.data)
}
