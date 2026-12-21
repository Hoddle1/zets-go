// Helpers used inside Rod evaluations. Resolve the current Vaadin nodes on every lookup.
const all = (root, selector) => Array.from(root?.querySelectorAll(selector) || []);
const visible = el => el && el.getClientRects().length > 0 && getComputedStyle(el).visibility === 'visible';
const norm = value => String(value ?? '').replace(/\s+/g, ' ').trim();
const text = el => norm(el?.textContent);
function only(elements) {
    if (elements.length > 1) throw Error('Найдено несколько подходящих элементов');
    return elements[0] || null;
}
function menu(popup, caption) {
    const selector = popup ? '.v-menubar-popup .v-menubar-menuitem' : '.c-main-menu.v-menubar > .v-menubar-menuitem';
    return only(all(document, selector).filter(el => visible(el) && text(el.querySelector('.v-menubar-menuitem-caption')) === caption));
}
function menuPoint(popup, caption) {
    const item = menu(popup, caption);
    if (!item || item.matches('.v-menubar-menuitem-disabled, [aria-disabled="true"]')) return null;
    const label = item.querySelector('.v-menubar-menuitem-caption');
    const rect = label.getBoundingClientRect();
    const x = rect.left + rect.width / 2, y = rect.top + rect.height / 2;
    return item.contains(document.elementFromPoint(x, y)) ? {x, y} : null;
}
function button(root, caption) {
    return only(all(root, '.v-button:not(.v-disabled):not([aria-disabled="true"])')
        .filter(el => visible(el) && text(el.querySelector('.v-button-caption')) === caption));
}
// The main tabs are renamed when the cycle detail replaces the list.
function workspaceTab(registry) {
    const applications = 'Циклы ПК: заявки';
    const detail = registry === applications ? 'Заявки на циклы по ДПП ПК' : 'Результаты по слушателям';
    return only(all(document, '.v-tabsheet-tabs-c-main-tabsheet td[role="tab"]').filter(el => {
        if (!visible(el)) return false;
        const caption = text(el.querySelector('.v-captiontext'));
        if (caption === registry || caption.startsWith(detail)) return true;
        const shortened = caption.replace(/(?:\.\.\.|…)$/, '').trimEnd();
        return shortened !== caption && shortened.length > applications.length && registry.startsWith(shortened);
    }));
}
function numberField() {
    const slot = only(all(document, '.conditions-grid > .v-gridlayout-slot')
        .filter(el => visible(el) && all(el, '.v-label').some(label => text(label) === 'Номер заявки')));
    return slot?.nextElementSibling?.querySelector('input.v-textfield');
}
const headers = table => all(table, '.v-table-caption-container').map(text);
function table(header) {
    return only(all(document, '.v-table').filter(el => visible(el) && headers(el).includes(header)));
}
const panel = header => table(header)?.closest('.c-table-composition');
const rows = table => all(table, '.v-table-body tr.v-table-row, .v-table-body tr.v-table-row-odd');
function cycleCell(from, to, id) {
    const list = rows(table('Номер программы'));
    if (list.length !== 1) return null;
    const row = list[0];
    const expected = norm([from, to, id].join(' '));
    if (!(' ' + norm(row.innerText) + ' ').includes(' ' + expected + ' ')) return null;
    return only(all(row, '.v-table-cell-wrapper').filter(el => text(el) === id));
}
function cell(header, number, name, selected = false) {
    const grid = table(header);
    const list = rows(grid);
    if (list.length !== 1) return null;
    const row = list[0];
    if (selected && (all(grid, '.v-table-body tr.v-selected').length !== 1 || !row.classList.contains('v-selected'))) return null;
    const names = headers(grid);
    const cells = all(row, 'td.v-table-cell-content');
    if (text(cells[names.indexOf('Номер заявки')]) !== number) return null;
    return cells[names.indexOf(name)];
}
function dialog(title) {
    return only(all(document, '[role="dialog"]').filter(el => {
        if (!visible(el)) return false;
        const refs = norm(el.getAttribute('aria-labelledby'));
        const name = refs ? refs.split(' ').map(id => text(document.getElementById(id))).join(' ') :
            el.getAttribute('aria-label') || text(el.querySelector('.v-window-header'));
        return norm(name) === title;
    }));
}
// A tray notification can disappear before Vaadin finishes its request.
function watchLicenseNotice(number) {
    const selector = '.v-Notification[role="alert"] .v-Notification-description';
    const existing = new Set(all(document, selector).filter(visible));
    const message = 'На текущий момент сведений о наличии у образовательной организации данного вида лицензии по специальности ДПО не найдено. Наличие сведений о лицензии является обязательным условием для подтверждения заявки:';
    const observer = new MutationObserver(() => {
        for (const el of all(document, selector)) {
            if (existing.has(el) || !visible(el) || !text(el).startsWith(message)) continue;
            const numbers = all(el, 'b');
            if (numbers.length === 1 && text(numbers[0]) === number) {
                window.zetsLicenseNotice.matched = true;
                observer.disconnect();
                return;
            }
        }
    });
    window.zetsLicenseNotice = {observer, matched: false};
    observer.observe(document.body, {subtree: true, childList: true, characterData: true,
        attributes: true, attributeFilter: ['style', 'class']});
}
function loginError() {
    if (!visible(document.querySelector('#loginForm'))) return '';
    return all(document,'#errorUsername,#errorPassword,#toastContainer').filter(visible).map(text).find(Boolean) || '';
}
const successful = value => /^Успешно заверш[её]н$/iu.test(value);
const idle = () => {
    const clients = Object.values(window.vaadin?.clients || {});
    return clients.length > 0 && clients.every(client => typeof client.isActive === 'function' && !client.isActive());
};
