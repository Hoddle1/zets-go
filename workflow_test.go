package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
)

func TestPortalCycle(t *testing.T) {
	bin, ok := launcher.LookPath()
	if !ok {
		t.Skip("для браузерного теста нужен Chromium")
	}
	var reports atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, "testdata/portal.html") })
	mux.HandleFunc("/UIDL", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "{}") })
	mux.HandleFunc("/api", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization-Login") != "test" || r.Header.Get("Authorization-Password") != "test" {
			http.Error(w, "credentials", 401)
			return
		}
		switch r.Method {
		case "GET":
			fmt.Fprint(w, `{"items":[{"CYCLE_ID":"N1","DATE_FROM":"01.12.2026","DATE_TO":"03.12.2026","COURSES":"42, 42, "}]}`)
		case "PUT":
			if r.URL.Query().Get("application_number") != "42" {
				http.Error(w, "number", 400)
				return
			}
			reports.Add(1)
			fmt.Fprint(w, `{"success":true}`)
		default:
			http.Error(w, "method", 405)
		}
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	cfg := settings{Username: "operator", Password: "test", Login: "test", APIKey: "test", AppsURL: server.URL + "/api", ResultsURL: server.URL + "/api", TimeoutMS: 5000}
	a := newAPI(cfg)
	cycles, err := a.cycles()
	if err != nil {
		t.Fatal(err)
	}
	l := launcher.New().Bin(bin).HeadlessNew(true)
	endpoint, err := l.Launch()
	if err != nil {
		t.Fatal(err)
	}
	defer l.Cleanup()
	defer l.Kill()
	browser := rod.New().NoDefaultDevice().ControlURL(endpoint).MustConnect()
	defer browser.MustClose()
	p := portal{page: browser.MustPage(), timeout: 5 * time.Second, counts: map[string]int{}}
	err = rod.Try(func() {
		p.login(server.URL, cfg)
		// Simulate the first pointer event being lost while the menu redraws.
		p.page.MustEval(`() => document.querySelector('.c-main-menu').addEventListener(
			'mousedown', event => event.stopImmediatePropagation(), {capture:true, once:true})`)
		p.process(cycles[0], a)
		p.process(cycles[0], a)
	})
	if err != nil {
		t.Fatalf("%s: %v", p.action, err)
	}
	if reports.Load() != 2 || p.counts["Заявки: подтверждены сейчас"] != 1 || p.counts["Результаты: подтверждены сейчас"] != 1 || p.counts["Результаты: уже подтверждены"] != 1 {
		t.Fatalf("PUT: %d, итоги: %v", reports.Load(), p.counts)
	}
	t.Run("чужой номер в диалоге", func(t *testing.T) {
		p.page.MustEval("() => { confirmed = false; confirmationNumber = '99'; }")
		p.openCycle(cycles[0], applicationsRegistry, "Просмотр заявок на циклы")
		p.timeout = 1500 * time.Millisecond
		err := rod.Try(func() { p.application("42") })
		if err == nil || !p.page.MustEval(script("Boolean(dialog(a)) && !confirmed"), applicationDialog).Bool() || reports.Load() != 2 {
			t.Fatal("обработка должна остановиться на открытом диалоге без изменения заявки")
		}
	})
}
