package main

import (
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
)

type releaseAsset struct {
	Name, State, Digest string
}

type updateRelease struct {
	releaseInfo
	Assets []releaseAsset
}

var releaseDigest = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

// planUpdate reads consecutive pages from the releases API. Never infer the
// highest version from publication order or from a partial list.
func planUpdate(channel, installed string, input io.Reader) (string, error) {
	parts := versionRE.FindStringSubmatch(installed)
	if parts == nil || (channel != "latest" && channel != "preview" && channel != "stable") {
		return "", errors.New("升级渠道或已装版本无效")
	}
	allowRC := channel == "preview" || (channel == "latest" && parts[4] != "")
	dec := json.NewDecoder(input)
	var best updateRelease
	var stable string
	full := true
	for {
		var page []updateRelease
		err := dec.Decode(&page)
		if err == io.EOF {
			break
		}
		if err != nil || !full || page == nil || len(page) > 100 {
			return "", errors.New("GitHub 发布列表无效")
		}
		full = len(page) == 100
		for _, release := range page {
			m := versionRE.FindStringSubmatch(release.Tag)
			if m == nil || release.Draft || release.Prerelease != (m[4] != "") || (release.Prerelease && !allowRC) {
				continue
			}
			if !release.Prerelease {
				if stable == "" || newer(release.Tag, stable) {
					stable = release.Tag
				}
				if channel == "preview" {
					continue
				}
			}
			if best.Tag == "" || newer(release.Tag, best.Tag) {
				best = release
			}
		}
	}
	if dec.InputOffset() == 0 {
		return "", errors.New("未获取到发布列表")
	}
	if full {
		return "more", nil
	}
	// Explicit preview never substitutes a stable release or a superseded RC.
	// Only latest on an RC installation may automatically promote to stable.
	if channel == "preview" && stable != "" && (best.Tag == "" || !newer(best.Tag, stable)) {
		return "current", nil
	}
	if best.Tag == "" {
		return "", errors.New("未找到所选渠道的有效版本")
	}
	if !newer(best.Tag, installed) {
		return "current", nil
	}
	digest, err := installerDigest(best.Assets)
	if err != nil {
		return "", err
	}
	return best.Tag + " " + digest, nil
}

func installerDigest(assets []releaseAsset) (string, error) {
	var digest string
	for _, asset := range assets {
		if asset.Name != "install.sh" {
			continue
		}
		if digest != "" || asset.State != "uploaded" || !releaseDigest.MatchString(asset.Digest) {
			return "", errors.New("更新脚本不唯一、未上传完成或缺少有效 SHA256")
		}
		digest = strings.TrimPrefix(asset.Digest, "sha256:")
	}
	if digest == "" {
		return "", errors.New("最新版本缺少更新脚本")
	}
	return digest, nil
}
