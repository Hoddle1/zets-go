package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/go-rod/rod/lib/utils"
)

//go:embed locators.js
var locators string

type portal struct {
	page    *rod.Page
	timeout time.Duration
	counts  map[string]int
	action  string
}

// Expressions come from the workflow. Values from the API are always passed as CDP arguments.
func script(expression string) string {
	return "(a,b,c,d) => {\n" + locators + "\nreturn (" + expression + ");\n}"
}
func (p *portal) element(expr string, args ...any) *rod.Element {
	p.action = fmt.Sprint(expr, " ", args)
	return p.page.Timeout(p.timeout).MustElementByJS(script("("+expr+") ?? null"), args...)
}
func (p *portal) wait(expr string, args ...any) {
	p.action = fmt.Sprint(expr, " ", args)
	page := p.page.Timeout(p.timeout)
	defer page.CancelTimeout()
	page.MustWait(script("Boolean("+expr+")"), args...)
}
func (p *portal) idle()                          { p.wait("idle()") }
func (p *portal) click(expr string, args ...any) { p.element(expr, args...).MustClick() }
func fill(el *rod.Element, value string)         { el.MustSelectAllText().MustInput(value) }

func buttonRPC(req *proto.NetworkRequest) bool {
	u, err := url.Parse(req.URL)
	if err != nil || req.Method != "POST" || !strings.Contains(u.Path, "/UIDL") {
		return false
	}
	body := []byte(req.PostData)
	if len(body) == 0 {
		var buf bytes.Buffer
		for _, part := range req.PostDataEntries {
			if part != nil {
				buf.Write(part.Bytes)
			}
		}
		body = buf.Bytes()
	}
	var payload struct {
		RPC [][]json.RawMessage `json:"rpc"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return false
	}
	for _, rpc := range payload.RPC {
		if len(rpc) >= 3 && string(rpc[1]) == `"com.vaadin.shared.ui.button.ButtonServerRpc"` && string(rpc[2]) == `"click"` {
			return true
		}
	}
	return false
}

// Subscribe before the click. Field changes and heartbeats use the same UIDL endpoint.
func (p *portal) submit(expr string, args ...any) {
	el := p.element(expr, args...)
	page := p.page.Timeout(p.timeout)
	defer page.CancelTimeout()
	var target proto.NetworkRequestID
	var status int
	var finished bool
	var failure string
	wait := page.EachEvent(func(e *proto.NetworkRequestWillBeSent) {
		if target == "" && buttonRPC(e.Request) {
			target = e.RequestID
		}
	}, func(e *proto.NetworkResponseReceived) {
		if target == e.RequestID {
			status = e.Response.Status
		}
	},
		func(e *proto.NetworkLoadingFinished) bool { finished = target == e.RequestID; return finished },
		func(e *proto.NetworkLoadingFailed) bool {
			if target != e.RequestID {
				return false
			}
			failure = e.ErrorText
			return true
		})
	el.MustClick()
	wait()
	if !finished || status < 200 || status >= 300 {
		panic(fmt.Errorf("нет успешного ответа на нажатие кнопки (HTTP %d) %s", status, failure))
	}
	p.idle()
}
func (p *portal) search(number string) {
	field := p.element("numberField()")
	fill(field, number)
	field.MustBlur()
	p.idle()
	p.element("only(all(document,'.filter-search-button').filter(visible))").MustEval(`() => this.click()`)
	p.idle()
}

const registries = "menu(false,'Реестры')"

func (p *portal) login(address string, s settings) {
	p.page.Timeout(p.timeout).MustNavigate(address)
	p.wait("visible(document.querySelector('#username')) || " + registries)
	if !p.page.MustEval(script("Boolean(" + registries + ")")).Bool() {
		p.page.Timeout(p.timeout).MustWaitLoad()
		fill(p.element("document.querySelector('#username')"), s.Username)
		fill(p.element("document.querySelector('#password')"), s.Password)
		p.click("document.querySelector('#loginBtn')")
		p.wait(registries + " || loginError()")
		if msg := p.page.MustEval(script(registries + " ? '' : loginError()")).Str(); msg != "" {
			panic(fmt.Errorf("вход: %s", msg))
		}
	}
	expected, _ := url.Parse(address)
	actual, err := url.Parse(p.page.MustInfo().URL)
	if err != nil || actual.Hostname() != expected.Hostname() {
		panic(fmt.Errorf("после входа открыт другой кабинет"))
	}
}

// Use viewport CSS coordinates for Vaadin's delegated menu events.
func (p *portal) clickMenu(popup bool, caption string) {
	page := p.page.Timeout(p.timeout)
	defer page.CancelTimeout()
	p.action = fmt.Sprintf("Нажатие пункта меню «%s»", caption)
	var point proto.Point
	err := utils.Retry(page.GetContext(), rod.DefaultSleeper(), func() (bool, error) {
		value, err := page.Eval(script("menuPoint(a,b)"), popup, caption)
		if err != nil {
			return false, err
		}
		if value.Value.Nil() {
			return false, nil
		}
		point = proto.Point{X: value.Value.Get("x").Num(), Y: value.Value.Get("y").Num()}
		if err := page.Mouse.MoveTo(point); err != nil {
			return false, err
		}
		// Moving the pointer may relayout a Vaadin menu. Check the target again.
		hit, err := page.Eval(script("menu(a,b)?.contains(document.elementFromPoint(c,d)) === true"), popup, caption, point.X, point.Y)
		if err != nil {
			return false, err
		}
		return hit.Value.Bool(), nil
	})
	if err != nil {
		panic(fmt.Errorf("не удалось навести указатель на «%s»: %w", caption, err))
	}
	if err := page.Mouse.Click(proto.InputMouseButtonLeft, 1); err != nil {
		panic(err)
	}
}

func (p *portal) openRegistry(registry string) {
	const submenu = "menu(true,a)"
	if !p.page.MustEval(script("Boolean(menu(true,a))"), registry).Bool() {
		p.idle()
		log.Print("Раскрываю меню «Реестры».")
		p.clickMenu(false, "Реестры")
		p.retryMenuClick("Boolean("+submenu+")", registry, false, "Реестры")
	}
	log.Printf("Выбираю «%s».", registry)
	p.clickMenu(true, registry)
	p.retryMenuClick("!"+submenu, registry, true, registry)
	p.idle()
}

// A redraw can discard pointer input. Retry navigation once, only if the
// expected transition is still missing after Vaadin has settled.
func (p *portal) retryMenuClick(expected, registry string, popup bool, caption string) {
	first := p.page.Timeout(min(2*time.Second, p.timeout))
	err := first.Wait(rod.Eval(script(expected), registry))
	first.CancelTimeout()
	if err == nil {
		return
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		panic(err)
	}
	p.idle()
	if !p.page.MustEval(script(expected), registry).Bool() {
		log.Printf("Меню ещё не переключилось. Повторяю нажатие «%s».", caption)
		p.clickMenu(popup, caption)
	}
	p.wait(expected, registry)
}
func (p *portal) switchTab(registry string) {
	const selected = "workspaceTab(a)?.getAttribute('aria-selected') === 'true'"
	if !p.page.MustEval(script(selected), registry).Bool() {
		log.Printf("Переключаюсь на вкладку «%s»", registry)
		p.click("workspaceTab(a)?.querySelector('.v-captiontext')", registry)
		p.wait(selected, registry)
	}
	p.idle()
}

func (p *portal) openCycle(c cycle, registry, action string) {
	if len(c.Numbers) == 0 {
		panic(fmt.Errorf("у цикла %s нет номеров заявок", c.ID))
	}
	if !p.page.MustEval(script("Boolean(workspaceTab(a))"), registry).Bool() {
		p.openRegistry(registry)
		p.wait("workspaceTab(a)", registry)
	}
	p.switchTab(registry)
	p.wait("table('Номер программы')")
	p.search(c.Numbers[0])
	p.click("cycleCell(a,b,c)", c.From, c.To, c.ID)
	p.idle()
	p.clickPanelButton(action)
	header := "Статус заявки"
	if registry == resultsRegistry {
		header = "Результат обучения"
	}
	p.wait("table(a)", header)
}

func (p *portal) backToRegistry(registry string) {
	p.switchTab(registry)
	p.element("button(only(all(document,'.c-breadcrumbs').filter(visible)),a)", registry).MustEval(`() => this.click()`)
	p.idle()
	p.wait("table('Номер программы')")
}

func (p *portal) count(label string) { p.counts[label]++; log.Print(label) }
