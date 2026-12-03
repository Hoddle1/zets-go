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

func (p *portal) application(number string) bool {
	p.search(number)
	status := normalize(p.element(applicationCell, number, "Статус заявки").MustText())
	log.Printf("Заявка %s, статус «%s»", number, status)
	const confirm = "button(panel('Статус заявки'),'Подтвердить заявки')"
	if eligible(status) {
		p.click(applicationCell, number, "Номер заявки")
		p.wait(selectedStatus, number)
		p.wait(confirm)
		status = normalize(p.element(selectedStatus, number).MustText())
	}
	if status == confirmedStatus {
		p.count("Заявки: уже подтверждены")
		return true
	}
	if !eligible(status) {
		p.count("Заявки: пропущены по статусу")
		return false
	}
	p.click(confirm)
	p.wait("JSON.stringify(all(dialog(a),'.v-label b').map(text)) === JSON.stringify(['ВНИМАНИЕ!','1',b])", applicationDialog, number)
	p.click("button(dialog(a),'Да')", applicationDialog)
	p.wait("!dialog(a)", applicationDialog)
	p.wait("text(cell('Статус заявки',a,'Статус заявки')) && text(cell('Статус заявки',a,'Статус заявки')).toLowerCase() !== b", number, status)
	status = normalize(p.element(applicationCell, number, "Статус заявки").MustText())
	if eligible(status) {
		panic(fmt.Errorf("подтверждение заявки %s не завершено: %s", number, status))
	}
	if status == confirmedStatus {
		p.count("Заявки: подтверждены сейчас")
		return true
	}
	log.Printf("Заявка %s пропущена после смены статуса на «%s»", number, status)
	return false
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
		p.click("cell('Результат обучения',a,'Результат обучения')?.querySelector('.v-filterselect-button')", number)
		p.click("only(all(document,'.v-filterselect-suggestpopup .gwt-MenuItem').filter(el => visible(el) && successful(text(el))))")
		p.idle()
	}
	const editor = resultCell + "?.querySelector('input.v-textfield')"
	for _, m := range marks {
		input := p.element(editor, number, m.caption)
		fill(input, m.value)
		input.MustBlur()
		p.idle()
	}
	p.submit("button(" + resultPanel + ",'Сохранить')")
	p.search(number)
	p.wait("successful("+resultInput+"?.value)", number)
	for _, m := range marks {
		p.wait("new RegExp('^'+c+'(?:[.,]0+)?$').test("+editor+"?.value)", number, m.caption, m.value)
	}
	p.click("button(" + resultPanel + ",'Подтвердить внесение результатов')")
	p.wait("text(only(all(dialog(a),'.v-label'))) === 'Вы действительно хотите подтвердить внесение результатов?'", resultDialog)
	p.submit("button(dialog(a),'Да')", resultDialog)
	p.wait("!dialog(a)", resultDialog)
	p.wait(flag+"?.classList.contains('boolean-cell-true') && text("+flag+").toLowerCase()==='да'", number)
	p.count("Результаты: подтверждены сейчас")
	return true
}
func (p *portal) process(c cycle, a api) {
	log.Printf("Цикл %s, %s — %s", c.ID, c.From, c.To)
	p.openCycle(c, applicationsRegistry, "Просмотр заявок на циклы")
	var confirmed []string
	for _, number := range c.Numbers {
		log.Printf("Проверяю заявку %s", number)
		if p.application(number) {
			confirmed = append(confirmed, number)
		}
	}
	p.click("button(document,a)", applicationsRegistry)
	p.wait("table('Номер программы')")
	if len(confirmed) == 0 {
		return
	}
	c.Numbers = confirmed
	p.openCycle(c, resultsRegistry, "Внести результаты")
	for _, number := range confirmed {
		log.Printf("Проверяю результат заявки %s", number)
		if p.result(number) {
			if err := a.report(number); err != nil {
				panic(err)
			}
			p.count("API: успешные ответы")
		}
	}
	p.click("button(document,a)", resultsRegistry)
	p.idle()
}
