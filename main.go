package main

import (
	"bufio"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
)

type cabinet struct{ prefix, name, address string }

var cabinets = []cabinet{
	{"N", "НМД", "https://nmd.edu.rosminzdrav.ru/"},
	{"S", "СПО", "https://spo.edu.rosminzdrav.ru/"},
	{"V", "ВО", "https://vo.edu.rosminzdrav.ru/"},
}

func runDirection(cab cabinet, cycles []cycle, a api, dir string, onBrowserError func(error)) error {
	log.Printf("%s: начинаю обработку, циклов %d", cab.name, len(cycles))
	started := time.Now()
	l := launcher.New().Headless(false).Set("start-maximized")
	bundled := filepath.Join(dir, "browser", "chrome.exe")
	if info, err := os.Stat(bundled); err == nil && !info.IsDir() {
		l.Bin(bundled)
	} else if bin, ok := launcher.LookPath(); ok {
		l.Bin(bin)
	}
	endpoint, err := l.Launch()
	if err != nil {
		return err
	}
	defer l.Cleanup()
	defer l.Kill()
	browser := rod.New().NoDefaultDevice().ControlURL(endpoint)
	if err = browser.Connect(); err != nil {
		return err
	}
	defer browser.Close()
	p := portal{timeout: a.cfg.timeout(), counts: map[string]int{}}
	err = rod.Try(func() {
		p.page = browser.MustPage()
		p.login(cab.address, a.cfg)
		for _, c := range cycles {
			p.process(c, a)
		}
	})
	if err != nil {
		log.Printf("%s: выполнение остановлено (%s): %v", cab.name, p.action, err)
		onBrowserError(err)
	}
	log.Printf("%s: время обработки %s", cab.name, time.Since(started).Round(time.Second))
	var labels []string
	for k := range p.counts {
		labels = append(labels, k)
	}
	sort.Strings(labels)
	for _, k := range labels {
		log.Printf("%s: %d", k, p.counts[k])
	}
	return err
}
func groupCycles(cycles []cycle) (map[string][]cycle, error) {
	groups := map[string][]cycle{}
	for i, c := range cycles {
		if strings.TrimSpace(c.ID) == "" {
			return nil, fmt.Errorf("API заявок: запись %d из %d (items[%d]): пустой CYCLE_ID. DATE_FROM=%q, DATE_TO=%q, номера заявок (COURSES)=%q", i+1, len(cycles), i, c.From, c.To, strings.Join(c.Numbers, ", "))
		}
		prefix := strings.ToUpper(c.ID[:1])
		if prefix != "N" && prefix != "S" && prefix != "V" {
			return nil, fmt.Errorf("API заявок: items[%d].CYCLE_ID=%q — неизвестное направление цикла", i, c.ID)
		}
		groups[prefix] = append(groups[prefix], c)
	}
	return groups, nil
}

func processGroups(groups map[string][]cycle, a api, dir string, onBrowserError func(error)) error {
	if a.cfg.Username == "" || a.cfg.Password == "" {
		return fmt.Errorf("заполните username и password в settings.json")
	}
	for _, cab := range cabinets {
		if rows := groups[cab.prefix]; len(rows) > 0 {
			if err := runDirection(cab, rows, a, dir, onBrowserError); err != nil {
				return err
			}
		}
	}
	log.Print("Обработка всех направлений завершена.")
	return nil
}
func runConsole(checkOnly bool) error {
	cfg, dir, err := loadSettings()
	if err != nil {
		return err
	}
	a := newAPI(cfg)
	cycles, err := a.cycles()
	if err != nil {
		return err
	}
	groups, err := groupCycles(cycles)
	if err != nil {
		return err
	}
	if len(cycles) == 0 {
		log.Print("Заявок нет.")
		return nil
	}
	if checkOnly {
		log.Printf("Проверено записей: %d. У всех циклов указан номер с известным префиксом.", len(cycles))
		return nil
	}
	return processGroups(groups, a, dir, func(error) {
		fmt.Print("Нажмите Enter, чтобы закрыть браузер…")
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	})
}
func main() {
	log.SetFlags(log.Ltime)
	checkCycles := flag.Bool("check-cycles", false, "проверить номера циклов в ответе API без обработки заявок")
	process := flag.Bool("process", false, "запустить обработку сразу, в консоли")
	flag.Parse()
	var err error
	if *checkCycles || *process {
		err = runConsole(*checkCycles)
	} else {
		err = runWindow()
	}
	if err != nil {
		log.Print(err)
		os.Exit(1)
	}
}
