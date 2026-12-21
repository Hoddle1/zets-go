package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type settings struct {
	Username     string `json:"username"`
	Password     string `json:"password"`
	AppsURL      string `json:"apps_api_url"`
	ResultsURL   string `json:"zets_api_url"`
	NoLicenseURL string `json:"no_license_api_url"`
	Login        string `json:"apps_api_login"`
	APIKey       string `json:"apps_api_password"`
	TimeoutMS    int64  `json:"timeout_ms"`
}

var embeddedSettings []byte

func loadSettings() (settings, string, error) {
	cfg := settings{
		TimeoutMS:    300000,
		AppsURL:      "https://univerprof.com/ru/api/tasks/getAppsForZets/",
		ResultsURL:   "https://univerprof.com/ru/api/application/put_zets/",
		NoLicenseURL: "https://univerprof.com/ru/api/tasks/set_no_license_for_zets/",
	}
	exe, err := os.Executable()
	if err != nil {
		return cfg, "", err
	}
	dir := filepath.Dir(exe)
	data, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	source := "settings.json рядом с программой"
	fromCache := false
	if os.IsNotExist(err) && len(embeddedSettings) > 0 {
		source = "встроены в EXE"
		data, err = embeddedSettings, nil
	} else if os.IsNotExist(err) {
		// Keep the project working directory fallback for go run and GoLand.
		data, err = os.ReadFile("settings.json")
		if err == nil {
			dir = "."
			source = "settings.json в рабочей папке"
		} else if os.IsNotExist(err) {
			fromCache = true
			source = "защищённая копия в профиле Windows"
			data, err = savedSettings()
			if os.IsNotExist(err) {
				return cfg, dir, fmt.Errorf("на этом компьютере настройки ещё не заданы. Распакуйте персональный архив для первого запуска и запустите Зеты.exe под своей учётной записью Windows")
			}
		}
	}
	if err != nil {
		return cfg, dir, fmt.Errorf("не удалось прочитать настройки (%s): %w", source, err)
	}
	if err = json.Unmarshal(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}), &cfg); err != nil {
		return cfg, dir, fmt.Errorf("ошибка формата настроек (%s): %w", source, err)
	}
	if cfg.timeout() <= 0 {
		return cfg, dir, fmt.Errorf("настройки (%s): timeout_ms должен быть положительным", source)
	}
	if cfg.Login == "" || cfg.APIKey == "" {
		return cfg, dir, fmt.Errorf("настройки (%s): отсутствуют учётные данные API", source)
	}
	log.Printf("Настройки загружены (%s).", source)
	if !fromCache {
		if saveErr := rememberSettings(data); saveErr != nil {
			log.Printf("Не удалось сохранить настройки для будущих обновлений: %v", saveErr)
		}
	}
	return cfg, dir, nil
}

func (s settings) timeout() time.Duration { return time.Duration(s.TimeoutMS) * time.Millisecond }

type cycle struct {
	ID, From, To string
	Numbers      []string
}
type api struct {
	cfg    settings
	client *http.Client
}

func newAPI(s settings) api {
	return api{s, &http.Client{Timeout: s.timeout(), CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (a api) request(method, address string) ([]byte, error) {
	if address == "" || a.cfg.Login == "" || a.cfg.APIKey == "" {
		return nil, fmt.Errorf("проверьте адрес и учётные данные API в settings.json")
	}
	req, err := http.NewRequest(method, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization-Login", a.cfg.Login)
	req.Header.Set("Authorization-Password", a.cfg.APIKey)
	res, err := a.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, fmt.Errorf("API %s вернул HTTP %d", method, res.StatusCode)
	}
	return io.ReadAll(res.Body)
}

func (a api) cycles() ([]cycle, error) {
	data, err := a.request("GET", a.cfg.AppsURL)
	if err != nil {
		return nil, err
	}
	var response struct {
		Items []map[string]json.RawMessage `json:"items"`
	}
	data = bytes.TrimSpace(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}))
	// PHP returns [] when the query finds no applications.
	if len(data) > 0 && data[0] == '[' {
		err = json.Unmarshal(data, &response.Items)
	} else {
		err = json.Unmarshal(data, &response)
	}
	if err != nil {
		return nil, fmt.Errorf("не удалось разобрать список заявок из API: %w", err)
	}
	if response.Items == nil {
		return nil, fmt.Errorf("в ответе API отсутствует список items")
	}
	var cycles []cycle
	for i, item := range response.Items {
		var c cycle
		var courses string
		for key, dest := range map[string]*string{"CYCLE_ID": &c.ID, "DATE_FROM": &c.From, "DATE_TO": &c.To, "COURSES": &courses} {
			raw := item[key]
			if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, dest) != nil {
				return nil, fmt.Errorf("запись %d: некорректное поле %s", i+1, key)
			}
		}
		seen := map[string]bool{}
		for _, v := range strings.Split(courses, ",") {
			n := strings.TrimSpace(v)
			if n != "" && !seen[n] {
				c.Numbers = append(c.Numbers, n)
				seen[n] = true
			}
		}
		cycles = append(cycles, c)
	}
	return cycles, nil
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case float64:
		return x != 0
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	}
	return true
}

func (a api) reportNoLicense(number string) error {
	address, err := url.Parse(a.cfg.NoLicenseURL)
	if err != nil {
		return err
	}
	q := address.Query()
	q.Set("application_numbers", number)
	address.RawQuery = q.Encode()
	body, err := a.request(http.MethodPost, address.String())
	if err != nil {
		return err
	}
	var response struct {
		Success    bool     `json:"success"`
		Processed  []string `json:"processed"`
		AlreadySet []string `json:"already_set"`
		NotFound   []string `json:"not_found"`
	}
	if err := json.Unmarshal(bytes.TrimPrefix(body, []byte{0xef, 0xbb, 0xbf}), &response); err != nil {
		return fmt.Errorf("неверный ответ API лицензий: %w", err)
	}
	if slices.Contains(response.NotFound, number) {
		return fmt.Errorf("API не нашёл заявку %s", number)
	}
	if !response.Success || !(slices.Contains(response.Processed, number) || slices.Contains(response.AlreadySet, number)) {
		return fmt.Errorf("API не подтвердил отметку об отсутствии лицензии для заявки %s", number)
	}
	return nil
}

func (a api) report(number string) error {
	address, err := url.Parse(a.cfg.ResultsURL)
	if err != nil {
		return err
	}
	q := address.Query()
	q.Set("application_number", number)
	address.RawQuery = q.Encode()
	body, err := a.request("PUT", address.String())
	if err != nil {
		return fmt.Errorf("результат %s уже подтверждён на портале, проверьте состояние в API: %w", number, err)
	}
	var value any
	if json.Unmarshal(bytes.TrimPrefix(body, []byte{0xef, 0xbb, 0xbf}), &value) == nil {
		obj, _ := value.(map[string]any)
		if value == false || obj["success"] == false || truthy(obj["error"]) || truthy(obj["errors"]) || obj["status"] == "error" || obj["status"] == "failed" {
			return fmt.Errorf("API результатов сообщил об ошибке для %s", number)
		}
	}
	return nil
}
