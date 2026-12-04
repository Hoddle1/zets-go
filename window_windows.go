package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"runtime"
	"strings"
	"sync"
	"time"

	"context"
	"github.com/lxn/walk"
	ui "github.com/lxn/walk/declarative"
	"github.com/wailsapp/go-webview2/pkg/edge"
)

//go:generate go run github.com/akavel/rsrc@v0.10.2 -manifest zets.manifest -arch amd64 -o manifest_windows_amd64.syso

//go:embed desktop/registry.html
var registryHTML string

//go:embed desktop/registry.css
var registryCSS string

//go:embed desktop/registry.js
var registryJS string

type registryState struct {
	Rows                   [][5]string
	Count, Records         int
	Updated, Status, Phase string
	CanProcess             bool
}

func (s *registryState) display(cycles []cycle) {
	s.Rows = nil
	s.Count = 0
	s.Records = len(cycles)
	s.Updated = time.Now().Format("15:04")
	for _, c := range cycles {
		id := c.ID
		if strings.TrimSpace(id) == "" {
			id = "Не указан"
		}
		direction := "—"
		for _, cab := range cabinets {
			if strings.HasPrefix(strings.ToUpper(c.ID), cab.prefix) {
				direction = cab.name
				break
			}
		}
		numbers := c.Numbers
		s.Count += len(numbers)
		if len(numbers) == 0 {
			numbers = []string{"Номер не указан"}
		}
		for _, number := range numbers {
			s.Rows = append(s.Rows, [5]string{number, id, direction, c.From, c.To})
		}
	}
}

type inboxWindow struct {
	window             *walk.MainWindow
	view               *edge.Chromium
	state              registryState
	update             updateInfo
	installing         bool
	cancelUpdate       context.CancelFunc
	stopRun            context.CancelFunc
	closeAfterDownload bool
	journal            []string
	groups             map[string][]cycle
	api                api
	dir                string
	started            bool
	mu                 sync.Mutex
	closed             bool
}

func (w *inboxWindow) emit(method string, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	w.view.Eval("window.registry." + method + "(" + string(data) + ")")
}
func (w *inboxWindow) status(phase, message string) {
	w.state.Phase, w.state.Status = phase, message
	w.emit("render", w.state)
}
func (w *inboxWindow) Write(data []byte) (int, error) {
	line := strings.TrimRight(string(data), "\r\n")
	w.post(func() { w.journal = append(w.journal, line); w.emit("appendLog", line) })
	return len(data), nil
}
func (w *inboxWindow) post(fn func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.closed {
		w.window.Synchronize(fn)
	}
}

func (w *inboxWindow) load() {
	if w.installing || w.state.Phase == "loading" || w.stopRun != nil {
		return
	}
	w.groups = nil
	w.state.CanProcess = false
	w.status("loading", "Загружаю заявки из API…")
	log.Print("Запрашиваю список заявок.")
	go func() {
		cfg, dir, err := loadSettings()
		var cycles []cycle
		a := newAPI(cfg)
		if err == nil {
			cycles, err = a.cycles()
		}
		w.post(func() {
			if err != nil {
				log.Printf("Ошибка загрузки: %v", err)
				w.status("error", "Не удалось загрузить список. Подробности в журнале. Нажмите «Обновить список», чтобы повторить.")
				return
			}
			w.api, w.dir = a, dir
			err = w.setCycles(cycles)
			log.Printf("Загружено заявок: %d. Записей API: %d.", w.state.Count, len(cycles))
			if err != nil {
				log.Print(err)
				w.status("error", err.Error())
				return
			}
			if len(cycles) == 0 {
				w.status("empty", "API вернул пустой список заявок.")
				return
			}
			w.state.CanProcess = true
			w.status("ready", "Список готов к обработке.")
		})
	}()
}

func (w *inboxWindow) setCycles(cycles []cycle) error {
	w.state.display(cycles)
	groups, err := groupCycles(cycles)
	w.groups = groups
	return err
}

func (w *inboxWindow) stop() {
	if w.stopRun == nil || w.state.Phase == "stopping" {
		return
	}
	w.stopRun()
	w.status("stopping", "Остановка запрошена. Завершаю текущую операцию…")
}

func (w *inboxWindow) refreshAfterReport(a api, number string) {
	cycles, refreshErr := a.cycles()
	w.post(func() {
		if refreshErr == nil {
			refreshErr = w.setCycles(cycles)
		}
		if refreshErr != nil {
			w.groups = nil
			log.Printf("Заявка %s обработана. Ошибка обновления списка: %v", number, refreshErr)
		}
		if w.state.Phase == "stopping" {
			w.emit("render", w.state)
		} else if refreshErr != nil {
			w.status("processing", "Обработка продолжается. Не удалось обновить список из API.")
		} else {
			w.status("processing", fmt.Sprintf("Заявка %s обработана. В списке %d.", number, w.state.Count))
		}
	})
}

