'use strict';
const byId = id => document.getElementById(id);
const query = byId('query'), direction = byId('direction'), tbody = byId('rows');
const send = action => window.chrome.webview.postMessage(action);
const directions = new Map([['СПО','spo'], ['ВО','vo'], ['НМД','nmd']]);
let all = [], selected = null, phase = 'loading';

function filterRows() {
  const needle = query.value.trim().toLowerCase();
  const active = Boolean(needle || direction.value);
  const fragment = document.createDocumentFragment();
  for (const [index, row] of all.entries()) {
    if (direction.value && row[2] !== direction.value) continue;
    if (needle && !row.slice(0, 2).some(value => value.toLowerCase().includes(needle))) continue;
    const tr = document.createElement('tr');
    tr.dataset.index = index;
    tr.classList.toggle('selected', selected === index);
    for (const [column, value] of row.entries()) {
      const td = tr.insertCell();
      td.title = value;
      if (column === 2) {
        const badge = document.createElement('span');
        badge.className = 'badge ' + (directions.get(value) || '');
        badge.textContent = value;
        td.append(badge);
      } else {
        td.textContent = value;
      }
    }
    fragment.append(tr);
  }
  tbody.replaceChildren(fragment);
  const count = tbody.rows.length;
  byId('matches').textContent = active ? 'Показано ' + count + ' из ' + all.length : 'Строк в списке: ' + count;
  byId('empty').hidden = count > 0;
  byId('empty').textContent = active ? 'Совпадений нет. Измените поиск или сбросьте фильтры.' :
    phase === 'loading' ? 'Загрузка заявок…' : phase === 'error' ? 'Список недоступен. Подробности в журнале.' : 'Заявок нет.';
  byId('reset').disabled = !active && !query.value;
  byId('clear').hidden = !query.value;
}
function selectTab(name) {
  for (const id of ['applications', 'journal']) {
    const active = id === name;
    byId(id).hidden = !active;
    byId(id+'Tab').setAttribute('aria-selected', String(active));
    byId(id+'Tab').tabIndex = active ? 0 : -1;
  }
}
function selectRow(tr) {
  tbody.querySelector('.selected')?.classList.remove('selected');
  selected = Number(tr.dataset.index);
  tr.classList.add('selected');
}
tbody.addEventListener('click', event => {
  const tr = event.target.closest('tr');
  if (tr) selectRow(tr);
});
byId('scroller').addEventListener('keydown', event => {
  if (!['ArrowDown', 'ArrowUp'].includes(event.key) || !tbody.rows.length) return;
  event.preventDefault();
  const current = tbody.querySelector('.selected');
  const next = event.key === 'ArrowDown' ? current?.nextElementSibling : current?.previousElementSibling;
  const tr = next || current || tbody.rows[0];
  selectRow(tr);
  tr.scrollIntoView({block:'nearest'});
});
for (const id of ['applications','journal']) {
  const tab = byId(id+'Tab');
  tab.onclick = () => selectTab(id);
  tab.onkeydown = event => {
    if (!['ArrowLeft','ArrowRight','Home','End'].includes(event.key)) return;
    event.preventDefault();
    let next = id === 'applications' ? 'journal' : 'applications';
    if (event.key === 'Home') next = 'applications';
    if (event.key === 'End') next = 'journal';
    selectTab(next);
    byId(next+'Tab').focus();
  };
}
function applyFilter() {
  selected = null;
  filterRows();
  byId('scroller').scrollTop = 0;
}
query.oninput = direction.onchange = applyFilter;
byId('clear').onclick = () => { query.value = ''; applyFilter(); query.focus(); };
byId('reset').onclick = () => { direction.value = ''; byId('clear').onclick(); };
byId('refresh').onclick = () => send('refresh');
byId('stop').onclick = () => send('stop');
byId('start').onclick = () => send('process');
byId('updates').onclick = () => {
  byId('updateDialog').showModal();
  send('checkUpdates');
};
byId('closeUpdate').onclick = () => byId('updateDialog').close();
byId('release').onclick = () => send('installUpdate');
let downloading = false, canProcess = false;
function syncActions() {
  const running = phase === 'processing' || phase === 'stopping';
  byId('start').hidden = running;
  byId('start').disabled = downloading || !canProcess;
  byId('stop').hidden = !running;
  byId('stop').disabled = phase === 'stopping';
  byId('stop').textContent = phase === 'stopping' ? 'Останавливаем…' : 'Остановить обработку';
  byId('refresh').disabled = byId('release').disabled = downloading || phase === 'loading' || running;
  byId('release').title = running ? 'Обновление можно установить после обработки заявок.' : '';
}

window.registry = {
  selectTab,
  showUpdate(info) {
    const available = info.Phase === 'available';
    const receiving = info.Phase === 'downloading';
    downloading = receiving || info.Phase === 'installing';
    const button = byId('updates');
    button.textContent = downloading ? 'Обновление…' : available ? 'Доступна ' + info.Latest : 'Проверить обновления';
    button.classList.toggle('available', available);
    button.title = info.Message;
    byId('installed').textContent = info.Current;
    byId('updateResult').textContent = receiving ? info.Message + ' ' + info.Percent + '%' : info.Message;
    byId('downloadProgress').hidden = !receiving;
    byId('downloadProgress').value = info.Percent;
    byId('release').hidden = !available;
    byId('release').textContent = info.Action;
    syncActions();
  },
  render(state) {
    phase = state.Phase;
    const previous = all[selected];
    all = state.Rows || [];
    const index = previous && phase !== 'loading'
      ? all.findIndex(row => row.every((value, i) => value === previous[i])) : -1;
    selected = index < 0 ? null : index;
    const count = state.Updated ? state.Count : '—';
    byId('total').textContent = byId('tabCount').textContent = count;
    byId('records').textContent = state.Updated ? state.Records : '—';
    byId('updated').textContent = state.Updated || '—';
    byId('message').textContent = state.Status;
    byId('status').dataset.phase = phase;
    canProcess = state.CanProcess;
    syncActions();
    byId('start').querySelector('span').textContent = 'Обработать весь список' + (state.Updated ? ' (' + count + ')' : '');
    filterRows();
  },
  restoreLog(lines) { byId('log').textContent = (lines || []).map(line => line+'\n').join(''); },
  appendLog(line) {
    const log = byId('log'), pane = log.parentElement;
    const atEnd = pane.scrollHeight - pane.scrollTop - pane.clientHeight < 3;
    log.append(document.createTextNode(line+'\n'));
    if (atEnd) pane.scrollTop = pane.scrollHeight;
  }
};
send('ready');
