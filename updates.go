package main

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

// Set by the release build with -ldflags "-X main.appVersion=vX.Y.Z".
var appVersion = "v1.0.3"

const (
	releasesAPI  = "https://api.github.com/repos/Hoddle1/zets-go/releases"
	releasesPage = "https://github.com/Hoddle1/zets-go/releases"
)

type updateInfo struct {
	Current, Latest, Phase, Message, Action string
	Percent                                 int
	link, digest                            string
	size                                    int64
}

func getRelease(client *http.Client, address string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Zets/"+appVersion)
	return client.Do(req)
}

func latestUpdate(client *http.Client, endpoint, current string) (updateInfo, error) {
	info := updateInfo{Current: current}
	res, err := getRelease(client, endpoint+"/latest")
	if err != nil {
		return info, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		// GitHub also returns 404 for a private or unavailable repository.
		list, err := getRelease(client, endpoint+"?per_page=1")
		if err != nil {
			return info, err
		}
		defer list.Body.Close()
		if list.StatusCode != http.StatusOK {
			return info, fmt.Errorf("список релизов недоступен (HTTP %d)", list.StatusCode)
		}
		info.Phase, info.Message = "empty", "На GitHub пока нет опубликованного стабильного релиза."
		return info, nil
	}
	if res.StatusCode != http.StatusOK {
		return info, fmt.Errorf("GitHub вернул HTTP %d", res.StatusCode)
	}
	var release struct {
		Tag    string `json:"tag_name"`
		Assets []struct {
			Name   string `json:"name"`
			Digest string `json:"digest"`
			Size   int64  `json:"size"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&release); err != nil {
		return info, fmt.Errorf("некорректный ответ GitHub: %w", err)
	}
	version := "v" + strings.TrimPrefix(release.Tag, "v")
	if !semver.IsValid(version) || !semver.IsValid(current) {
		return info, fmt.Errorf("невозможно сравнить версии %q и %q", current, release.Tag)
	}
	info.Latest = version
	if semver.Compare(version, current) <= 0 {
		info.Phase, info.Message = "current", "У вас установлена актуальная версия."
		return info, nil
	}
	info.Phase, info.Message = "available", "Доступна новая версия "+version+"."
	tag := url.PathEscape(release.Tag)
	for _, asset := range release.Assets {
		if strings.EqualFold(asset.Name, "zets.exe") {
			digest, ok := strings.CutPrefix(asset.Digest, "sha256:")
			sum, err := hex.DecodeString(digest)
			if !ok || err != nil || len(sum) != 32 || asset.Size <= 0 || asset.Size > 256<<20 {
				info.Phase, info.Message = "unavailable", "В релизе отсутствует корректный размер или SHA-256 файла zets.exe."
				return info, nil
			}
			info.Action, info.link = "Обновить и перезапустить", releasesPage+"/download/"+tag+"/"+asset.Name
			info.digest, info.size = strings.ToLower(digest), asset.Size
			return info, nil
		}
	}
	info.Phase, info.Message = "unavailable", "Для новой версии пока не опубликован zets.exe."
	return info, nil
}

func (w *inboxWindow) checkUpdates() {
	if w.update.Phase == "checking" || w.installing {
		return
	}
	w.update = updateInfo{Current: appVersion, Phase: "checking", Message: "Проверяю релизы на GitHub…"}
	w.emit("showUpdate", w.update)
	go func() {
		result, err := latestUpdate(&http.Client{Timeout: 10 * time.Second}, releasesAPI, appVersion)
		if err != nil {
			result = updateInfo{Current: appVersion, Phase: "error", Message: "Не удалось проверить обновления. " + err.Error()}
		}
		w.post(func() { w.update = result; w.emit("showUpdate", result) })
	}()
}