func (w *inboxWindow) process() {
	if !w.state.CanProcess || len(w.groups) == 0 || w.installing || w.stopRun != nil {
		return
	}
	w.state.CanProcess = false
	ctx, cancel := context.WithCancel(context.Background())
	w.stopRun = cancel
	groups, a, dir := w.groups, w.api, w.dir
	w.status("processing", "Идёт обработка заявок на портале…")
	// Process the original batch while showing the latest list from the API.
	go func() {
		defer cancel()
		err := processGroups(groups, a, dir, processRun{ctx: ctx, onReported: func(number string) {
			w.refreshAfterReport(a, number)
		}, onBrowserError: func(err error) {
			done := make(chan struct{})
			w.post(func() {
				walk.MsgBox(w.window, "Обработка остановлена", fmt.Sprintf("%v\r\n\r\nНажмите OK, чтобы закрыть браузер.", err), walk.MsgBoxIconError)
				close(done)
			})
			<-done
		}})
		w.post(func() {
			w.stopRun = nil
			w.state.CanProcess = len(w.groups) > 0 && w.state.Count > 0
			message := "Обработка завершена."
			phase := "done"
			if errors.Is(err, context.Canceled) {
				message, phase = "Обработка остановлена.", "stopped"
			} else if err != nil {
				w.state.CanProcess = false
				log.Print(err)
				w.status("error", "Обработка остановлена. Подробности в журнале.")
				return
			}
			if w.groups == nil {
				message += " Обновите список из API."
			}
			w.status(phase, message)
		})
	}()
}

func runWindow() error {
	appIcon, err := walk.NewIconFromResourceId(1)
	if err != nil {
		return fmt.Errorf("загрузка иконки: %w", err)
	}
	defer appIcon.Dispose()

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w := &inboxWindow{view: edge.NewChromium()}
	var host *walk.Composite
	form := ui.MainWindow{
		AssignTo: &w.window, Title: "Зеты — реестр заявок", Size: ui.Size{Width: 1080, Height: 720}, MinSize: ui.Size{Width: 740, Height: 460},
		Layout: ui.VBox{MarginsZero: true, SpacingZero: true}, Children: []ui.Widget{ui.Composite{AssignTo: &host, Layout: ui.VBox{MarginsZero: true}}},
		Icon: appIcon,
	}
	if err := form.Create(); err != nil {
		return err
	}
	w.view.SetErrorCallback(func(err error) { walk.MsgBox(w.window, "Ошибка WebView2", err.Error(), walk.MsgBoxIconError) })
	w.view.MessageCallback = func(action string, _ *edge.ICoreWebView2, args *edge.ICoreWebView2WebMessageReceivedEventArgs) {
		origin, err := args.GetSource()
		if err != nil || origin != "about:blank" {
			return
		}
		switch action {
		case "ready":
			if w.started {
				w.emit("render", w.state)
				w.emit("restoreLog", w.journal)
				w.emit("showUpdate", w.update)
				return
			}
			w.started = true
			w.load()
			w.checkUpdates()
		case "checkUpdates":
			w.checkUpdates()
		case "installUpdate":
			w.installUpdate()
		case "refresh":
			w.load()
		case "stop":
			w.stop()
		case "process":
			w.process()
		}
	}
	if !w.view.Embed(uintptr(host.Handle())) {
		return fmt.Errorf("не удалось открыть Microsoft Edge WebView2 Runtime")
	}
	defer w.view.ShuttingDown()
	if s, err := w.view.GetSettings(); err == nil {
		s.PutAreDefaultContextMenusEnabled(false)
		s.PutIsStatusBarEnabled(false)
		s.Release()
	}
	w.view.AllowExternalDrag(false)
	host.SizeChanged().Attach(w.view.Resize)
	w.view.Resize()
	w.window.Closing().Attach(func(cancel *bool, _ walk.CloseReason) {
		if w.cancelUpdate != nil {
			*cancel = true
			w.closeAfterDownload = true
			w.cancelUpdate()
			return
		}
		if w.stopRun != nil && walk.MsgBox(w.window, "Закрыть Zets?", "Обработка ещё идёт. Завершить программу?", walk.MsgBoxYesNo|walk.MsgBoxIconQuestion|walk.MsgBoxDefButton2) != walk.DlgCmdYes {
			*cancel = true
			return
		}
		w.mu.Lock()
		w.closed = true
		w.mu.Unlock()
	})
	prev := log.Writer()
	log.SetOutput(io.MultiWriter(prev, w))
	defer log.SetOutput(prev)
	page := strings.NewReplacer("/* REGISTRY_CSS */", registryCSS, "/* REGISTRY_JS */", registryJS).Replace(registryHTML)
	w.view.NavigateToString(page)
	w.window.Run()
	return nil
}
