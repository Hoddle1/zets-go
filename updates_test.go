package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLatestUpdate(t *testing.T) {
	for _, tc := range []struct {
		name, tag, phase, action string
		status, list             int
		asset                    bool
	}{
		{"new executable", "v1.10.0", "available", "Обновить и перезапустить", 200, 200, true},
		{"new without executable", "1.10.0", "unavailable", "", 200, 200, false},
		{"current", "v1.9.0", "current", "", 200, 200, false},
		{"older", "v1.8.9", "current", "", 200, 200, false},
		{"empty", "", "empty", "", 404, 200, false},
		{"inaccessible", "", "", "", 404, 404, false},
		{"rate limited", "", "", "", 403, 200, false},
		{"invalid tag", "newest", "", "", 200, 200, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/latest" {
					w.WriteHeader(tc.list)
					fmt.Fprint(w, "[]")
					return
				}
				w.WriteHeader(tc.status)
				assets := "[]"
				if tc.asset {
					assets = `[{"name":"zets.exe","digest":"sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","size":100}]`
				}
				fmt.Fprintf(w, `{"tag_name":%q,"assets":%s}`, tc.tag, assets)
			}))
			defer server.Close()
			got, err := latestUpdate(server.Client(), server.URL, "v1.9.0")
			if (err != nil) != (tc.phase == "") || got.Phase != tc.phase || got.Action != tc.action {
				t.Fatalf("результат %+v, ошибка %v", got, err)
			}
			if tc.asset && got.link != releasesPage+"/download/v1.10.0/zets.exe" {
				t.Fatalf("ссылка %s", got.link)
			}
		})
	}
}
