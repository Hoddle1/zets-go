package main

import (
	"fmt"
	"log"
	"strings"
)

const (
	applicationsRegistry = "Циклы ПК: заявки"
	resultsRegistry      = "Циклы ПК: заявки и результаты обучения"
	applicationDialog    = "Соглашение на подтверждение заявок"
	resultDialog         = "Подтверждение внесения результатов"
	applicationCell      = "cell('Статус заявки',a,b)"
	selectedStatus       = "cell('Статус заявки',a,'Статус заявки',true)"
	resultCell           = "cell('Результат обучения',a,b)"
	resultPanel          = "panel('Результат обучения')"
	confirmedStatus      = "подтверждена образовательной организацией"
)

func normalize(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
func eligible(s string) bool {
	return s == "сформирована специалистом" || s == "одобрена работодателем"
}

type applicationOutcome int

const (
	applicationSkipped applicationOutcome = iota
	applicationConfirmed
	applicationNoLicense
)

func (p *portal) application(number string) applicationOutcome {
	p.search(number)

	status := normalize(p.element(applicationCell, number, "Статус заявки").MustText())
	log.Printf("Заявка %s, статус «%s»", number, status)

	const confirm = `Array.from(document.querySelectorAll('.c-buttons-panel .v-button'))
        .find(el =>
            el.getClientRects().length > 0 &&
            !el.classList.contains('v-disabled') &&
            el.querySelector('.v-button-caption')?.textContent.trim() === 'Подтвердить заявки'
        )`

	// Выбираем строку заявки
	if eligible(status) {
		p.click(applicationCell, number, "Номер заявки")
		p.idle()
		p.wait(selectedStatus, number)
		p.wait(confirm)

		status = normalize(p.element(selectedStatus, number).MustText())
	}

	// Проверяем текущий статус
	if status == confirmedStatus {
		p.count("Заявки: уже подтверждены")
		return applicationConfirmed
	}

	if !eligible(status) {
		p.count("Заявки: пропущены по статусу")
		return applicationSkipped
	}

	// Нажимаем кнопку «Подтвердить заявки»
	log.Print("Нажимаю «Подтвердить заявки»")

	p.wait(confirm)
	p.page.MustEval(script("watchLicenseNotice(a)"), number)
	defer p.page.Eval(`() => {
		window.zetsLicenseNotice?.observer.disconnect();
		delete window.zetsLicenseNotice;
	}`)
	p.page.MustEval(script("(" + confirm + ").click()"))
	p.idle()

	// Ожидаем появления окна подтверждения
	log.Print("Ожидаю окно подтверждения")

	p.wait(
		"window.zetsLicenseNotice.matched || JSON.stringify(all(dialog(a),'.v-label b').map(text)) === JSON.stringify(['ВНИМАНИЕ!','1',b])",
		applicationDialog,
		number,
	)
	if p.page.MustEval("() => window.zetsLicenseNotice.matched").Bool() {
		return applicationNoLicense
	}

	// Ищем кнопку «Да» внутри нужного окна
	const yesButton = `Array.from(dialog(a)?.querySelectorAll('.v-button') || [])
        .filter(el =>
            el.getClientRects().length > 0 &&
            !el.classList.contains('v-disabled') &&
            el.querySelector('.v-button-caption')?.textContent.trim() === 'Да'
        )`

	p.wait("("+yesButton+").length === 1", applicationDialog)

	// Нажимаем кнопку «Да»
	log.Print("Нажимаю «Да»")

	p.page.MustEval(
		script("("+yesButton+")[0].click()"),
		applicationDialog,
	)

	p.idle()

	// Ожидаем закрытия окна
	p.wait("!dialog(a)", applicationDialog)

	// Ожидаем изменения статуса заявки
	p.wait(
		"window.zetsLicenseNotice.matched || text(cell('Статус заявки',a,'Статус заявки')) && text(cell('Статус заявки',a,'Статус заявки')).toLowerCase() !== b",
		number,
		status,
	)
	if p.page.MustEval("() => window.zetsLicenseNotice.matched").Bool() {
		return applicationNoLicense
	}

	status = normalize(p.element(applicationCell, number, "Статус заявки").MustText())

	// Проверяем результат подтверждения
	if eligible(status) {
		panic(fmt.Errorf(
			"подтверждение заявки %s не завершено: %s",
			number,
			status,
		))
	}

	if status == confirmedStatus {
		p.count("Заявки: подтверждены сейчас")
		return applicationConfirmed
	}

	log.Printf(
		"Заявка %s пропущена после смены статуса на «%s»",
		number,
		status,
	)

	return applicationSkipped
}

var marks = []struct{ caption, value string }{
	{"Посещаемость, %", "100"}, {"Тестирование, %", "100"}, {"Тестирование, оценка", "5"},
}

func (p *portal) result(number string) bool {
	p.search(number)
	const flag = "cell('Результат обучения',a,'Результат подтверждён')"
	el := p.element(flag, number)
	if el.MustEval("() => this.classList.contains('boolean-cell-true') || this.innerText.trim().toLowerCase()==='да'").Bool() {
		p.count("Результаты: уже подтверждены")
		return true
	}
	if normalize(p.element(resultCell, number, "Статус").MustText()) != confirmedStatus {
		p.count("Результаты: пропущены по статусу")
		return false
	}
	const resultInput = "cell('Результат обучения',a,'Результат обучения')?.querySelector('.v-filterselect-input')"
	p.wait(resultInput, number)
	if !p.page.MustEval(script("successful("+resultInput+"?.value)"), number).Bool() {
		const dropdown = "cell('Результат обучения',a,'Результат обучения')?.querySelector('.v-filterselect:not(.v-disabled) .v-filterselect-button')"

		log.Printf("Открываю список результатов заявки %s", number)

		p.wait(dropdown, number)
		p.page.MustEval(script("("+dropdown+").click()"), number)

		const option = `Array.from(document.querySelectorAll(
        '.v-filterselect-suggestpopup .gwt-MenuItem'
    ))
    .find(el =>
        visible(el) &&
        successful(text(el))
    )`

		log.Print("Выбираю результат обучения")

		p.wait(option)
		p.page.MustEval(script("(" + option + ").click()"))

		p.idle()
	}
	const editor = resultCell + "?.querySelector('input.v-textfield')"
	for _, m := range marks {
		input := p.element(editor, number, m.caption)
		fill(input, m.value)
		input.MustBlur()
		p.idle()
	}
	p.clickPanelButton("Сохранить")
	p.search(number)
	p.wait("successful("+resultInput+"?.value)", number)
	for _, m := range marks {
		p.wait("new RegExp('^'+c+'(?:[.,]0+)?$').test("+editor+"?.value)", number, m.caption, m.value)
	}
	p.clickPanelButton("Подтвердить внесение результатов")
	p.wait("text(only(all(dialog(a),'.v-label'))) === 'Вы действительно хотите подтвердить внесение результатов?'", resultDialog)
	const yesButton = `Array.from(dialog(a)?.querySelectorAll('.v-button') || [])
    .filter(el =>
        el.getClientRects().length > 0 &&
        !el.classList.contains('v-disabled') &&
        el.querySelector('.v-button-caption')?.textContent.trim() === 'Да'
    )`

	p.wait("("+yesButton+").length === 1", resultDialog)
	p.page.MustEval(script("("+yesButton+")[0].click()"), resultDialog)
	p.idle()
	p.wait("!dialog(a)", resultDialog)
	p.wait(flag+"?.classList.contains('boolean-cell-true') && text("+flag+").toLowerCase()==='да'", number)
	p.count("Результаты: подтверждены сейчас")
	return true
}
func (p *portal) process(c cycle, a api, run processRun) {
	log.Printf("Цикл %s, %s — %s", c.ID, c.From, c.To)
	// Navigation before the first application can be interrupted immediately.
	page := p.page
	defer func() { p.page = page }()
	p.page = page.Context(run.ctx)
	p.openCycle(c, applicationsRegistry, "Просмотр заявок на циклы")
	p.page = page
	resultsOpened := false
	for i, number := range c.Numbers {
		if run.ctx.Err() != nil {
			return
		}
		log.Printf("Заявка %d/%d: %s", i+1, len(c.Numbers), number)
		p.switchTab(applicationsRegistry)
		switch p.application(number) {
		case applicationSkipped:
			continue
		case applicationNoLicense:
			log.Printf("Пропускаю заявку %s. Портал не нашёл сведения о лицензии ДПО.", number)
			if err := a.reportNoLicense(number); err != nil {
				log.Printf("Не удалось передать в API отсутствие лицензии для заявки %s: %v", number, err)
				p.count("Лицензии: ошибки отправки в API")
				continue
			}
			p.count("Лицензии: отметка подтверждена API")
			if run.onReported != nil {
				run.onReported(number)
			}
			continue
		}
		if resultsOpened {
			p.switchTab(resultsRegistry)
		} else {
			// A skipped application may be absent from the results registry.
			lookup := c
			lookup.Numbers = []string{number}
			p.openCycle(lookup, resultsRegistry, "Внести результаты")
			resultsOpened = true
		}
		if p.result(number) {
			if err := a.report(number); err != nil {
				panic(fmt.Errorf("отправка результата заявки %s: %w", number, err))
			}
			p.count("API: успешные ответы")
			if run.onReported != nil {
				run.onReported(number)
			}
		}
	}
	if run.ctx.Err() != nil {
		return
	}
	p.page = page.Context(run.ctx)
	if resultsOpened {
		p.backToRegistry(resultsRegistry)
	}
	p.backToRegistry(applicationsRegistry)
}

func (p *portal) clickPanelButton(caption string) {
	const selector = `Array.from(document.querySelectorAll('.c-buttons-panel .v-button'))
        .filter(el =>
            el.getClientRects().length > 0 &&
            !el.classList.contains('v-disabled') &&
            el.querySelector('.v-button-caption')?.textContent.trim() === a
        )`

	log.Printf("Нажимаю кнопку «%s»", caption)

	p.wait("("+selector+").length === 1", caption)

	p.page.MustEval(script(`(() => {
        const buttons = `+selector+`;
        if (buttons.length !== 1) {
            throw new Error('Не найдена единственная кнопка: ' + a);
        }
        buttons[0].click();
    })()`), caption)

	p.idle()
}
