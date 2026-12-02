'use strict';
/* Outpost web console. No framework: views render HTML strings from API data.
   Every value from the API goes through esc() before it reaches innerHTML,
   except journal HTML, which the server renders with escaping. */

const $ = (sel, root = document) => root.querySelector(sel);
const $$ = (sel, root = document) => [...root.querySelectorAll(sel)];
const esc = v => String(v ?? '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));

// ---------- API ----------
class ApiError extends Error { constructor(status, msg){ super(msg); this.status = status; } }
async function api(method, path, body){
  const opts = {method, credentials:'same-origin', headers:{'X-Outpost-Request':'1'}};
  if (body !== undefined){ opts.headers['Content-Type'] = 'application/json'; opts.body = JSON.stringify(body); }
  const res = await fetch(path, opts);
  if (res.status === 204) return null;
  let data = null;
  try { data = await res.json(); } catch (e) { /* empty body */ }
  if (!res.ok){
    if (res.status === 401 && !path.startsWith('/api/admin/login') && !path.startsWith('/api/admin/setup')) showGate('login');
    throw new ApiError(res.status, (data && data.error) || res.statusText);
  }
  return data;
}

// ---------- formatting ----------
const pad = n => String(n).padStart(2, '0');
function hhmm(min){ min = ((min % 1440) + 1440) % 1440; return pad(Math.floor(min/60)) + ':' + pad(min % 60); }
function timeOf(iso){ return new Intl.DateTimeFormat(I18N.lang, {hour:'2-digit', minute:'2-digit', hour12:false}).format(new Date(iso)); }
function dayDiff(d){ const a = new Date(); a.setHours(0,0,0,0); const b = new Date(d); b.setHours(0,0,0,0); return Math.round((a - b) / 86400000); }
function when(iso){
  if (!iso || iso.startsWith('0001')) return '';
  const d = new Date(iso), diff = dayDiff(d);
  if (diff === 0) return t('time.today', {time: timeOf(iso)});
  if (diff === 1) return t('time.yesterday', {time: timeOf(iso)});
  return new Intl.DateTimeFormat(I18N.lang, {month:'short', day:'numeric', hour:'2-digit', minute:'2-digit', hour12:false}).format(d);
}
function dateOnly(iso){ if (!iso || iso.startsWith('0001')) return ''; return new Intl.DateTimeFormat(I18N.lang, {year:'numeric', month:'short', day:'numeric'}).format(new Date(iso)); }
const isZero = iso => !iso || iso.startsWith('0001');
const statusTag = st => {
  const map = {normal:'t-ok', warning:'t-warn', danger:'t-danger', unknown:'t-wait'};
  return `<span class="tag ${map[st] || 't-wait'}">${esc(t('status.' + st))}</span>`;
};
function issueText(is){
  if (is.code) return t('issue.' + is.code, {mission: is.params?.mission_id || '', start: is.params?.window_start ? timeOf(is.params.window_start) : '', end: is.params?.window_end ? timeOf(is.params.window_end) : '', deadline: is.params?.deadline ? timeOf(is.params.deadline) : '', issued: is.params?.issued_at ? timeOf(is.params.issued_at) : ''});
  return is.message;
}
function issueTag(is){
  if (is.kind === 'missed') return `<span class="tag t-miss">${esc(t('state.missed'))}</span>`;
  return statusTag(is.severity === 'danger' ? 'danger' : 'warning');
}

// ---------- UI helpers ----------
function toast(msg, isError){
  const el = $('#toast');
  el.textContent = msg; el.classList.toggle('err', !!isError); el.hidden = false;
  clearTimeout(toast.timer); toast.timer = setTimeout(() => { el.hidden = true; }, isError ? 6000 : 3000);
}
function fail(e){ toast(e.message || String(e), true); }
let readerRequest = 0;
function openReader(options){ ++readerRequest; OutpostMarkdownViewer.open(options); }

// Lists replace one bounded page at a time; changing pages never appends rows.
const PAGE_SIZE = 20;
function pageQuery(page, extra = {}){
  const query = new URLSearchParams({page: String(page), limit: String(PAGE_SIZE)});
  for (const [key, value] of Object.entries(extra)) if (value !== '' && value != null) query.set(key, String(value));
  return query.toString();
}
function pager(key, result){
  const total = result.total || 0, page = result.page || 1, limit = result.limit || PAGE_SIZE;
  const pages = Math.max(1, Math.ceil(total / limit));
  const first = total ? (page - 1) * limit + 1 : 0, last = Math.min(total, page * limit);
  const numbers = [...new Set([1, page - 1, page, page + 1, pages])].filter(n => n >= 1 && n <= pages).sort((a, b) => a - b);
  let previous = 0;
  const buttons = numbers.map(n => {
    const gap = previous && n > previous + 1 ? '<span class="page-gap" aria-hidden="true">…</span>' : '';
    previous = n;
    return gap + `<button type="button" class="page-number" data-page="${n}" ${n === page ? 'aria-current="page" disabled' : ''} aria-label="${esc(t('paging.go', {n}))}">${n}</button>`;
  }).join('');
  return `<nav class="pager" data-page-list="${esc(key)}" aria-label="${esc(t('paging.label'))}"><span class="page-range">${esc(t('paging.range', {first, last, total}))}</span><div class="page-controls"><button type="button" class="btn ghost small" data-page="${page - 1}" ${page <= 1 ? 'disabled' : ''} aria-label="${esc(t('paging.previous'))}">‹</button>${buttons}<button type="button" class="btn ghost small" data-page="${page + 1}" ${page >= pages ? 'disabled' : ''} aria-label="${esc(t('paging.next'))}">›</button></div></nav>`;
}
function bindPager(root, key, change){
  const nav = $(`[data-page-list="${key}"]`, root);
  if (!nav) return;
  nav.addEventListener('click', async e => {
    const button = e.target.closest('button[data-page]');
    if (!button || button.disabled) return;
    const oldDisabled = $$('button', nav).map(b => b.disabled);
    $$('button', nav).forEach(b => { b.disabled = true; });
    try { await change(+button.dataset.page); }
    catch (error) { fail(error); }
    finally { if (nav.isConnected) $$('button', nav).forEach((b, i) => { b.disabled = oldDisabled[i]; }); }
  });
}
const selectOptions = (options, value) => options.map(([id, label]) => `<option value="${esc(id)}" ${String(id) === String(value) ? 'selected' : ''}>${esc(label)}</option>`).join('');
function patrollerOptions(items, value){
  const options = [['', t('filters.allPatrollers')], ...items.map(p => [p.id, p.id])];
  // Deleted patrollers can still be selected by an existing deep link/filter.
  if (value && !items.some(p => p.id === value)) options.push([value, value]);
  return selectOptions(options, value);
}

// openDialog shows a form dialog; resolves with FormData values or null.
function openDialog(html, onOpen){
  const dlg = $('#dialog');
  dlg.innerHTML = html;
  applyStatic(dlg);
  return new Promise(resolve => {
    const form = $('form', dlg);
    const close = v => { dlg.close(); resolve(v); };
    $$('[data-close]', dlg).forEach(b => b.addEventListener('click', () => close(null)));
    if (form) form.addEventListener('submit', e => { e.preventDefault(); close(Object.fromEntries(new FormData(form))); });
    dlg.addEventListener('cancel', () => resolve(null), {once:true});
    dlg.showModal();
    if (onOpen) onOpen(dlg);
  });
}
function noteDialog(title, label, confirmLabel){
  return openDialog(`<form><h2>${esc(title)}</h2>
    <div class="field"><label for="dlg-note">${esc(label)}</label><textarea id="dlg-note" name="note" style="min-height:90px;font-family:inherit"></textarea></div>
    <div class="row-actions"><button type="button" class="btn ghost" data-close>${esc(t('common.cancel'))}</button><button class="btn">${esc(confirmLabel)}</button></div></form>`);
}
function secretDialog(title, body, secret, extra = ''){
  return openDialog(`<form><h2>${esc(title)}</h2><p>${esc(body)}</p><div class="secret" id="dlg-secret">${esc(secret)}</div>${extra}
    <div class="row-actions"><button type="button" class="btn ghost" id="dlg-copy">${esc(t('common.copy'))}</button><button class="btn">${esc(t('common.done'))}</button></div></form>`,
    dlg => $('#dlg-copy', dlg).addEventListener('click', async () => {
      try { await navigator.clipboard.writeText(secret); toast(t('common.copied')); }
      catch (e) { const r = document.createRange(); r.selectNodeContents($('#dlg-secret', dlg)); getSelection().removeAllRanges(); getSelection().addRange(r); }
    }));
}

// ---------- gate (setup / login) ----------
let gateMode = 'login';
function showGate(mode){
  gateMode = mode;
  $('#app').hidden = true; $('#gate').hidden = false;
  $('#gate-title').textContent = t(mode === 'setup' ? 'setup.title' : 'login.title');
  $('#gate-sub').textContent = mode === 'setup' ? t('setup.sub') : '';
  $('#gate-token-field').hidden = mode !== 'setup';
  $('#gate-password').autocomplete = mode === 'setup' ? 'new-password' : 'current-password';
  $('#gate-submit').textContent = t(mode === 'setup' ? 'setup.submit' : 'login.submit');
  $('#gate-error').hidden = true;
  $('#gate-login').focus();
}
$('#gate-form').addEventListener('submit', async e => {
  e.preventDefault();
  const err = $('#gate-error'); err.hidden = true;
  const login = $('#gate-login').value.trim(), password = $('#gate-password').value;
  try {
    if (gateMode === 'setup') await api('POST', '/api/admin/setup', {setup_token: $('#gate-token').value.trim(), login, password});
    await api('POST', '/api/admin/login', {login, password});
    $('#gate-password').value = '';
    await start();
  } catch (ex) {
    err.textContent = ex.status === 401 ? t(gateMode === 'setup' ? 'setup.badToken' : 'login.bad') : ex.status === 429 ? t('login.tooMany') : ex.message;
    err.hidden = false;
  }
});

// ---------- shell ----------
let meName = '';
const counts = {issues:0, drafts:0, journals:0};
async function refreshCounts(){
  try {
    const ov = await api('GET', '/api/admin/overview?counts_only=1');
    counts.issues = ov.open_issues; counts.drafts = ov.pending_drafts; counts.journals = ov.journal_count;
    setCount('#c-issues', counts.issues); setCount('#c-drafts', counts.drafts); setCount('#c-journals', counts.journals);
    return ov;
  } catch (e) { return null; }
}
function setCount(sel, n){ const el = $(sel); el.textContent = n; el.hidden = !n; }

const views = {today: viewToday, journals: viewJournals, issues: viewIssues, playbooks: viewPlaybooks, directives: viewDirectives, patrollers: viewPatrollers, access: viewAccess};
function route(){
  const [name, ...rest] = location.hash.replace(/^#\/?/, '').split('/');
  return {name: views[name] ? name : 'today', arg: rest.join('/')};
}
let renderRevision = 0;
async function render(){
  const revision = ++renderRevision;
  ++readerRequest;
  const {name, arg} = route();
  $$('nav.side button[data-view]').forEach(b => b.dataset.view === name ? b.setAttribute('aria-current', 'page') : b.removeAttribute('aria-current'));
  const main = $('#main');
  try {
    const html = await views[name](arg);
    if (revision !== renderRevision || $('#app').hidden) return;
    main.classList.toggle('workspace-main', name === 'journals' || name === 'playbooks');
    main.dataset.view = name;
    main.innerHTML = html;
    main.scrollTop = 0;
    applyStatic(main);
    const hook = afterRender[name]; if (hook) hook(main, arg);
  } catch (e) {
    if (revision !== renderRevision) return;
    if (e.status === 401) return;
    main.innerHTML = `<div class="empty"><b>${esc(t('common.loadFailed'))}</b>${esc(e.message)}</div>`;
  }
}
const afterRender = {};
function go(hash){ if (location.hash === hash) render(); else location.hash = hash; }
window.addEventListener('hashchange', render);
$$('nav.side button[data-view]').forEach(b => b.addEventListener('click', () => go('#/' + b.dataset.view)));
$('#logout').addEventListener('click', async e => { e.preventDefault(); try { await api('POST', '/api/admin/logout'); } catch (x) {} showGate('login'); });

async function start(){
  try {
    const st = await api('GET', '/api/admin/setup');
    if (st.needs_setup) return showGate('setup');
    const me = await api('GET', '/api/admin/me');
    meName = me.name;
    $('#whoami').textContent = t('nav.signedIn', {login: meName});
  } catch (e) { if (e.status !== 401) fail(e); return; }
  $('#gate').hidden = true; $('#app').hidden = false;
  await refreshCounts();
  render();
}

// ---------- today ----------
const rosterState = {page: 1};
async function viewToday(){
  const [ov, issues, journals] = await Promise.all([
    api('GET', '/api/admin/overview?' + pageQuery(rosterState.page, {summary: 1})), api('GET', '/api/v1/issues?status=open&limit=5&page=1&summary=1'), api('GET', '/api/v1/journals?limit=5&page=1&summary=1')]);
  if (!ov) throw new ApiError(0, t('common.loadFailed'));
  const roster = ov.roster || [];
  rosterState.page = ov.page;
  const stateCounts = ov.roster_counts || {}, total = ov.total;
  const reported = (stateCounts.done || 0) + (stateCounts.findings || 0);
  const missedCount = (stateCounts.missed || 0) + (stateCounts.not_started || 0), findingsCount = stateCounts.findings || 0;
  const missed = roster.filter(r => r.state === 'missed' || r.state === 'not_started');
  let verdict, alert = false;
  if (!total) verdict = t('today.noPatrollers');
  else if (missedCount === 1 && missed.length === 1) { verdict = t('today.oneMissed', {id: missed[0].patroller.id}); alert = true; }
  else if (missedCount) { verdict = t('today.manyMissed', {n: missedCount}); alert = true; }
  else if (findingsCount) verdict = t('today.findings', {n: findingsCount});
  else if (reported === total) verdict = t('today.allDone');
  else verdict = t('today.progress', {done: reported, total});

  const now = new Date(ov.now), nowMin = now.getHours()*60 + now.getMinutes();
  const pct = m => (Math.max(0, Math.min(1440, m)) / 1440 * 100).toFixed(3) + '%';
  const minOf = iso => { const d = new Date(iso); return dayDiff(d) === 0 ? d.getHours()*60 + d.getMinutes() : (dayDiff(d) > 0 ? 0 : 1440); };
  const stateInfo = {
    done:['t-ok','state.done'], findings:['t-warn','state.findings'], open:['t-info','state.open'], missed:['t-miss','state.missed'],
    not_started:['t-miss','state.notStarted'], waiting:['t-wait','state.waiting'], disabled:['t-wait','state.disabled']};
  let board = '<div class="ruler"><div></div><div class="track">';
  for (let h = 0; h <= 24; h += 3) board += `<span style="left:${pct(h*60)}">${esc(t('today.hour', {h: pad(h)}))}</span>`;
  board += '</div><div></div></div>';
  for (const r of roster){
    const p = r.patroller, [cls, key] = stateInfo[r.state] || ['t-wait', 'state.waiting'];
    const winStart = p.window_start_minute, winLen = p.window_minutes;
    const missedCls = (r.state === 'missed' || r.state === 'not_started') ? ' missed' : '';
    board += `<div class="lane"><div class="who"><b>${esc(p.id)}</b><span>${esc(p.label)}</span></div><div class="track">`;
    board += `<div class="win${missedCls}" style="left:${pct(winStart)};width:${pct(Math.min(winLen, 1440 - winStart))}" title="${esc(t('today.expected', {range: hhmm(winStart) + '–' + hhmm(winStart + winLen)}))}"></div>`;
    if (winStart + winLen > 1440) board += `<div class="win${missedCls}" style="left:0;width:${pct(winStart + winLen - 1440)}"></div>`;
    let note = '';
    if (r.journal){
      const m = minOf(r.journal.submitted_at), cl = r.state === 'findings' ? 'warn' : 'ok';
      board += `<div class="mark ${cl}" style="left:${pct(m)}"></div><div class="mark-label" style="left:${pct(m)}">${esc(t('today.reported', {time: timeOf(r.journal.submitted_at)}))}</div>`;
      note = r.findings_count ? t('today.nFindings', {n: r.findings_count}) : t('today.noIssues');
    } else if (r.mission){
      const m = minOf(r.mission.issued_at);
      board += `<div class="mark issued" style="left:${pct(m)}"></div><div class="mark-label" style="left:${pct(m)}">${esc(t('today.received', {time: timeOf(r.mission.issued_at)}))}</div>`;
      note = r.state === 'open' ? t('today.dueBy', {time: timeOf(r.mission.deadline)}) : t('today.noJournal');
    } else {
      note = r.state === 'waiting' ? t('today.dueAt', {time: hhmm(winStart)}) : r.state === 'disabled' ? '' : t('today.notStarted');
    }
    board += `</div><div class="state"><span class="tag ${cls}">${esc(t(key))}</span><b>${esc(note)}</b></div></div>`;
  }
  board += `<div class="nowline" data-label="${esc(t('today.now', {time: hhmm(nowMin)}))}" style="left:calc(150px + (100% - 300px) * ${nowMin/1440})"></div>`;

  const dayTitle = new Intl.DateTimeFormat(I18N.lang, {month:'long', day:'numeric', weekday:'long'}).format(now);
  const issueItems = (issues.issues || []).map(is => `<li>${issueTag(is)}<div><div class="title">${esc(issueText(is))}</div><div class="carry">${esc(is.report_count > 1 ? t('issue.repeated', {n: is.report_count}) : t('issue.firstSeen', {when: when(is.first_seen_at)}))}</div></div><span class="dim small">${esc(is.patroller_id)}</span></li>`).join('');
  const journalItems = (journals.journals || []).map(j => `<li>${statusTag(j.status)}<div><a class="title lnk" href="#/journals/${esc(j.id)}">${esc(j.title)}</a><div class="dim small">${esc(j.patroller_id)} ${esc(when(j.submitted_at))}</div></div><span class="dim small">${esc(t('today.nFindingsShort', {n: j.findings_count || 0}))}</span></li>`).join('');
  return `<section class="view on">
    <div class="head"><div><h1>${esc(dayTitle)}</h1><div class="sub">${esc(t('today.sub', {done: reported, total}))}</div></div>
      <button class="btn ghost" data-go="#/directives">${esc(t('today.leaveDirective'))}</button></div>
    <div class="roster"><div class="roster-top"><div class="verdict${alert ? '' : ' calm'}">${esc(verdict)}</div>
      <div class="legend"><span><i style="background:var(--pine-soft);border:1px dashed #9DB8B5"></i>${esc(t('today.legendWindow'))}</span><span><i style="background:var(--ok);border-radius:50%"></i>${esc(t('today.legendOk'))}</span><span><i style="background:var(--amber);border-radius:50%"></i>${esc(t('today.legendFindings'))}</span><span><i style="border:2px solid var(--red);border-radius:50%"></i>${esc(t('today.legendIssued'))}</span></div></div>
      ${roster.length ? `<div class="scroll roster-scroll" tabindex="0" aria-label="${esc(t('today.roster'))}"><div class="board">${board}</div></div>${pager('roster', ov)}` : `<div class="empty"><b>${esc(t('today.noPatrollers'))}</b><a class="lnk" href="#/patrollers">${esc(t('today.addPatroller'))}</a></div>`}</div>
    ${ov.pending_drafts ? `<div class="notice"><div><b>${esc(t('today.draftsWaiting', {n: ov.pending_drafts}))}</b><div class="dim small">${esc(t('today.draftsWaitingSub'))}</div></div><button class="btn" data-go="#/playbooks">${esc(t('common.review'))}</button></div>` : ''}
    <div class="grid2">
      <div class="panel"><div class="head" style="margin-bottom:10px"><h2 style="margin:0">${esc(t('today.openIssues'))}</h2><a class="lnk small" href="#/issues">${esc(t('common.viewAll'))}</a></div>
        ${issueItems ? `<ul class="list">${issueItems}</ul>` : `<div class="empty">${esc(t('issues.none'))}</div>`}</div>
      <div class="panel"><div class="head" style="margin-bottom:10px"><h2 style="margin:0">${esc(t('today.recentJournals'))}</h2><a class="lnk small" href="#/journals">${esc(t('common.viewAll'))}</a></div>
        ${journalItems ? `<ul class="list">${journalItems}</ul>` : `<div class="empty">${esc(t('journals.none'))}</div>`}</div>
    </div></section>`;
}

afterRender.today = root => bindPager(root, 'roster', page => { rosterState.page = page; return render(); });

// ---------- journals ----------
const journalState = {page: 1, patroller: '', status: '', period: '', from: '', until: '', items: [], selected: '', mobileDetail: false};
function journalQuery(){
  const filters = {patroller: journalState.patroller, status: journalState.status, summary: 1};
  if (journalState.period === 'custom'){
    if (journalState.from) filters.from = new Date(journalState.from + 'T00:00:00').toISOString();
    if (journalState.until){ const end = new Date(journalState.until + 'T00:00:00'); end.setDate(end.getDate() + 1); filters.until = end.toISOString(); }
  } else if (journalState.period){
    const start = new Date(); start.setHours(0, 0, 0, 0); start.setDate(start.getDate() - Number(journalState.period) + 1);
    filters.from = start.toISOString();
  }
  return pageQuery(journalState.page, filters);
}
async function viewJournals(arg){
  const revision = renderRevision;
  const [list, pats] = await Promise.all([
    api('GET', '/api/v1/journals?' + journalQuery()), api('GET', '/api/admin/patrollers')]);
  if (revision !== renderRevision) return '';
  journalState.items = list.journals; journalState.page = list.page;
  journalState.selected = arg || journalState.items[0]?.id || '';
  journalState.mobileDetail = Boolean(arg);
  const statusOptions = [['', t('filters.allStatuses')], ...['normal', 'warning', 'danger', 'unknown'].map(st => [st, t('status.' + st)])];
  const periods = [['', t('filters.allDates')], ...[7, 30, 90].map(n => [String(n), t('filters.lastDays', {n})]), ['custom', t('filters.customDates')]];
  return `<section class="view on workspace-view"><div class="head"><div><h1>${esc(t('nav.journals'))}</h1><div class="sub">${esc(t('journals.sub', {n: list.total}))}</div></div><button type="button" class="btn ghost small" id="jrefresh">${esc(t('common.refresh'))}</button></div>
    <form id="journal-filters" class="list-toolbar" aria-label="${esc(t('journals.filter'))}">
      <label>${esc(t('nav.patrollers'))}<select name="patroller">${patrollerOptions(pats.patrollers, journalState.patroller)}</select></label>
      <label>${esc(t('issues.status'))}<select name="status">${selectOptions(statusOptions, journalState.status)}</select></label>
      <label>${esc(t('filters.period'))}<select name="period">${selectOptions(periods, journalState.period)}</select></label>
      <div id="journal-dates" class="date-range" ${journalState.period === 'custom' ? '' : 'hidden'}><label>${esc(t('filters.from'))}<input type="date" name="from" value="${esc(journalState.from)}"></label><label>${esc(t('filters.until'))}<input type="date" name="until" value="${esc(journalState.until)}"></label><button class="btn ghost small">${esc(t('filters.apply'))}</button></div>
    </form>
    <div class="journal-wrap${journalState.mobileDetail ? ' mobile-detail' : ''}"><div class="journal-sidebar">
      <div id="jlist" aria-label="${esc(t('journals.list'))}">${journalRows(journalState.items, journalState.selected) || `<div class="panel empty"><b>${esc(t('filters.noMatches'))}</b></div>`}</div>${pager('journals', list)}</div>
      <article class="doc" id="jdoc" tabindex="0" aria-label="${esc(t('journals.document'))}" aria-live="polite">${journalState.selected ? `<div class="empty">${esc(t('common.loading'))}</div>` : `<div class="empty"><b>${esc(t('journals.none'))}</b>${esc(t('journals.noneSub'))}</div>`}</article></div></section>`;
}
function journalRows(items, selected){
  return items.map(j => `<button type="button" class="jrow" data-jid="${esc(j.id)}" aria-pressed="${j.id === selected}"><div class="r1"><b>${esc(j.title)}</b>${statusTag(j.status)}</div><div class="r2">${esc(j.patroller_id)}, ${esc(when(j.submitted_at))}</div></button>`).join('');
}
const journalBackButton = () => `<button type="button" class="btn ghost small mobile-only" id="jback">‹ ${esc(t('journals.backToList'))}</button>`;
function resetJournalSelection(){
  journalState.selected = ''; journalState.mobileDetail = false;
  history.replaceState(null, '', '#/journals');
}
afterRender.journals = root => {
  const form = $('#journal-filters', root);
  const apply = () => {
    const fd = Object.fromEntries(new FormData(form));
    const until = form.elements.until;
    until.setCustomValidity('');
    if (fd.period === 'custom' && fd.from && fd.until && fd.from > fd.until){ until.setCustomValidity(t('filters.invalidDates')); until.reportValidity(); return; }
    Object.assign(journalState, fd, {page: 1}); resetJournalSelection(); render();
  };
  form.addEventListener('submit', e => { e.preventDefault(); apply(); });
  $$('select', form).forEach(select => select.addEventListener('change', () => {
    $('#journal-dates', root).hidden = form.elements.period.value !== 'custom';
    if (form.elements.period.value !== 'custom' || select.name !== 'period') apply();
  }));
  $$('input[type=date]', form).forEach(input => input.addEventListener('input', () => form.elements.until.setCustomValidity('')));
  $('#jrefresh', root).addEventListener('click', () => render());
  bindPager(root, 'journals', page => { journalState.page = page; resetJournalSelection(); return render(); });
  $('#jlist', root).addEventListener('click', e => {
    const button = e.target.closest('[data-jid]'); if (!button) return;
    journalState.selected = button.dataset.jid; journalState.mobileDetail = true;
    history.pushState(null, '', '#/journals/' + encodeURIComponent(button.dataset.jid));
    $('.journal-wrap', root).classList.add('mobile-detail');
    showJournal(button.dataset.jid);
  });
  $('#jdoc', root).addEventListener('click', e => {
    if (e.target.closest('#jback')){
      $('.journal-wrap', root).classList.remove('mobile-detail'); journalState.mobileDetail = false;
      history.replaceState(null, '', '#/journals');
      ($('#jlist .jrow[aria-pressed="true"]', root) || $('#jlist .jrow', root))?.focus({preventScroll: true});
    } else if (e.target.closest('#jretry') && journalState.selected) showJournal(journalState.selected);
  });
  if (journalState.selected) showJournal(journalState.selected);
};
let journalDetailRequest = 0;
async function showJournal(id){
  const doc = $('#jdoc'); if (!doc) return;
  const request = ++journalDetailRequest;
  $$('.jrow').forEach(button => button.setAttribute('aria-pressed', String(button.dataset.jid === id)));
  doc.setAttribute('aria-busy', 'true');
  doc.innerHTML = `<div class="doc-actions">${journalBackButton()}</div><div class="empty">${esc(t('common.loading'))}</div>`;
  try {
    const journal = await api('GET', '/api/v1/journals/' + encodeURIComponent(id));
    if (request !== journalDetailRequest || !doc.isConnected) return;
    const j = journal, dur = j.duration_seconds ? t('journals.minutes', {n: Math.max(1, Math.round(j.duration_seconds / 60))}) : '—';
    const findings = (j.findings || []).map(f => `<li class="${f.severity === 'info' ? 'closed' : ''}">${esc(f.message)}</li>`).join('');
    const resolved = (j.resolved || []).map(r => `<li class="closed">${esc(t('journals.resolvedItem', {id: r.issue_id}))}: ${esc(r.note)}</li>`).join('');
    doc.innerHTML = `<div class="doc-actions">${journalBackButton()}<button type="button" class="btn ghost small" id="jreader">${esc(t('reader.largeView'))}</button></div>
      ${!journalState.items.some(item => item.id === id) ? `<p class="hint">${esc(t('journals.outsidePage'))}</p>` : ''}
      <div class="doc-status">${statusTag(j.status)}<span class="dim small">${esc(j.patroller_id)}</span></div>
      <h1 class="doc-title">${esc(j.title)}</h1>
      <dl class="doc-meta"><div><dt>${esc(t('journals.submitted'))}</dt><dd>${esc(when(j.submitted_at))}</dd></div><div><dt>${esc(t('journals.mission'))}</dt><dd>${esc(j.mission_id)}</dd></div><div><dt>${esc(t('journals.playbooks'))}</dt><dd>${esc((j.playbooks || []).join(', ') || '—')}</dd></div><div><dt>${esc(t('journals.duration'))}</dt><dd>${esc(dur)}</dd></div></dl>
      ${j.summary ? `<p>${esc(j.summary)}</p>` : ''}
      ${findings || resolved ? `<h2>${esc(t('journals.findings'))}</h2><ul class="findings">${findings}${resolved}</ul>` : ''}
      <div class="md">${j.html}</div>`;
    doc.scrollTop = 0;
    $('#jreader', doc).addEventListener('click', e => openReader({title: j.title, markdown: j.markdown, subtitle: `${j.patroller_id} · ${when(j.submitted_at)}`, sourceLabel: t('reader.saved'), trigger: e.currentTarget}));
  } catch (e) {
    if (request === journalDetailRequest && doc.isConnected) doc.innerHTML = `<div class="doc-actions">${journalBackButton()}</div><div class="empty">${esc(e.message)}<p><button type="button" class="btn ghost small" id="jretry">${esc(t('common.refresh'))}</button></p></div>`;
  } finally { if (request === journalDetailRequest && doc.isConnected) doc.removeAttribute('aria-busy'); }
}

// ---------- issues ----------
const issueState = {status: 'open', patroller: '', page: 1};
async function viewIssues(){
  const revision = renderRevision;
  const [result, pats] = await Promise.all([
    api('GET', '/api/v1/issues?' + pageQuery(issueState.page, {status: issueState.status, patroller: issueState.patroller, summary: 1})),
    api('GET', '/api/admin/patrollers')]);
  if (revision !== renderRevision) return '';
  issueState.page = result.page;
  const rows = result.issues.map(is => `<tr><td>${is.status === 'open' ? issueTag(is) : `<span class="tag t-ok">${esc(t('issues.closed'))}</span>`}</td>
    <td><b>${esc(issueText(is))}</b>${is.close_note ? `<div class="dim small">${esc(t('issues.closedBy', {who: is.closed_by ? (is.closed_by.kind === 'system' ? t('issues.system') : is.closed_by.name) : '', note: is.close_note}))}</div>` : ''}</td>
    <td>${esc(is.patroller_id)}</td><td>${esc(dateOnly(is.first_seen_at))}</td><td>${esc(t('issues.times', {n: is.report_count}))}</td>
    <td>${is.status === 'open' ? `<button type="button" class="btn ghost small" data-close-issue="${esc(is.id)}">${esc(t('common.close'))}</button>` : ''}</td></tr>`).join('');
  return `<section class="view on"><div class="head"><div><h1>${esc(t('nav.issues'))}</h1><div class="sub">${esc(t('issues.sub'))}</div></div></div>
    <div class="list-toolbar"><div class="filters" role="group" aria-label="${esc(t('issues.filter'))}">${['open', 'closed'].map(status => `<button type="button" class="chip" data-istatus="${status}" aria-pressed="${issueState.status === status}">${esc(t('issues.' + status + 'N', {n: result.counts?.[status] || 0}))}</button>`).join('')}</div><label>${esc(t('nav.patrollers'))}<select id="issue-patroller">${patrollerOptions(pats.patrollers, issueState.patroller)}</select></label></div>
    ${rows ? `<div class="scroll bounded-table"><table class="tbl"><thead><tr><th>${esc(t('issues.status'))}</th><th>${esc(t('issues.details'))}</th><th>${esc(t('nav.patrollers'))}</th><th>${esc(t('issues.firstSeenCol'))}</th><th>${esc(t('issues.reports'))}</th><th></th></tr></thead><tbody>${rows}</tbody></table></div>`
      : `<div class="panel empty"><b>${esc(t(issueState.status === 'open' ? 'issues.none' : 'issues.noneClosed'))}</b></div>`}${pager('issues', result)}</section>`;
}
afterRender.issues = root => {
  $$('[data-istatus]', root).forEach(button => button.addEventListener('click', () => { issueState.status = button.dataset.istatus; issueState.page = 1; render(); }));
  $('#issue-patroller', root).addEventListener('change', e => { issueState.patroller = e.target.value; issueState.page = 1; render(); });
  bindPager(root, 'issues', page => { issueState.page = page; return render(); });
  $$('[data-close-issue]', root).forEach(button => button.addEventListener('click', async () => {
    const note = await noteDialog(t('issues.closeTitle'), t('issues.closeNote'), t('common.close'));
    if (!note) return;
    try { await api('POST', `/api/admin/issues/${encodeURIComponent(button.dataset.closeIssue)}/close`, {note: note.note}); toast(t('issues.closedToast')); refreshCounts(); render(); } catch (error) { fail(error); }
  }));
};

// ---------- playbooks ----------
let patrollerCache = [];
const playbookState = {group: '', page: 1, selected: '', current: null, draft: null, result: null};
const playbookHistory = {id: '', page: 1, request: 0};
async function playbookPage(){
  return api('GET', '/api/v1/playbooks?' + pageQuery(playbookState.page, {summary: 1, group: playbookState.group || 'active'}));
}
function playbookRows(result){
  return result.playbooks.map(pb => {
    const pending = playbookState.group === 'pending';
    const key = pending ? `draft/${pb.id}/${pb.version}` : `edit/${pb.id}`;
    const sub = pending ? `${authorName(pb.author)}, ${when(pb.updated_at)}` : t('playbooks.versionPatrollers', {v: pb.version, n: pb.patroller_count});
    return `<button type="button" class="pbrow${pending ? ' draft' : ''}" data-pb="${esc(key)}" aria-pressed="${key === playbookState.selected}"><b>${esc(pb.name)}${pending ? ` v${pb.version}` : ''}</b><span>${esc(sub)}</span></button>`;
  }).join('') || `<div class="empty">${esc(t('playbooks.none'))}</div>`;
}
function playbookGroups(result){
  return selectOptions(['pending', 'active', 'inactive'].map(group => [group, `${t('playbooks.' + group)} (${result.counts?.[group] || 0})`]), playbookState.group);
}
async function viewPlaybooks(arg){
  const revision = renderRevision;
  if (!playbookState.group && arg) playbookState.group = arg.startsWith('draft/') ? 'pending' : 'active';
  let [result, pats] = await Promise.all([playbookPage(), api('GET', '/api/admin/patrollers')]);
  if (revision !== renderRevision) return '';
  if (!playbookState.group){
    playbookState.group = result.counts.pending ? 'pending' : result.counts.active ? 'active' : 'inactive';
    if (playbookState.group !== 'active') result = await playbookPage();
  }
  if (revision !== renderRevision) return '';
  playbookState.result = result; playbookState.page = result.page; patrollerCache = pats.patrollers;
  const first = result.playbooks[0];
  const selected = arg || (first ? (playbookState.group === 'pending' ? `draft/${first.id}/${first.version}` : `edit/${first.id}`) : 'new');
  playbookState.selected = selected;
  const [mode, id, version] = selected.split('/');
  let pane, current = null, draft = null;
  if (mode === 'edit' || mode === 'draft'){
    try {
      [current, draft] = await Promise.all([
        api('GET', '/api/v1/playbooks/' + encodeURIComponent(id) + '?view=current'),
        mode === 'draft' ? api('GET', `/api/v1/playbooks/${encodeURIComponent(id)}/versions/${encodeURIComponent(version)}`) : Promise.resolve(null)]);
    } catch (e) { if (e.status !== 404) throw e; }
    if (revision !== renderRevision) return '';
    pane = current ? (draft ? draftPane(current, draft) : editPane(current)) : `<div class="panel empty">${esc(t('playbooks.gone'))}</div>`;
  } else pane = editPane(null);
  playbookState.current = current; playbookState.draft = draft;
  if (playbookHistory.id !== id){ playbookHistory.id = id || ''; playbookHistory.page = 1; }
  return `<section class="view on workspace-view"><div class="head"><div><h1>${esc(t('nav.playbooks'))}</h1><div class="sub">${esc(t('playbooks.sub'))}</div></div><button type="button" class="btn" data-go="#/playbooks/new">${esc(t('playbooks.add'))}</button></div>
    <div class="pb-wrap"><aside class="pb-sidebar"><div class="list-toolbar"><label>${esc(t('playbooks.list'))}<select id="pb-group">${playbookGroups(result)}</select></label></div><div id="pb-list" aria-label="${esc(t('playbooks.list'))}">${playbookRows(result)}</div><div id="pb-pagination">${pager('playbooks', result)}</div></aside><div class="pb-detail" tabindex="0" aria-label="${esc(t('playbooks.instructions'))}">${pane}</div></div></section>`;
}
let playbookListRequest = 0;
async function updatePlaybookList(){
  const list = $('#pb-list'), pagination = $('#pb-pagination'), select = $('#pb-group');
  if (!list || !pagination) return;
  const request = ++playbookListRequest, result = await playbookPage();
  if (request !== playbookListRequest || !list.isConnected) return;
  playbookState.page = result.page; playbookState.result = result;
  list.innerHTML = playbookRows(result); list.scrollTop = 0;
  select.innerHTML = playbookGroups(result);
  pagination.innerHTML = pager('playbooks', result);
  bindPager(pagination, 'playbooks', page => { playbookState.page = page; return updatePlaybookList(); });
}
function historyRows(versions){
  return versions.map(v => `<li><button type="button" class="version-link" data-history-version="${v.version}" aria-label="${esc(t('playbooks.viewVersion', {n: v.version}))}">v${v.version}</button><span>${esc(t('status.v.' + v.status))}. ${esc(authorName(v.author))}${v.decided_by?.kind === 'admin' ? ', ' + esc(t('playbooks.decidedByAdmin')) : ''}${v.reason ? ' — ' + esc(v.reason.split('\n')[0]) : ''}</span><span class="dim small">${esc(dateOnly(v.created_at))}</span></li>`).join('');
}
async function updatePlaybookHistory(){
  const container = $('#pb-history'); if (!container || !playbookHistory.id) return;
  const request = ++playbookHistory.request, id = playbookHistory.id;
  try {
    const result = await api('GET', `/api/v1/playbooks/${encodeURIComponent(id)}/versions?` + pageQuery(playbookHistory.page));
    if (request !== playbookHistory.request || !container.isConnected) return;
    playbookHistory.page = result.page;
    container.innerHTML = `<ul class="history">${historyRows(result.versions)}</ul>${pager('versions', result)}`;
    bindPager(container, 'versions', page => { playbookHistory.page = page; return updatePlaybookHistory(); });
  } catch (e) { if (container.isConnected && request === playbookHistory.request) container.innerHTML = `<div class="form-error">${esc(e.message)}</div>`; }
}
function authorName(a){ if (!a) return ''; if (a.kind === 'admin') return t('playbooks.byAdmin'); if (a.kind === 'writer') return a.name; return a.name || a.kind; }

function lineDiff(a, b){
  const x = a.split('\n'), y = b.split('\n'), n = x.length, m = y.length;
  if (n * m > 400000) return [...x.map(l => ['del', l]), ...y.map(l => ['add', l])];
  const L = Array.from({length: n + 1}, () => new Uint16Array(m + 1));
  for (let i = n - 1; i >= 0; i--) for (let j = m - 1; j >= 0; j--) L[i][j] = x[i] === y[j] ? L[i+1][j+1] + 1 : Math.max(L[i+1][j], L[i][j+1]);
  const out = []; let i = 0, j = 0;
  while (i < n && j < m){ if (x[i] === y[j]) { out.push(['same', x[i]]); i++; j++; } else if (L[i+1][j] >= L[i][j+1]) out.push(['del', x[i++]]); else out.push(['add', y[j++]]); }
  while (i < n) out.push(['del', x[i++]]); while (j < m) out.push(['add', y[j++]]);
  return out;
}
function diffHtml(a, b){
  const lines = lineDiff(a, b), out = [];
  for (let k = 0; k < lines.length; k++){
    const [kind, text] = lines[k];
    if (kind !== 'same'){ out.push(`<div class="${kind}">${esc(text) || ' '}</div>`); continue; }
    const near = [-2,-1,1,2].some(d => lines[k+d] && lines[k+d][0] !== 'same');
    if (near) out.push(`<div>${esc(text) || ' '}</div>`);
    else if (!out.length || !out[out.length - 1].startsWith('<div class="skip"')) out.push('<div class="skip" data-n="1"></div>');
    else { const last = out.pop(); const n = +last.match(/data-n="(\d+)"/)[1] + 1; out.push(`<div class="skip" data-n="${n}"></div>`); }
  }
  return out.map(s => s.replace(/<div class="skip" data-n="(\d+)"><\/div>/, (_, n) => `<div class="skip">${esc(t('playbooks.unchangedLines', {n}))}</div>`)).join('');
}
function setDiff(oldList, newList){
  const o = new Set(oldList || []), n = new Set(newList || []);
  return [...[...n].map(c => o.has(c) ? `<span class="cmd">${esc(c)}</span>` : `<span class="cmd add">${esc(c)}</span>`), ...[...o].filter(c => !n.has(c)).map(c => `<span class="cmd del">${esc(c)}</span>`)].join('') || `<span class="dim small">${esc(t('playbooks.noCommands'))}</span>`;
}
function draftPane(pb, v){
  const base = pb.versions.find(x => x.status === 'active') || {instructions: '', allowed_commands: [], patrollers: [], deadline_minutes: v.deadline_minutes, version: 0, name: v.name};
  const reasons = (v.approval_reasons || []).map(r => t('playbooks.reason.' + r)).join(' ');
  // States written before base_version was always serialized lack the field; treat that as 0.
  const draftBase = v.base_version ?? 0;
  const stale = base.version !== draftBase;
  return `<div class="panel">
    <div class="review-head"><div><span class="tag t-warn">${esc(t('playbooks.pending'))}</span><h2>${esc(base.version ? t('playbooks.fromTo', {name: v.name, from: base.version, to: v.version}) : t('playbooks.newDraft', {name: v.name}))}</h2>
      <div class="dim small">${esc(t('playbooks.writtenBy', {who: authorName(v.author), when: when(v.created_at)}))}</div></div>
      <div style="display:flex;gap:8px"><button class="btn ghost" data-decide="reject" data-id="${esc(pb.id)}" data-ver="${v.version}">${esc(t('playbooks.reject'))}</button><button class="btn" data-decide="approve" data-id="${esc(pb.id)}" data-ver="${v.version}" ${stale ? 'disabled' : ''}>${esc(t('playbooks.approve'))}</button></div></div>
    <div class="gate"><svg width="18" height="18" viewBox="0 0 18 18" aria-hidden="true"><path d="M9 1.5 17 16H1Z" fill="none" stroke="#8A5B00" stroke-width="1.6" stroke-linejoin="round"/><path d="M9 7v4M9 13v.5" stroke="#8A5B00" stroke-width="1.8" stroke-linecap="round"/></svg>
      <div><b>${esc(reasons)}</b> ${esc(t('playbooks.gateRule'))}${stale ? `<br><b>${esc(t('playbooks.stale', {base: draftBase, active: base.version}))}</b>` : ''}</div></div>
    <h2>${esc(t('playbooks.reasonTitle'))}</h2><div class="reason">${v.reason ? esc(v.reason).replace(/\n/g, '<br>') : `<span class="dim">${esc(t('playbooks.noReason'))}</span>`}</div>
    <h2>${esc(t('playbooks.commandChanges'))}</h2><div class="cmds" style="margin-bottom:20px">${setDiff(base.allowed_commands, v.allowed_commands)}</div>
    <h2>${esc(t('playbooks.patrollerChanges'))}</h2><div class="cmds" style="margin-bottom:20px">${setDiff(base.patrollers, v.patrollers)}</div>
    <div class="field-heading"><h2>${esc(t('playbooks.instructionChanges'))}</h2><button type="button" class="btn ghost small" id="pb-draft-reader">${esc(t('reader.manual'))}</button></div><div class="diff">${diffHtml(base.instructions, v.instructions)}</div>
    <div class="dim small">${esc(t('playbooks.deadlineLine', {n: v.deadline_minutes}))}</div></div>`;
}
const deadlineOptions = [30, 60, 120, 360, 720];
function editPane(pb){
  const v = pb ? (pb.versions.find(x => x.status === 'active') || pb.versions[pb.versions.length - 1]) : {name: '', instructions: '', allowed_commands: [], patrollers: [], deadline_minutes: 60, version: 0};
  const checks = patrollerCache.map(p => `<label><input type="checkbox" name="patrollers" value="${esc(p.id)}" ${v.patrollers.includes(p.id) ? 'checked' : ''}> ${esc(p.id)}</label>`).join('') || `<span class="dim small">${esc(t('playbooks.noPatrollers'))}</span>`;
  const opts = [...new Set([...deadlineOptions, v.deadline_minutes])].sort((a, b) => a - b).map(n => `<option value="${n}" ${n === v.deadline_minutes ? 'selected' : ''}>${esc(t('playbooks.deadlineOpt', {n}))}</option>`).join('');
  return `<form class="panel" id="pb-form" data-id="${pb ? esc(pb.id) : ''}" data-base="${pb && pb.versions.some(x => x.status === 'active') ? v.version : 0}">
    <div class="field"><label for="pb-name">${esc(t('playbooks.name'))}</label><input id="pb-name" name="name" value="${esc(v.name)}" required maxlength="80"></div>
    <div class="field"><label>${esc(t('playbooks.patrollers'))}</label><div class="assign">${checks}</div></div>
    <div class="field"><div class="field-heading"><label for="pb-body">${esc(t('playbooks.instructions'))}</label><button type="button" class="btn ghost small" id="pb-reader">${esc(t('reader.manual'))}</button></div><textarea id="pb-body" name="instructions" required>${esc(v.instructions)}</textarea><div class="hint">${esc(t('playbooks.instructionsHint'))}</div></div>
    <div class="field"><label for="pb-cmd">${esc(t('playbooks.commands'))}</label><div class="cmds" id="pb-cmds">${v.allowed_commands.map(cmdChip).join('')}</div>
      <div class="cmd-edit"><input id="pb-cmd" placeholder="${esc(t('playbooks.commandPlaceholder'))}" maxlength="200"><button type="button" class="btn ghost small" id="pb-cmd-add">${esc(t('common.add'))}</button></div>
      <div class="hint">${esc(t('playbooks.commandsHint'))}</div></div>
    <div class="field" style="max-width:280px"><label for="pb-deadline">${esc(t('playbooks.deadline'))}</label><select id="pb-deadline" name="deadline_minutes">${opts}</select><div class="hint">${esc(t('playbooks.deadlineHint'))}</div></div>
    ${pb ? `<div class="field"><label>${esc(t('playbooks.history'))}</label><div id="pb-history"><div class="dim small">${esc(t('common.loading'))}</div></div></div>` : ''}
    <div class="row-actions">${pb ? `<button type="button" class="btn ghost" id="pb-delete" style="margin-right:auto">${esc(t('common.delete'))}</button>` : ''}<button class="btn">${esc(t(pb ? 'playbooks.saveVersion' : 'playbooks.create'))}</button></div></form>`;
}
const cmdChip = c => `<span class="cmd" data-cmd="${esc(c)}">${esc(c)}<button type="button" class="x" aria-label="${esc(t('common.remove'))}">×</button></span>`;
afterRender.playbooks = root => {
  $('#pb-list', root).addEventListener('click', e => { const button = e.target.closest('[data-pb]'); if (button) go('#/playbooks/' + button.dataset.pb); });
  $('#pb-group', root).addEventListener('change', async e => { playbookState.group = e.target.value; playbookState.page = 1; try { await updatePlaybookList(); } catch (error) { fail(error); } });
  bindPager(root, 'playbooks', page => { playbookState.page = page; return updatePlaybookList(); });
  const draftReader = $('#pb-draft-reader', root);
  if (draftReader) draftReader.addEventListener('click', e => { const v = playbookState.draft; openReader({title: v.name, markdown: v.instructions, subtitle: `v${v.version}`, sourceLabel: t('reader.draft'), trigger: e.currentTarget}); });
  $$('[data-decide]', root).forEach(b => b.addEventListener('click', async () => {
    const approve = b.dataset.decide === 'approve';
    const r = await noteDialog(t(approve ? 'playbooks.approveTitle' : 'playbooks.rejectTitle'), t('playbooks.decisionNote'), t(approve ? 'playbooks.approve' : 'playbooks.reject'));
    if (!r) return;
    try { await api('POST', `/api/admin/playbooks/${encodeURIComponent(b.dataset.id)}/versions/${b.dataset.ver}/${approve ? 'approve' : 'reject'}`, {note: r.note}); toast(t(approve ? 'playbooks.approved' : 'playbooks.rejected')); await refreshCounts(); go('#/playbooks/edit/' + b.dataset.id); } catch (e) { fail(e); }
  }));
  const form = $('#pb-form', root); if (!form) return;
  $('#pb-reader', form).addEventListener('click', e => openReader({title: $('#pb-name', form).value || t('nav.playbooks'), markdown: $('#pb-body', form).value, subtitle: form.dataset.base === '0' ? '' : `v${form.dataset.base}`, sourceLabel: t('reader.preview'), trigger: e.currentTarget}));
  const history = $('#pb-history', form);
  if (history){
    updatePlaybookHistory();
    history.addEventListener('click', async e => {
      const button = e.target.closest('[data-history-version]'); if (!button) return;
      button.disabled = true;
      const request = ++readerRequest;
      try {
        const version = await api('GET', `/api/v1/playbooks/${encodeURIComponent(form.dataset.id)}/versions/${button.dataset.historyVersion}`);
        if (request === readerRequest && history.isConnected && button.isConnected) openReader({title: version.name, markdown: version.instructions, subtitle: `v${version.version} · ${t('status.v.' + version.status)}`, sourceLabel: t('reader.saved'), trigger: button});
      } catch (error) { fail(error); } finally { button.disabled = false; }
    });
  }
  const cmds = $('#pb-cmds', form), input = $('#pb-cmd', form);
  const addCmd = () => { const c = input.value.trim(); if (!c) return; if (!$$('[data-cmd]', cmds).some(el => el.dataset.cmd === c)) cmds.insertAdjacentHTML('beforeend', cmdChip(c)); input.value = ''; input.focus(); };
  $('#pb-cmd-add', form).addEventListener('click', addCmd);
  input.addEventListener('keydown', e => { if (e.key === 'Enter') { e.preventDefault(); addCmd(); } });
  cmds.addEventListener('click', e => { if (e.target.classList.contains('x')) e.target.parentElement.remove(); });
  form.addEventListener('submit', async e => {
    e.preventDefault();
    const fd = new FormData(form);
    const body = {name: fd.get('name'), instructions: fd.get('instructions'), patrollers: fd.getAll('patrollers'), allowed_commands: $$('[data-cmd]', cmds).map(el => el.dataset.cmd), deadline_minutes: +fd.get('deadline_minutes')};
    try {
      if (form.dataset.id){ body.base_version = +form.dataset.base; await api('POST', `/api/admin/playbooks/${encodeURIComponent(form.dataset.id)}/versions`, body); toast(t('playbooks.saved')); playbookHistory.page = 1; render(); }
      else { const res = await api('POST', '/api/admin/playbooks', body); toast(t('playbooks.created')); go('#/playbooks/edit/' + res.playbook_id); }
    } catch (ex) { fail(ex); }
  });
  const del = $('#pb-delete', form);
  if (del) del.addEventListener('click', async () => {
    const r = await openDialog(`<form><h2>${esc(t('playbooks.deleteTitle'))}</h2><p>${esc(t('playbooks.deleteBody'))}</p><div class="row-actions"><button type="button" class="btn ghost" data-close>${esc(t('common.cancel'))}</button><button class="btn">${esc(t('common.delete'))}</button></div></form>`);
    if (!r) return;
    try { await api('DELETE', '/api/admin/playbooks/' + encodeURIComponent(form.dataset.id)); toast(t('playbooks.deleted')); go('#/playbooks'); } catch (ex) { fail(ex); }
  });
};

// ---------- directives ----------
const directiveState = {active: 1, ended: 1, requests: {active: 0, ended: 0}};
function directivePanel(status, result){
  const active = status === 'active';
  const items = result.directives.map(d => {
    const expiry = d.expiry === 'until' ? t('directives.untilDate', {date: dateOnly(d.until)}) : t('directives.expiry.' + d.expiry);
    return `<li><span class="tag t-info">${esc(d.target || t('directives.all'))}</span><div><div class="title">${esc(d.title)}</div><div class="dim small">${esc(expiry)}, ${esc(t('directives.handled', {n: (d.handled || []).length}))}</div></div>${active ? `<button type="button" class="btn ghost small" data-end="${esc(d.id)}">${esc(t('directives.end'))}</button>` : `<span class="dim small">${esc(dateOnly(d.ended_at))}</span>`}</li>`;
  }).join('');
  return `<h2>${esc(t('directives.' + status))} <span class="dim small">(${result.total})</span></h2><div class="directive-scroll">${items ? `<ul class="list">${items}</ul>` : `<div class="empty">${esc(t(active ? 'directives.none' : 'directives.noneEnded'))}</div>`}</div>${pager('directives-' + status, result)}`;
}
async function updateDirectivePage(status){
  const area = $('#directives-' + status); if (!area) return;
  const request = ++directiveState.requests[status];
  const result = await api('GET', '/api/admin/directives?' + pageQuery(directiveState[status], {status}));
  if (request !== directiveState.requests[status] || !area.isConnected) return;
  directiveState[status] = result.page; area.innerHTML = directivePanel(status, result);
  bindPager(area, 'directives-' + status, page => { directiveState[status] = page; return updateDirectivePage(status); });
}
async function viewDirectives(){
  const revision = renderRevision;
  const [active, ended, pats] = await Promise.all([
    api('GET', '/api/admin/directives?' + pageQuery(directiveState.active, {status: 'active'})),
    api('GET', '/api/admin/directives?' + pageQuery(directiveState.ended, {status: 'ended'})), api('GET', '/api/admin/patrollers')]);
  if (revision !== renderRevision) return '';
  directiveState.active = active.page; directiveState.ended = ended.page;
  const targets = pats.patrollers.map(p => `<option value="${esc(p.id)}">${esc(p.id)}</option>`).join('');
  return `<section class="view on"><div class="head"><div><h1>${esc(t('nav.directives'))}</h1><div class="sub">${esc(t('directives.sub'))}</div></div></div>
    <div class="dir-wrap"><form class="panel" id="dir-form"><h2>${esc(t('directives.new'))}</h2>
      <div class="field"><label for="d-to">${esc(t('directives.target'))}</label><select id="d-to" name="target"><option value="">${esc(t('directives.allPatrollers'))}</option>${targets}</select></div>
      <div class="field"><label for="d-title">${esc(t('directives.title'))}</label><input id="d-title" name="title" required maxlength="120"></div>
      <div class="field"><label for="d-body">${esc(t('directives.body'))}</label><textarea id="d-body" name="body" required style="min-height:130px;font-family:inherit"></textarea></div>
      <div class="inline-form"><div class="field"><label for="d-exp">${esc(t('directives.validFor'))}</label><select id="d-exp" name="expiry"><option value="once">${esc(t('directives.expiry.once'))}</option><option value="days3">${esc(t('directives.days', {n: 3}))}</option><option value="days7">${esc(t('directives.days', {n: 7}))}</option><option value="manual">${esc(t('directives.expiry.manual'))}</option></select></div></div>
      <div class="row-actions"><button class="btn">${esc(t('today.leaveDirective'))}</button></div></form>
      <div class="directive-panels"><div class="panel" id="directives-active">${directivePanel('active', active)}</div><div class="panel" id="directives-ended">${directivePanel('ended', ended)}</div></div></div></section>`;
}
afterRender.directives = root => {
  const form = $('#dir-form', root);
  form.addEventListener('submit', async e => {
    e.preventDefault();
    const fd = Object.fromEntries(new FormData(form));
    const body = {title: fd.title, body: fd.body, target: fd.target, expiry: fd.expiry};
    if (fd.expiry.startsWith('days')){ body.expiry = 'until'; body.until = new Date(Date.now() + (+fd.expiry.slice(4)) * 86400000).toISOString(); }
    try {
      await api('POST', '/api/admin/directives', body); toast(t('directives.created')); form.reset(); directiveState.active = 1;
      await Promise.all([updateDirectivePage('active'), updateDirectivePage('ended')]);
    } catch (error) { fail(error); }
  });
  for (const status of ['active', 'ended']){
    const area = $('#directives-' + status, root);
    bindPager(area, 'directives-' + status, page => { directiveState[status] = page; return updateDirectivePage(status); });
    area.addEventListener('click', async e => {
      const button = e.target.closest('[data-end]'); if (!button || button.disabled) return;
      button.disabled = true;
      try { await api('POST', `/api/admin/directives/${encodeURIComponent(button.dataset.end)}/end`); await Promise.all([updateDirectivePage('active'), updateDirectivePage('ended')]); }
      catch (error) { fail(error); button.disabled = false; }
    });
  }
};

// ---------- patrollers ----------
const patrollerState = {page: 1, items: [], request: 0};
function patrollerCards(items){
  return items.map(p => {
    const books = (p.playbooks || []).map(v => `${v.name} v${v.version}`);
    return `<div class="pat" data-patroller="${esc(p.id)}"><div class="pat-h"><b>${esc(p.id)}</b>${p.enabled ? '' : `<span class="tag t-wait">${esc(t('state.disabled'))}</span>`}</div>
      <dl><dt>${esc(t('patrollers.label'))}</dt><dd>${esc(p.label || '—')}</dd>
      <dt>${esc(t('patrollers.expected'))}</dt><dd>${esc(t('patrollers.daily', {range: hhmm(p.window_start_minute) + '–' + hhmm(p.window_start_minute + p.window_minutes)}))}</dd>
      <dt>${esc(t('patrollers.lastSeen'))}</dt><dd>${esc(when(p.last_seen_at) || t('patrollers.never'))}</dd>
      <dt>${esc(t('patrollers.playbooks'))}</dt><dd class="assigned-books">${esc(books.join(', ') || '—')}</dd>
      <dt>${esc(t('patrollers.credential'))}</dt><dd>${esc(p.credential_expires_at ? t('patrollers.credValid', {date: dateOnly(p.credential_expires_at)}) : t('patrollers.credNone'))}</dd></dl>
      <div class="pat-actions"><button type="button" class="btn ghost small" data-pedit="${esc(p.id)}">${esc(t('common.edit'))}</button><button type="button" class="btn ghost small" data-preg="${esc(p.id)}">${esc(t('patrollers.issueReg'))}</button><button type="button" class="btn ghost small" data-ptoggle="${esc(p.id)}" data-enabled="${p.enabled}">${esc(t(p.enabled ? 'patrollers.disable' : 'patrollers.enable'))}</button><button type="button" class="btn ghost small" data-pdel="${esc(p.id)}">${esc(t('common.delete'))}</button></div></div>`;
  }).join('');
}
function patrollerList(result){
  return `${result.patrollers.length ? `<div class="pat-grid bounded-cards">${patrollerCards(result.patrollers)}</div>` : `<div class="panel empty"><b>${esc(t('today.noPatrollers'))}</b>${esc(t('patrollers.noneSub'))}</div>`}${pager('patrollers', result)}`;
}
async function updatePatrollerPage(){
  const area = $('#pat-list-area'); if (!area) return;
  const request = ++patrollerState.request;
  const result = await api('GET', '/api/admin/patrollers?' + pageQuery(patrollerState.page, {summary: 1}));
  if (request !== patrollerState.request || !area.isConnected) return;
  patrollerState.items = result.patrollers; patrollerState.page = result.page;
  area.innerHTML = patrollerList(result);
  bindPager(area, 'patrollers', page => { patrollerState.page = page; return updatePatrollerPage(); });
}
async function viewPatrollers(){
  const revision = renderRevision;
  const result = await api('GET', '/api/admin/patrollers?' + pageQuery(patrollerState.page, {summary: 1}));
  if (revision !== renderRevision) return '';
  patrollerState.items = result.patrollers; patrollerState.page = result.page;
  return `<section class="view on"><div class="head"><div><h1>${esc(t('nav.patrollers'))}</h1><div class="sub">${esc(t('patrollers.sub'))}</div></div></div><div id="pat-list-area">${patrollerList(result)}</div>
    <form class="enroll" id="pat-form" style="display:block"><b>${esc(t('patrollers.add'))}</b>
      <div class="inline-form" style="margin-top:12px"><div class="field"><label for="p-id">${esc(t('patrollers.id'))}</label><input id="p-id" name="id" required maxlength="48" pattern="[a-z0-9._\\-]+" placeholder="web-01"></div>
      <div class="field"><label for="p-label">${esc(t('patrollers.label'))}</label><input id="p-label" name="label" maxlength="64"></div>
      <div class="field"><label for="p-start">${esc(t('patrollers.windowStart'))}</label><input id="p-start" name="start" type="time" value="03:00" required></div>
      <div class="field"><label for="p-len">${esc(t('patrollers.windowLen'))}</label><select id="p-len" name="len"><option value="30">${esc(t('patrollers.minutes', {n: 30}))}</option><option value="60" selected>${esc(t('patrollers.hours', {n: 1}))}</option><option value="120">${esc(t('patrollers.hours', {n: 2}))}</option><option value="240">${esc(t('patrollers.hours', {n: 4}))}</option></select></div></div>
      <div class="row-actions" style="border:0;margin-top:0"><button class="btn">${esc(t('patrollers.addButton'))}</button></div></form></section>`;
}
const toMinutes = v => { const [h, m] = v.split(':').map(Number); return h * 60 + m; };
afterRender.patrollers = root => {
  const form = $('#pat-form', root), area = $('#pat-list-area', root);
  bindPager(area, 'patrollers', page => { patrollerState.page = page; return updatePatrollerPage(); });
  form.addEventListener('submit', async e => {
    e.preventDefault(); const fd = Object.fromEntries(new FormData(form));
    try { await api('POST', '/api/admin/patrollers', {id: fd.id.trim().toLowerCase(), label: fd.label, window_start_minute: toMinutes(fd.start), window_minutes: +fd.len}); toast(t('patrollers.added')); form.reset(); await updatePatrollerPage(); refreshCounts(); } catch (error) { fail(error); }
  });
  area.addEventListener('click', async e => {
    const button = e.target.closest('[data-pedit],[data-preg],[data-ptoggle],[data-pdel]'); if (!button || button.disabled) return;
    button.disabled = true;
    try {
      if (button.dataset.pedit){
        const p = patrollerState.items.find(row => row.id === button.dataset.pedit); if (!p) return;
        const result = await openDialog(`<form><h2>${esc(p.id)}</h2><div class="field"><label for="e-label">${esc(t('patrollers.label'))}</label><input id="e-label" name="label" value="${esc(p.label)}" maxlength="64"></div><div class="field"><label for="e-start">${esc(t('patrollers.windowStart'))}</label><input id="e-start" name="start" type="time" value="${hhmm(p.window_start_minute)}" required></div><div class="field"><label for="e-len">${esc(t('patrollers.windowLenMinutes'))}</label><input id="e-len" name="len" type="number" min="10" max="1440" value="${p.window_minutes}" required></div><p class="hint">${esc(t('patrollers.windowHint'))}</p><div class="row-actions"><button type="button" class="btn ghost" data-close>${esc(t('common.cancel'))}</button><button class="btn">${esc(t('common.save'))}</button></div></form>`);
        if (!result) return;
        await api('PATCH', '/api/admin/patrollers/' + encodeURIComponent(p.id), {label: result.label, window_start_minute: toMinutes(result.start), window_minutes: +result.len});
      } else if (button.dataset.preg){
        const result = await api('POST', `/api/admin/patrollers/${encodeURIComponent(button.dataset.preg)}/registration`);
        const example = `curl -X POST ${location.origin}/api/v1/enroll -H 'Content-Type: application/json' -d '{"registration_token":"${result.secret}"}'`;
        await secretDialog(t('patrollers.regTitle', {id: button.dataset.preg}), t('patrollers.regBody'), result.secret, `<p class="hint">${esc(t('patrollers.regExample'))}</p><div class="secret">${esc(example)}</div>`);
        return;
      } else if (button.dataset.ptoggle){
        await api('PATCH', '/api/admin/patrollers/' + encodeURIComponent(button.dataset.ptoggle), {enabled: button.dataset.enabled !== 'true'});
      } else {
        const result = await openDialog(`<form><h2>${esc(t('patrollers.deleteTitle', {id: button.dataset.pdel}))}</h2><p>${esc(t('patrollers.deleteBody'))}</p><div class="row-actions"><button type="button" class="btn ghost" data-close>${esc(t('common.cancel'))}</button><button class="btn">${esc(t('common.delete'))}</button></div></form>`);
        if (!result) return;
        await api('DELETE', '/api/admin/patrollers/' + encodeURIComponent(button.dataset.pdel));
      }
      await updatePatrollerPage(); refreshCounts();
    } catch (error) { fail(error); } finally { button.disabled = false; }
  });
};

// ---------- access ----------
const tokenState = {page: 1, kind: '', status: 'active', request: 0};
function tokenList(result){
  const now = Date.now();
  const scopes = {writer: ['scope.readPlaybooks', 'scope.writeDrafts', 'scope.readJournals', 'scope.readIssues'], patroller: ['scope.ownMissions', 'scope.ownJournals'], enrollment: ['scope.enroll']};
  const rows = result.tokens.map(token => {
    const live = isZero(token.revoked_at) && new Date(token.expires_at) > now;
    return `<tr${live ? '' : ' class="dim"'}><td><b>${esc(token.name)}</b><div class="dim small">${esc(token.id)}</div></td><td>${esc(t('role.' + token.kind))}</td><td><div class="scopes">${(scopes[token.kind] || []).map(scope => `<span class="scope">${esc(t(scope))}</span>`).join('')}</div></td><td>${esc(when(token.last_used_at) || '—')}</td><td>${esc(live ? dateOnly(token.expires_at) : isZero(token.revoked_at) ? t('access.expired') : t('access.revoked'))}</td><td>${live ? `<button type="button" class="btn ghost small" data-revoke="${esc(token.id)}">${esc(t('access.revoke'))}</button>` : ''}</td></tr>`;
  }).join('');
  return `${rows ? `<div class="scroll bounded-table"><table class="tbl"><thead><tr><th>${esc(t('access.name'))}</th><th>${esc(t('access.role'))}</th><th>${esc(t('access.scopes'))}</th><th>${esc(t('access.lastUsed'))}</th><th>${esc(t('access.expires'))}</th><th></th></tr></thead><tbody>${rows}</tbody></table></div>` : `<div class="panel empty">${esc(t('access.none'))}</div>`}${pager('tokens', result)}`;
}
async function tokenPage(){ return api('GET', '/api/admin/tokens?' + pageQuery(tokenState.page, {kind: tokenState.kind, status: tokenState.status})); }
async function updateTokenPage(){
  const area = $('#token-list-area'); if (!area) return;
  const request = ++tokenState.request, result = await tokenPage();
  if (request !== tokenState.request || !area.isConnected) return;
  tokenState.page = result.page; area.innerHTML = tokenList(result);
  bindPager(area, 'tokens', page => { tokenState.page = page; return updateTokenPage(); });
}
async function viewAccess(){
  const revision = renderRevision, result = await tokenPage();
  if (revision !== renderRevision) return '';
  tokenState.page = result.page;
  return `<section class="view on"><div class="head"><div><h1>${esc(t('nav.access'))}</h1><div class="sub">${esc(t('access.sub'))}</div></div><button type="button" class="btn" id="issue-writer">${esc(t('access.issueWriter'))}</button></div>
    <div class="role-cards">
      <div class="pat"><div class="pat-h"><b>${esc(t('role.admin'))}</b><span class="tag t-info">${esc(t('access.webLogin'))}</span></div><p>${esc(t('access.adminDesc'))}</p></div>
      <div class="pat"><div class="pat-h"><b>${esc(t('role.patroller'))}</b><span class="tag t-info">${esc(t('access.perServer'))}</span></div><p>${esc(t('access.patrollerDesc'))}</p></div>
      <div class="pat"><div class="pat-h"><b>${esc(t('role.writer'))}</b><span class="tag t-info">${esc(t('access.apiToken'))}</span></div><p>${esc(t('access.writerDesc'))}</p></div></div>
    <div class="list-toolbar"><label>${esc(t('issues.status'))}<select id="token-status">${selectOptions([['', t('filters.allStatuses')], ['active', t('access.active')], ['expired', t('access.expired')], ['revoked', t('access.revoked')]], tokenState.status)}</select></label><label>${esc(t('access.role'))}<select id="token-kind">${selectOptions([['', t('filters.allRoles')], ...['writer', 'patroller', 'enrollment'].map(kind => [kind, t('role.' + kind)])], tokenState.kind)}</select></label></div><div id="token-list-area">${tokenList(result)}</div>
    <p class="dim small" style="margin-top:12px">${esc(t('access.hashNote'))}</p>
    <form class="panel" id="pw-form" style="margin-top:22px;max-width:520px"><h2>${esc(t('access.changePassword'))}</h2>
      <div class="field"><label for="pw-cur">${esc(t('access.currentPassword'))}</label><input id="pw-cur" name="current" type="password" autocomplete="current-password" required></div>
      <div class="field"><label for="pw-new">${esc(t('access.newPassword'))}</label><input id="pw-new" name="next" type="password" autocomplete="new-password" minlength="12" required><div class="hint">${esc(t('access.passwordHint'))}</div></div>
      <div class="row-actions"><button class="btn">${esc(t('access.changePassword'))}</button></div></form></section>`;
}
afterRender.access = root => {
  bindPager(root, 'tokens', page => { tokenState.page = page; return updateTokenPage(); });
  for (const key of ['status', 'kind']) $('#token-' + key, root).addEventListener('change', async e => { tokenState[key] = e.target.value; tokenState.page = 1; try { await updateTokenPage(); } catch (error) { fail(error); } });
  $('#issue-writer', root).addEventListener('click', async () => {
    const r = await openDialog(`<form><h2>${esc(t('access.issueWriter'))}</h2>
      <div class="field"><label for="w-name">${esc(t('access.name'))}</label><input id="w-name" name="name" required maxlength="64" placeholder="playbook-writer"></div>
      <div class="field"><label for="w-days">${esc(t('access.lifetime'))}</label><select id="w-days" name="days"><option value="30">${esc(t('directives.days', {n: 30}))}</option><option value="90">${esc(t('directives.days', {n: 90}))}</option><option value="180" selected>${esc(t('directives.days', {n: 180}))}</option><option value="365">${esc(t('directives.days', {n: 365}))}</option></select></div>
      <div class="row-actions"><button type="button" class="btn ghost" data-close>${esc(t('common.cancel'))}</button><button class="btn">${esc(t('access.issue'))}</button></div></form>`);
    if (!r) return;
    try { const res = await api('POST', '/api/admin/tokens', {name: r.name, lifetime_days: +r.days}); await secretDialog(t('access.issuedTitle'), t('access.issuedBody'), res.secret); await updateTokenPage(); } catch (e) { fail(e); }
  });
  $('#token-list-area', root).addEventListener('click', async e => {
    const button = e.target.closest('[data-revoke]'); if (!button || button.disabled) return;
    button.disabled = true;
    try { await api('DELETE', '/api/admin/tokens/' + encodeURIComponent(button.dataset.revoke)); toast(t('access.revokedToast')); await updateTokenPage(); }
    catch (error) { fail(error); button.disabled = false; }
  });
  $('#pw-form', root).addEventListener('submit', async e => {
    e.preventDefault();
    const fd = Object.fromEntries(new FormData(e.target));
    try { await api('POST', '/api/admin/password', fd); toast(t('access.passwordChanged')); showGate('login'); } catch (ex) { fail(ex.status === 401 ? new Error(t('access.wrongPassword')) : ex); }
  });
};

// ---------- static text & language ----------
document.addEventListener('click', e => { const g = e.target.closest('[data-go]'); if (g) { e.preventDefault(); go(g.dataset.go); } });
function applyStatic(root = document){
  $$('[data-t]', root).forEach(el => { el.textContent = t(el.dataset.t); });
  $$('[data-t-aria]', root).forEach(el => el.setAttribute('aria-label', t(el.dataset.tAria)));
}
function initLanguage(){
  $$('.lang-select').forEach(sel => {
    sel.addEventListener('change', () => { I18N.setPreference(sel.value); syncLanguageUI(); if (!$('#app').hidden) render(); else showGate(gateMode); });
  });
  syncLanguageUI();
}
function syncLanguageUI(){
  document.documentElement.lang = I18N.lang;
  $$('.lang-select').forEach(sel => {
    sel.innerHTML = `<option value="system">${esc(t('nav.system', {lang: I18N.names[I18N.systemLang()]}))}</option>` + Object.entries(I18N.names).map(([k, v]) => `<option value="${k}">${esc(v)}</option>`).join('');
    sel.value = I18N.preference;
  });
  applyStatic();
  if (meName) $('#whoami').textContent = t('nav.signedIn', {login: meName});
}

initLanguage();
start();
