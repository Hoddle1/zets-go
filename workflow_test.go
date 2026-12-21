package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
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
	var events []string
	var mu sync.Mutex
	record := func(s string) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, s)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, "testdata/portal.html") })
	mux.HandleFunc("/UIDL", func(w http.ResponseWriter, r *http.Request) {
		if n := r.URL.Query().Get("application"); n != "" {
			record("app " + n)
		}
		fmt.Fprint(w, "{}")
	})
	mux.HandleFunc("/api", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization-Login") != "test" || r.Header.Get("Authorization-Password") != "test" {
			http.Error(w, "credentials", 401)
			return
		}
		switch r.Method {
		case "GET":
			fmt.Fprint(w, `{"items":[{"CYCLE_ID":"N1","DATE_FROM":"01.12.2026","DATE_TO":"03.12.2026","COURSES":"42, 42, 43"}]}`)
		case "PUT":
			n := r.URL.Query().Get("application_number")
			if n != "42" && n != "43" {
				http.Error(w, "number", 400)
				return
			}
			record("put " + n)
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
	run := processRun{ctx: context.Background()}
	err = rod.Try(func() {
		p.login(server.URL, cfg)
		// Simulate the first pointer event being lost while the menu redraws.
		p.page.MustEval(`() => document.querySelector('.c-main-menu').addEventListener(
			'mousedown', event => event.stopImmediatePropagation(), {capture:true, once:true})`)
		skipped := cycles[0]
		skipped.ID, skipped.Numbers = "N0", []string{"41"}
		p.process(skipped, a, run)
		if p.page.MustEval("() => opened.join(',')").Str() != applicationsRegistry {
			t.Fatal("цикл с отклонённой заявкой открыл реестр результатов")
		}
		p.process(cycles[0], a, run)
		p.process(cycles[0], a, run)
	})
	if err != nil {
		t.Fatalf("%s: %v", p.action, err)
	}
	want := []string{"app 41", "app 42", "put 42", "app 43", "put 43", "app 42", "put 42", "app 43", "put 43"}
	mu.Lock()
	got := slices.Clone(events)
	mu.Unlock()
	if !slices.Equal(got, want) {
		t.Fatalf("порядок обработки %v, ожидался %v", got, want)
	}
	if !p.page.MustEval("() => opened.length===2 && opened[1]===results && !detail && !tabs.get(results).detail").Bool() {
		t.Fatal("ожидались два открытия через меню и возврат обеих вкладок к спискам")
	}
	if reports.Load() != 4 || p.counts["Заявки: подтверждены сейчас"] != 2 || p.counts["Результаты: подтверждены сейчас"] != 2 || p.counts["Результаты: уже подтверждены"] != 2 {
		t.Fatalf("PUT: %d, итоги: %v", reports.Load(), p.counts)
	}
	t.Run("нет лицензии до и после согласия", func(t *testing.T) {
		p := portal{page: browser.MustPage(), timeout: 5 * time.Second, counts: map[string]int{}}
		defer p.page.MustClose()
		p.login(server.URL, cfg)
		licenseAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := r.URL.Query().Get("application_numbers")
			if r.Method != "POST" || r.Header.Get("Authorization-Login") != "test" || r.Header.Get("Authorization-Password") != "test" {
				t.Error("неверный метод или авторизация")
			}
			record("license " + n)
			switch n {
			case "NMOS-001-2026":
				fmt.Fprint(w, `{"success":true,"processed":["NMOS-001-2026"]}`)
			case "NMOS-002-2026":
				fmt.Fprint(w, `{"success":true,"already_set":["NMOS-002-2026"]}`)
			default:
				t.Errorf("лишний запрос по заявке %q", n)
				http.Error(w, "number", 400)
			}
		}))
		defer licenseAPI.Close()
		local := cfg
		local.NoLicenseURL = licenseAPI.URL
		batch := cycles[0]
		batch.Numbers = []string{"NMOS-001-2026", "NMOS-002-2026", "42"}
		p.page.MustEval(`() => {
			const original = confirmApplication;
			confirmApplication = () => {
				if (number === '42') licenseWarning('NMOS-002-2026');
				original();
			};
		}`)
		p.process(batch, newAPI(local), processRun{ctx: context.Background(), onReported: func(n string) { record("refresh " + n) }})
		mu.Lock()
		defer mu.Unlock()
		expected := []string{
			"app NMOS-001-2026", "license NMOS-001-2026", "refresh NMOS-001-2026",
			"app NMOS-002-2026", "license NMOS-002-2026", "refresh NMOS-002-2026",
			"app 42", "put 42", "refresh 42",
		}
		if !slices.Equal(events[len(want):], expected) {
			t.Fatalf("порядок запросов %v", events[len(want):])
		}
	})
	t.Run("чужой номер в диалоге", func(t *testing.T) {
		before := reports.Load()
		p.page.MustEval("() => { confirmed.delete('42'); confirmationNumber = '99'; }")
		p.openCycle(cycles[0], applicationsRegistry, "Просмотр заявок на циклы")
		p.timeout = 1500 * time.Millisecond
		err := rod.Try(func() { p.application("42") })
		if err == nil || !p.page.MustEval(script("Boolean(dialog(a)) && !confirmed.has('42')"), applicationDialog).Bool() || reports.Load() != before {
			t.Fatal("обработка должна остановиться на открытом диалоге без изменения заявки")
		}
	})
	t.Run("остановка во время отправки результата", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		mux := http.NewServeMux()
		mux.HandleFunc("PUT /", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("application_number") != "42" {
				t.Error("после остановки запущена следующая заявка")
			}
			cancel()
			fmt.Fprint(w, `{"success":true}`)
		})
		mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"items":[{"CYCLE_ID":"N1","DATE_FROM":"01.12.2026","DATE_TO":"03.12.2026","COURSES":"43"}]}`)
		})
		apiServer := httptest.NewServer(mux)
		defer apiServer.Close()
		cfg.AppsURL, cfg.ResultsURL = apiServer.URL, apiServer.URL
		a := newAPI(cfg)
		p := portal{page: browser.MustPage(), timeout: 5 * time.Second, counts: map[string]int{}}
		defer p.page.MustClose()
		p.login(server.URL, cfg)
		window := &inboxWindow{}
		var reported []string
		p.process(cycles[0], a, processRun{ctx: ctx, onReported: func(number string) {
			reported = append(reported, number)
			fresh, err := a.cycles()
			if err != nil {
				t.Fatal(err)
			}
			if err := window.setCycles(fresh); err != nil {
				t.Fatal(err)
			}
		}})
		if !slices.Equal(reported, []string{"42"}) || window.state.Count != 1 || window.state.Rows[0][0] != "43" {
			t.Fatalf("обработаны %v, в списке %v", reported, window.state.Rows)
		}
	})

	t.Run("кнопка остановки и обновление таблицы", func(t *testing.T) {
		page := browser.MustPage()
		defer page.MustClose()
		page.MustEvalOnNewDocument(`{
			window.messages = [];
			window.chrome ??= {};
			window.chrome.webview = {postMessage: action => window.messages.push(action)};
		}`)
		html := strings.NewReplacer("/* REGISTRY_CSS */", registryCSS, "/* REGISTRY_JS */", registryJS).Replace(registryHTML)
		view := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, html)
		}))
		defer view.Close()
		page.MustNavigate(view.URL).MustWaitLoad()
		state := registryState{Phase: "processing"}
		state.display(cycles)
		render := func() { page.MustEval("s => window.registry.render(s)", state) }
		render()
		page.MustElement("#query").MustInput("43")
		page.MustElement("#stop").MustClick()
		if !page.MustEval("() => messages.at(-1)==='stop' && !document.querySelector('#applications').hidden").Bool() {
			t.Fatal("кнопка остановки")
		}
		state.display([]cycle{{ID: "N1", Numbers: []string{"43"}}})
		state.Phase = "stopping"
		render()
		if !page.MustEval("() => byId('stop').disabled && byId('refresh').disabled && query.value==='43' && tbody.rows.length===1 && byId('total').textContent==='1'").Bool() {
			t.Fatal("обновление таблицы при остановке")
		}
		state.Phase, state.CanProcess = "stopped", true
		render()
		if !page.MustEval("() => byId('stop').hidden && !byId('start').disabled && !byId('refresh').disabled").Bool() {
			t.Fatal("повторный запуск недоступен")
		}
	})

}

func TestNoLicenseRequiresAcknowledgement(t *testing.T) {
	for _, body := range []string{
		`{"success":true,"not_found":["42"]}`,
		`{"success":false,"processed":["42"]}`,
		`{"success":true,"already_set":["43"]}`,
		`{"success":true}`, "invalid",
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, body)
		}))
		a := newAPI(settings{NoLicenseURL: server.URL, Login: "test", APIKey: "test"})
		err := a.reportNoLicense("42")
		server.Close()
		if err == nil {
			t.Errorf("ответ ошибочно принят: %s", body)
		}
	}
}
