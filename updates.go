package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const versionTag = "v3.0.0-rc.2"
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

// Only the highest valid tag in each channel is considered. Drafts, mismatched
// prerelease flags and older RCs are never fallback installation candidates.
type releaseDetails struct {
	releaseInfo
	Body   string         `json:"body"`
	Assets []releaseAsset `json:"assets"`
}

func releaseChannel(tag string) string {
	m := versionRE.FindStringSubmatch(tag)
	if m == nil {
		return ""
	}
	if m[4] != "" {
		return "preview"
	}
	return "stable"
}

// Metadata is a preflight only. The worker must verify the signed manifest
// against its pinned key, and the bootstrap verifies the selected archive.
func releaseReady(assets []releaseAsset) bool {
	if _, err := installerDigest(assets); err != nil {
		return false
	}
	for _, name := range []string{"SHA256SUMS.txt", "SHA256SUMS.txt.sig", "prompt-linux-" + runtime.GOARCH + ".tar.gz", "prompt-linux-" + runtime.GOARCH + ".tar.gz.sig"} {
		found := false
		for _, a := range assets {
			if a.Name == name {
				if found || a.State != "uploaded" {
					return false
				}
				found = true
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func releaseSummary(releases []releaseDetails, now time.Time) (map[string]string, error) {
	list := make([]releaseInfo, len(releases))
	for i, v := range releases {
		list[i] = v.releaseInfo
	}
	data := publishedVersions(list)
	if len(data) == 1 {
		return nil, errors.New("unrecognized release")
	}
	seen := map[string]bool{}
	for _, v := range releases {
		ch := releaseChannel(v.Tag)
		if ch == "" || v.Draft || (ch == "preview") != v.Prerelease || v.Tag != data[ch] {
			continue
		}
		if seen[ch] {
			return nil, errors.New("ambiguous release")
		}
		seen[ch] = true
		notes := []rune(strings.TrimSpace(v.Body))
		if len(notes) > 2600 {
			notes = append(notes[:2600], '…')
		}
		key := "notes"
		if ch == "preview" {
			key = "previewNotes"
		}
		data[key] = string(notes)
		if releaseReady(v.Assets) {
			data[ch+"Ready"] = "1"
		}
	}
	if data["stable"] != "" && data["preview"] != "" && !newer(data["preview"], data["stable"]) {
		delete(data, "previewURL")
		data["previewSuperseded"] = "1"
	}
	data["checkedAt"] = now.UTC().Format(time.RFC3339)
	return data, nil
}

func fetchVersions(ctx context.Context) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var all []releaseDetails
	for page := 1; page <= 10; page++ {
		req, _ := http.NewRequestWithContext(ctx, "GET", "https://api.github.com/repos/moyuhai223/prompt-gallery/releases?per_page=100&page="+strconv.Itoa(page), nil)
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("User-Agent", "Prompt-Gallery/"+versionTag)
		resp, err := aiClient.Do(req)
		if err != nil {
			return nil, err
		}
		var batch []releaseDetails
		raw, err := io.ReadAll(io.LimitReader(resp.Body, (8<<20)+1))
		resp.Body.Close()
		if err != nil || resp.StatusCode != 200 || len(raw) > 8<<20 || json.Unmarshal(raw, &batch) != nil || batch == nil || len(batch) > 100 {
			return nil, errors.New("no release information")
		}
		all = append(all, batch...)
		if len(batch) < 100 {
			return releaseSummary(all, time.Now())
		}
	}
	return nil, errors.New("incomplete release list")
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
