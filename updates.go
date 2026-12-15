package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

const repository = "Rulunchic/calorie-tracker"

// Overridden by the native build from the Tauri package version.
var currentVersion = "1.2.3"

type release struct {
	Tag        string `json:"tag_name"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	Assets     []struct {
		Name  string `json:"name"`
		State string `json:"state"`
	} `json:"assets"`
}

type update struct {
	Current  string `json:"current"`
	Latest   string `json:"latest,omitempty"`
	Download string `json:"download,omitempty"`
}

func (rel release) available() update {
	info := update{Current: currentVersion}
	version := "v" + strings.TrimPrefix(rel.Tag, "v")
	if rel.Draft || rel.Prerelease || !semver.IsValid(version) || semver.Prerelease(version) != "" {
		return info
	}
	info.Latest = strings.TrimPrefix(version, "v")
	if semver.Compare(version, "v"+currentVersion) <= 0 {
		return info
	}
	for _, asset := range rel.Assets {
		if asset.State != "uploaded" {
			continue
		}
		name := strings.ToLower(asset.Name)
		if !strings.HasSuffix(name, ".apk") || strings.ContainsAny(name, "/\\") {
			continue
		}
		if strings.Contains(name, "x86") || strings.Contains(name, "armeabi") || strings.Contains(name, "armv7") || strings.Contains(name, "unsigned") {
			continue
		}
		if !strings.Contains(name, "universal") && !strings.Contains(name, "arm64") && !strings.HasPrefix(name, "ration") {
			continue
		}
		info.Download = "https://github.com/" + repository + "/releases/download/" + url.PathEscape(rel.Tag) + "/" + url.PathEscape(asset.Name)
		if strings.Contains(name, "universal") || strings.Contains(name, "arm64") {
			break
		}
	}
	return info
}

func checkRelease(ctx context.Context) (any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/"+repository+"/releases?per_page=100", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Ration/"+currentVersion)
	client := http.Client{Timeout: 10 * time.Second}
	unavailable := failure{502, "Не удалось проверить обновления. Попробуйте позже."}
	res, err := client.Do(req)
	if err != nil {
		return nil, unavailable
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return update{Current: currentVersion}, nil
	}
	var releases []release
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&releases) != nil {
		return nil, unavailable
	}
	best := update{Current: currentVersion}
	for _, rel := range releases {
		candidate := rel.available()
		if semver.Compare("v"+candidate.Latest, "v"+best.Latest) > 0 {
			best = candidate
		}
	}
	return best, nil
}
