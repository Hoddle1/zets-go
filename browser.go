package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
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
	p.submit("only(all(document,'.filter-search-button').filter(visible))")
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

func (p *portal) openCycle(c cycle, registry, action string) {
	if len(c.Numbers) == 0 {
		panic(fmt.Errorf("у цикла %s нет номеров заявок", c.ID))
	}
	if !p.page.MustEval(script("Boolean(menu(true,a))"), registry).Bool() {
		p.click(registries)
	}
	p.click("menu(true,a)", registry)
	p.wait("!menu(true,a)", registry)
	p.idle()
	p.search(c.Numbers[0])
	p.click("cycleCell(a,b,c)", c.From, c.To, c.ID)
	p.click("button(panel('Номер программы'),a)", action)
}

func (p *portal) count(label string) { p.counts[label]++; log.Print(label) }
