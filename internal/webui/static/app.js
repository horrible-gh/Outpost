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
    const ov = await api('GET', '/api/admin/overview');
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
async function render(){
  const {name, arg} = route();
  $$('nav.side button[data-view]').forEach(b => b.dataset.view === name ? b.setAttribute('aria-current', 'page') : b.removeAttribute('aria-current'));
  const main = $('#main');
  try {
    main.innerHTML = await views[name](arg);
    applyStatic(main);
    const hook = afterRender[name]; if (hook) hook(main, arg);
  } catch (e) {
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
async function viewToday(){
  const [ov, issues, journals] = await Promise.all([
    refreshCounts(), api('GET', '/api/v1/issues?status=open&limit=5'), api('GET', '/api/v1/journals?limit=5')]);
  if (!ov) throw new ApiError(0, t('common.loadFailed'));
  const roster = ov.roster || [];
  const reported = roster.filter(r => r.state === 'done' || r.state === 'findings').length;
  const missed = roster.filter(r => r.state === 'missed' || r.state === 'not_started');
  const findings = roster.filter(r => r.state === 'findings');
  let verdict, alert = false;
  if (!roster.length) verdict = t('today.noPatrollers');
  else if (missed.length === 1) { verdict = t('today.oneMissed', {id: missed[0].patroller.id}); alert = true; }
  else if (missed.length > 1) { verdict = t('today.manyMissed', {n: missed.length}); alert = true; }
  else if (findings.length) verdict = t('today.findings', {n: findings.length});
  else if (reported === roster.length) verdict = t('today.allDone');
  else verdict = t('today.progress', {done: reported, total: roster.length});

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
      note = r.journal.findings?.length ? t('today.nFindings', {n: r.journal.findings.length}) : t('today.noIssues');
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
  const journalItems = (journals.journals || []).map(j => `<li>${statusTag(j.status)}<div><a class="title lnk" href="#/journals/${esc(j.id)}">${esc(j.title)}</a><div class="dim small">${esc(j.patroller_id)} ${esc(when(j.submitted_at))}</div></div><span class="dim small">${esc(t('today.nFindingsShort', {n: (j.findings || []).length}))}</span></li>`).join('');
  return `<section class="view on">
    <div class="head"><div><h1>${esc(dayTitle)}</h1><div class="sub">${esc(t('today.sub', {done: reported, total: roster.length}))}</div></div>
      <button class="btn ghost" data-go="#/directives">${esc(t('today.leaveDirective'))}</button></div>
    <div class="roster"><div class="roster-top"><div class="verdict${alert ? '' : ' calm'}">${esc(verdict)}</div>
      <div class="legend"><span><i style="background:var(--pine-soft);border:1px dashed #9DB8B5"></i>${esc(t('today.legendWindow'))}</span><span><i style="background:var(--ok);border-radius:50%"></i>${esc(t('today.legendOk'))}</span><span><i style="background:var(--amber);border-radius:50%"></i>${esc(t('today.legendFindings'))}</span><span><i style="border:2px solid var(--red);border-radius:50%"></i>${esc(t('today.legendIssued'))}</span></div></div>
      ${roster.length ? `<div class="scroll"><div class="board">${board}</div></div>` : `<div class="empty"><b>${esc(t('today.noPatrollers'))}</b><a class="lnk" href="#/patrollers">${esc(t('today.addPatroller'))}</a></div>`}</div>
    ${ov.pending_drafts ? `<div class="notice"><div><b>${esc(t('today.draftsWaiting', {n: ov.pending_drafts}))}</b><div class="dim small">${esc(t('today.draftsWaitingSub'))}</div></div><button class="btn" data-go="#/playbooks">${esc(t('common.review'))}</button></div>` : ''}
    <div class="grid2">
      <div class="panel"><div class="head" style="margin-bottom:10px"><h2 style="margin:0">${esc(t('today.openIssues'))}</h2><a class="lnk small" href="#/issues">${esc(t('common.viewAll'))}</a></div>
        ${issueItems ? `<ul class="list">${issueItems}</ul>` : `<div class="empty">${esc(t('issues.none'))}</div>`}</div>
      <div class="panel"><div class="head" style="margin-bottom:10px"><h2 style="margin:0">${esc(t('today.recentJournals'))}</h2><a class="lnk small" href="#/journals">${esc(t('common.viewAll'))}</a></div>
        ${journalItems ? `<ul class="list">${journalItems}</ul>` : `<div class="empty">${esc(t('journals.none'))}</div>`}</div>
    </div></section>`;
}

// ---------- journals ----------
const journalState = {patroller: '', items: [], more: false};
async function viewJournals(arg){
  const [list, pats] = await Promise.all([
    api('GET', '/api/v1/journals?limit=30' + (journalState.patroller ? '&patroller=' + encodeURIComponent(journalState.patroller) : '')),
    api('GET', '/api/admin/patrollers')]);
  journalState.items = list.journals; journalState.more = list.journals.length === 30;
  const chips = [['', t('common.all')], ...pats.patrollers.map(p => [p.id, p.id])].map(([id, label]) =>
    `<button class="chip" data-jfilter="${esc(id)}" aria-pressed="${id === journalState.patroller}">${esc(label)}</button>`).join('');
  return `<section class="view on"><div class="head"><div><h1>${esc(t('nav.journals'))}</h1><div class="sub">${esc(t('journals.sub', {n: list.total}))}</div></div></div>
    <div class="journal-wrap"><div><div class="filters" role="group" aria-label="${esc(t('journals.filter'))}">${chips}</div>
      <div id="jlist" role="listbox" aria-label="${esc(t('journals.list'))}">${journalRows(journalState.items, arg)}</div>
      ${journalState.more ? `<button class="btn ghost small more" id="jmore">${esc(t('common.more'))}</button>` : ''}</div>
      <article class="doc" id="jdoc" aria-live="polite">${journalState.items.length ? '' : `<div class="empty"><b>${esc(t('journals.none'))}</b>${esc(t('journals.noneSub'))}</div>`}</article></div></section>`;
}
function journalRows(items, selected){
  return items.map(j => `<button class="jrow" role="option" data-jid="${esc(j.id)}" aria-selected="${j.id === selected}"><div class="r1"><b>${esc(j.title)}</b>${statusTag(j.status)}</div><div class="r2">${esc(j.patroller_id)}, ${esc(when(j.submitted_at))}</div></button>`).join('');
}
afterRender.journals = (root, arg) => {
  $$('[data-jfilter]', root).forEach(b => b.addEventListener('click', () => { journalState.patroller = b.dataset.jfilter; render(); }));
  $('#jlist', root).addEventListener('click', e => { const b = e.target.closest('.jrow'); if (b) go('#/journals/' + b.dataset.jid); });
  const more = $('#jmore', root);
  if (more) more.addEventListener('click', async () => {
    const last = journalState.items[journalState.items.length - 1];
    try {
      const list = await api('GET', `/api/v1/journals?limit=30&before=${encodeURIComponent(last.id)}` + (journalState.patroller ? '&patroller=' + encodeURIComponent(journalState.patroller) : ''));
      journalState.items.push(...list.journals);
      $('#jlist', root).insertAdjacentHTML('beforeend', journalRows(list.journals, arg));
      if (list.journals.length < 30) more.remove();
    } catch (e) { fail(e); }
  });
  const id = arg || (journalState.items[0] && journalState.items[0].id);
  if (id) showJournal(id);
};
async function showJournal(id){
  const doc = $('#jdoc'); if (!doc) return;
  $$('.jrow').forEach(b => b.setAttribute('aria-selected', b.dataset.jid === id));
  try {
    const j = await api('GET', '/api/v1/journals/' + encodeURIComponent(id));
    const dur = j.duration_seconds ? t('journals.minutes', {n: Math.max(1, Math.round(j.duration_seconds / 60))}) : '—';
    const findings = (j.findings || []).map(f => `<li class="${f.severity === 'info' ? 'closed' : ''}">${esc(f.message)}</li>`).join('');
    const resolved = (j.resolved || []).map(r => `<li class="closed">${esc(t('journals.resolvedItem', {id: r.issue_id}))}: ${esc(r.note)}</li>`).join('');
    doc.innerHTML = `<div style="display:flex;gap:10px;align-items:center">${statusTag(j.status)}<span class="dim small">${esc(j.patroller_id)}</span></div>
      <h1 style="font-size:23px;margin-top:8px">${esc(j.title)}</h1>
      <dl class="doc-meta"><div><dt>${esc(t('journals.submitted'))}</dt><dd>${esc(when(j.submitted_at))}</dd></div><div><dt>${esc(t('journals.mission'))}</dt><dd>${esc(j.mission_id)}</dd></div><div><dt>${esc(t('journals.playbooks'))}</dt><dd>${esc((j.playbooks || []).join(', ') || '—')}</dd></div><div><dt>${esc(t('journals.duration'))}</dt><dd>${esc(dur)}</dd></div></dl>
      ${j.summary ? `<p>${esc(j.summary)}</p>` : ''}
      ${findings || resolved ? `<h2>${esc(t('journals.findings'))}</h2><ul class="findings">${findings}${resolved}</ul>` : ''}
      <div class="md">${j.html}</div>`;
  } catch (e) { doc.innerHTML = `<div class="empty">${esc(e.message)}</div>`; }
}

// ---------- issues ----------
let issueStatus = 'open';
async function viewIssues(){
  const [open, closed] = await Promise.all([api('GET', '/api/v1/issues?status=open&limit=500'), api('GET', '/api/v1/issues?status=closed&limit=100')]);
  const list = issueStatus === 'open' ? open.issues : closed.issues;
  const rows = list.map(is => `<tr><td>${issueStatus === 'open' ? issueTag(is) : `<span class="tag t-ok">${esc(t('issues.closed'))}</span>`}</td>
    <td><b>${esc(issueText(is))}</b>${is.close_note ? `<div class="dim small">${esc(t('issues.closedBy', {who: is.closed_by ? (is.closed_by.kind === 'system' ? t('issues.system') : is.closed_by.name) : '', note: is.close_note}))}</div>` : ''}</td>
    <td>${esc(is.patroller_id)}</td><td>${esc(dateOnly(is.first_seen_at))}</td><td>${esc(t('issues.times', {n: is.report_count}))}</td>
    <td>${is.status === 'open' ? `<button class="btn ghost small" data-close-issue="${esc(is.id)}">${esc(t('common.close'))}</button>` : ''}</td></tr>`).join('');
  return `<section class="view on"><div class="head"><div><h1>${esc(t('nav.issues'))}</h1><div class="sub">${esc(t('issues.sub'))}</div></div>
    <div class="filters" role="group" aria-label="${esc(t('issues.filter'))}"><button class="chip" data-istatus="open" aria-pressed="${issueStatus === 'open'}">${esc(t('issues.openN', {n: open.issues.length}))}</button><button class="chip" data-istatus="closed" aria-pressed="${issueStatus === 'closed'}">${esc(t('issues.closedN', {n: closed.issues.length}))}</button></div></div>
    ${rows ? `<div class="scroll"><table class="tbl"><thead><tr><th>${esc(t('issues.status'))}</th><th>${esc(t('issues.details'))}</th><th>${esc(t('nav.patrollers'))}</th><th>${esc(t('issues.firstSeenCol'))}</th><th>${esc(t('issues.reports'))}</th><th></th></tr></thead><tbody>${rows}</tbody></table></div>`
      : `<div class="panel empty"><b>${esc(t(issueStatus === 'open' ? 'issues.none' : 'issues.noneClosed'))}</b></div>`}</section>`;
}
afterRender.issues = root => {
  $$('[data-istatus]', root).forEach(b => b.addEventListener('click', () => { issueStatus = b.dataset.istatus; render(); }));
  $$('[data-close-issue]', root).forEach(b => b.addEventListener('click', async () => {
    const r = await noteDialog(t('issues.closeTitle'), t('issues.closeNote'), t('common.close'));
    if (!r) return;
    try { await api('POST', `/api/admin/issues/${encodeURIComponent(b.dataset.closeIssue)}/close`, {note: r.note}); toast(t('issues.closedToast')); refreshCounts(); render(); } catch (e) { fail(e); }
  }));
};

// ---------- playbooks ----------
let playbookCache = [], patrollerCache = [], writerApply = 'direct';
async function viewPlaybooks(arg){
  const [pbs, pats, st] = await Promise.all([api('GET', '/api/v1/playbooks'), api('GET', '/api/admin/patrollers'), api('GET', '/api/admin/settings')]);
  playbookCache = pbs.playbooks; patrollerCache = pats.patrollers; writerApply = st.writer_apply;
  const drafts = [], active = [], inactive = [];
  for (const pb of playbookCache){
    for (const v of pb.versions) if (v.status === 'pending') drafts.push({pb, v});
    const a = pb.versions.find(v => v.status === 'active');
    (a ? active : inactive).push({pb, v: a || pb.versions[pb.versions.length - 1]});
  }
  let sel = arg;
  if (!sel) sel = drafts.length ? `draft/${drafts[0].pb.id}/${drafts[0].v.version}` : active.length ? `edit/${active[0].pb.id}` : 'new';
  const row = (key, title, sub, extra = '') => `<button class="pbrow${extra}" data-pb="${esc(key)}" aria-selected="${key === sel}"><b>${esc(title)}</b><span>${esc(sub)}</span></button>`;
  let list = '';
  if (drafts.length) list += `<div class="pb-group">${esc(t('playbooks.pending'))}</div>` + drafts.map(({pb, v}) => row(`draft/${pb.id}/${v.version}`, `${v.name} v${v.version}`, `${authorName(v.author)}, ${when(v.created_at)}`, ' draft')).join('');
  if (active.length) list += `<div class="pb-group">${esc(t('playbooks.active'))}</div>` + active.map(({pb, v}) => row(`edit/${pb.id}`, v.name, t('playbooks.versionPatrollers', {v: v.version, n: v.patrollers.length}))).join('');
  if (inactive.length) list += `<div class="pb-group">${esc(t('playbooks.inactive'))}</div>` + inactive.map(({pb, v}) => row(`edit/${pb.id}`, v.name, t('status.v.' + v.status))).join('');
  if (!list) list = `<div class="empty">${esc(t('playbooks.none'))}</div>`;

  const [mode, id, ver] = sel.split('/');
  let pane;
  if (mode === 'draft'){
    const pb = playbookCache.find(p => p.id === id), v = pb && pb.versions.find(x => String(x.version) === ver);
    pane = pb && v ? draftPane(pb, v) : `<div class="panel empty">${esc(t('playbooks.gone'))}</div>`;
  } else if (mode === 'edit'){
    const pb = playbookCache.find(p => p.id === id);
    pane = pb ? editPane(pb) : `<div class="panel empty">${esc(t('playbooks.gone'))}</div>`;
  } else pane = editPane(null);
  return `<section class="view on"><div class="head"><div><h1>${esc(t('nav.playbooks'))}</h1><div class="sub">${esc(t('playbooks.sub'))}</div></div>
    <button class="btn" data-go="#/playbooks/new">${esc(t('playbooks.add'))}</button></div>
    <div class="pb-wrap"><div role="listbox" aria-label="${esc(t('playbooks.list'))}">${list}</div><div>${pane}</div></div></section>`;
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
    <h2>${esc(t('playbooks.instructionChanges'))}</h2><div class="diff">${diffHtml(base.instructions, v.instructions)}</div>
    <div class="dim small">${esc(t('playbooks.deadlineLine', {n: v.deadline_minutes}))}</div></div>`;
}
const deadlineOptions = [30, 60, 120, 360, 720];
function editPane(pb){
  const v = pb ? (pb.versions.find(x => x.status === 'active') || pb.versions[pb.versions.length - 1]) : {name: '', instructions: '', allowed_commands: [], patrollers: [], deadline_minutes: 60, version: 0};
  const checks = patrollerCache.map(p => `<label><input type="checkbox" name="patrollers" value="${esc(p.id)}" ${v.patrollers.includes(p.id) ? 'checked' : ''}> ${esc(p.id)}</label>`).join('') || `<span class="dim small">${esc(t('playbooks.noPatrollers'))}</span>`;
  const opts = [...new Set([...deadlineOptions, v.deadline_minutes])].sort((a, b) => a - b).map(n => `<option value="${n}" ${n === v.deadline_minutes ? 'selected' : ''}>${esc(t('playbooks.deadlineOpt', {n}))}</option>`).join('');
  const history = pb ? pb.versions.slice().reverse().map(x => `<li><span class="v">v${x.version}</span><span>${esc(t('status.v.' + x.status))}. ${esc(authorName(x.author))}${x.decided_by && x.decided_by.kind === 'admin' ? ', ' + esc(t('playbooks.decidedByAdmin')) : ''}${x.reason ? ' — ' + esc(x.reason.split('\n')[0]) : ''}</span><span class="dim small">${esc(dateOnly(x.created_at))}</span></li>`).join('') : '';
  return `<form class="panel" id="pb-form" data-id="${pb ? esc(pb.id) : ''}" data-base="${pb && pb.versions.some(x => x.status === 'active') ? v.version : 0}">
    <div class="field"><label for="pb-name">${esc(t('playbooks.name'))}</label><input id="pb-name" name="name" value="${esc(v.name)}" required maxlength="80"></div>
    <div class="field"><label>${esc(t('playbooks.patrollers'))}</label><div class="assign">${checks}</div></div>
    <div class="field"><label for="pb-body">${esc(t('playbooks.instructions'))}</label><textarea id="pb-body" name="instructions" required>${esc(v.instructions)}</textarea><div class="hint">${esc(t('playbooks.instructionsHint'))}</div></div>
    <div class="field"><label for="pb-cmd">${esc(t('playbooks.commands'))}</label><div class="cmds" id="pb-cmds">${v.allowed_commands.map(cmdChip).join('')}</div>
      <div class="cmd-edit"><input id="pb-cmd" placeholder="${esc(t('playbooks.commandPlaceholder'))}" maxlength="200"><button type="button" class="btn ghost small" id="pb-cmd-add">${esc(t('common.add'))}</button></div>
      <div class="hint">${esc(t(writerApply === 'review' ? 'playbooks.commandsHint' : 'playbooks.commandsHintDirect'))}</div></div>
    <div class="field" style="max-width:280px"><label for="pb-deadline">${esc(t('playbooks.deadline'))}</label><select id="pb-deadline" name="deadline_minutes">${opts}</select><div class="hint">${esc(t('playbooks.deadlineHint'))}</div></div>
    ${pb ? `<div class="field"><label>${esc(t('playbooks.history'))}</label><ul class="history">${history}</ul></div>` : ''}
    <div class="row-actions">${pb ? `<button type="button" class="btn ghost" id="pb-delete" style="margin-right:auto">${esc(t('common.delete'))}</button>` : ''}<button class="btn">${esc(t(pb ? 'playbooks.saveVersion' : 'playbooks.create'))}</button></div></form>`;
}
const cmdChip = c => `<span class="cmd" data-cmd="${esc(c)}">${esc(c)}<button type="button" class="x" aria-label="${esc(t('common.remove'))}">×</button></span>`;
afterRender.playbooks = root => {
  $$('[data-pb]', root).forEach(b => b.addEventListener('click', () => go('#/playbooks/' + b.dataset.pb)));
  $$('[data-decide]', root).forEach(b => b.addEventListener('click', async () => {
    const approve = b.dataset.decide === 'approve';
    const r = await noteDialog(t(approve ? 'playbooks.approveTitle' : 'playbooks.rejectTitle'), t('playbooks.decisionNote'), t(approve ? 'playbooks.approve' : 'playbooks.reject'));
    if (!r) return;
    try { await api('POST', `/api/admin/playbooks/${encodeURIComponent(b.dataset.id)}/versions/${b.dataset.ver}/${approve ? 'approve' : 'reject'}`, {note: r.note}); toast(t(approve ? 'playbooks.approved' : 'playbooks.rejected')); await refreshCounts(); go('#/playbooks/edit/' + b.dataset.id); } catch (e) { fail(e); }
  }));
  const form = $('#pb-form', root); if (!form) return;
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
      if (form.dataset.id){ body.base_version = +form.dataset.base; await api('POST', `/api/admin/playbooks/${encodeURIComponent(form.dataset.id)}/versions`, body); toast(t('playbooks.saved')); render(); }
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
async function viewDirectives(){
  const [dirs, pats] = await Promise.all([api('GET', '/api/admin/directives'), api('GET', '/api/admin/patrollers')]);
  const activeDirs = dirs.directives.filter(d => isZero(d.ended_at)).reverse();
  const ended = dirs.directives.filter(d => !isZero(d.ended_at)).reverse().slice(0, 20);
  const targets = pats.patrollers.map(p => `<option value="${esc(p.id)}">${esc(p.id)}</option>`).join('');
  const expiryText = d => d.expiry === 'until' ? t('directives.untilDate', {date: dateOnly(d.until)}) : t('directives.expiry.' + d.expiry);
  const item = (d, live) => `<li><span class="tag t-info">${esc(d.target || t('directives.all'))}</span><div><div class="title">${esc(d.title)}</div><div class="dim small">${esc(expiryText(d))}, ${esc(t('directives.handled', {n: (d.handled || []).length}))}</div></div>${live ? `<button class="btn ghost small" data-end="${esc(d.id)}">${esc(t('directives.end'))}</button>` : `<span class="dim small">${esc(dateOnly(d.ended_at))}</span>`}</li>`;
  return `<section class="view on"><div class="head"><div><h1>${esc(t('nav.directives'))}</h1><div class="sub">${esc(t('directives.sub'))}</div></div></div>
    <div class="dir-wrap"><form class="panel" id="dir-form"><h2>${esc(t('directives.new'))}</h2>
      <div class="field"><label for="d-to">${esc(t('directives.target'))}</label><select id="d-to" name="target"><option value="">${esc(t('directives.allPatrollers'))}</option>${targets}</select></div>
      <div class="field"><label for="d-title">${esc(t('directives.title'))}</label><input id="d-title" name="title" required maxlength="120"></div>
      <div class="field"><label for="d-body">${esc(t('directives.body'))}</label><textarea id="d-body" name="body" required style="min-height:130px;font-family:inherit"></textarea></div>
      <div class="inline-form"><div class="field"><label for="d-exp">${esc(t('directives.validFor'))}</label><select id="d-exp" name="expiry"><option value="once">${esc(t('directives.expiry.once'))}</option><option value="days3">${esc(t('directives.days', {n: 3}))}</option><option value="days7">${esc(t('directives.days', {n: 7}))}</option><option value="manual">${esc(t('directives.expiry.manual'))}</option></select></div></div>
      <div class="row-actions"><button class="btn">${esc(t('today.leaveDirective'))}</button></div></form>
    <div><div class="panel"><h2>${esc(t('directives.active'))}</h2>${activeDirs.length ? `<ul class="list">${activeDirs.map(d => item(d, true)).join('')}</ul>` : `<div class="empty">${esc(t('directives.none'))}</div>`}</div>
      ${ended.length ? `<div class="panel" style="margin-top:18px"><h2>${esc(t('directives.ended'))}</h2><ul class="list">${ended.map(d => item(d, false)).join('')}</ul></div>` : ''}</div></div></section>`;
}
afterRender.directives = root => {
  $('#dir-form', root).addEventListener('submit', async e => {
    e.preventDefault();
    const fd = Object.fromEntries(new FormData(e.target));
    const body = {title: fd.title, body: fd.body, target: fd.target, expiry: fd.expiry};
    if (fd.expiry.startsWith('days')){ body.expiry = 'until'; body.until = new Date(Date.now() + (+fd.expiry.slice(4)) * 86400000).toISOString(); }
    try { await api('POST', '/api/admin/directives', body); toast(t('directives.created')); render(); } catch (ex) { fail(ex); }
  });
  $$('[data-end]', root).forEach(b => b.addEventListener('click', async () => {
    try { await api('POST', `/api/admin/directives/${encodeURIComponent(b.dataset.end)}/end`); render(); } catch (e) { fail(e); }
  }));
};

// ---------- patrollers ----------
async function viewPatrollers(){
  const [pats, pbs, tokens] = await Promise.all([api('GET', '/api/admin/patrollers'), api('GET', '/api/v1/playbooks'), api('GET', '/api/admin/tokens')]);
  const now = Date.now();
  const cards = pats.patrollers.map(p => {
    const books = pbs.playbooks.map(pb => pb.versions.find(v => v.status === 'active')).filter(v => v && v.patrollers.includes(p.id)).map(v => `${v.name} v${v.version}`);
    const cred = tokens.tokens.filter(tk => tk.kind === 'patroller' && tk.patroller_id === p.id && isZero(tk.revoked_at) && new Date(tk.expires_at) > now)[0];
    return `<div class="pat"><div class="pat-h"><b>${esc(p.id)}</b>${p.enabled ? '' : `<span class="tag t-wait">${esc(t('state.disabled'))}</span>`}</div>
      <dl><dt>${esc(t('patrollers.label'))}</dt><dd>${esc(p.label || '—')}</dd>
      <dt>${esc(t('patrollers.expected'))}</dt><dd>${esc(t('patrollers.daily', {range: hhmm(p.window_start_minute) + '–' + hhmm(p.window_start_minute + p.window_minutes)}))}</dd>
      <dt>${esc(t('patrollers.lastSeen'))}</dt><dd>${esc(when(p.last_seen_at) || t('patrollers.never'))}</dd>
      <dt>${esc(t('patrollers.playbooks'))}</dt><dd>${esc(books.join(', ') || '—')}</dd>
      <dt>${esc(t('patrollers.credential'))}</dt><dd>${esc(cred ? t('patrollers.credValid', {date: dateOnly(cred.expires_at)}) : t('patrollers.credNone'))}</dd></dl>
      <div style="display:flex;gap:8px;margin-top:14px;flex-wrap:wrap"><button class="btn ghost small" data-pedit="${esc(p.id)}">${esc(t('common.edit'))}</button><button class="btn ghost small" data-preg="${esc(p.id)}">${esc(t('patrollers.issueReg'))}</button><button class="btn ghost small" data-ptoggle="${esc(p.id)}" data-enabled="${p.enabled}">${esc(t(p.enabled ? 'patrollers.disable' : 'patrollers.enable'))}</button><button class="btn ghost small" data-pdel="${esc(p.id)}">${esc(t('common.delete'))}</button></div></div>`;
  }).join('');
  return `<section class="view on"><div class="head"><div><h1>${esc(t('nav.patrollers'))}</h1><div class="sub">${esc(t('patrollers.sub'))}</div></div></div>
    ${cards ? `<div class="pat-grid">${cards}</div>` : `<div class="panel empty"><b>${esc(t('today.noPatrollers'))}</b>${esc(t('patrollers.noneSub'))}</div>`}
    <form class="enroll" id="pat-form" style="display:block"><b>${esc(t('patrollers.add'))}</b>
      <div class="inline-form" style="margin-top:12px"><div class="field"><label for="p-id">${esc(t('patrollers.id'))}</label><input id="p-id" name="id" required maxlength="48" pattern="[a-z0-9._\\-]+" placeholder="web-01"></div>
      <div class="field"><label for="p-label">${esc(t('patrollers.label'))}</label><input id="p-label" name="label" maxlength="64"></div>
      <div class="field"><label for="p-start">${esc(t('patrollers.windowStart'))}</label><input id="p-start" name="start" type="time" value="03:00" required></div>
      <div class="field"><label for="p-len">${esc(t('patrollers.windowLen'))}</label><select id="p-len" name="len"><option value="30">${esc(t('patrollers.minutes', {n: 30}))}</option><option value="60" selected>${esc(t('patrollers.hours', {n: 1}))}</option><option value="120">${esc(t('patrollers.hours', {n: 2}))}</option><option value="240">${esc(t('patrollers.hours', {n: 4}))}</option></select></div></div>
      <div class="row-actions" style="border:0;margin-top:0"><button class="btn">${esc(t('patrollers.addButton'))}</button></div></form></section>`;
}
const toMinutes = v => { const [h, m] = v.split(':').map(Number); return h * 60 + m; };
afterRender.patrollers = root => {
  $('#pat-form', root).addEventListener('submit', async e => {
    e.preventDefault();
    const fd = Object.fromEntries(new FormData(e.target));
    try { await api('POST', '/api/admin/patrollers', {id: fd.id.trim().toLowerCase(), label: fd.label, window_start_minute: toMinutes(fd.start), window_minutes: +fd.len}); toast(t('patrollers.added')); render(); } catch (ex) { fail(ex); }
  });
  $$('[data-pedit]', root).forEach(b => b.addEventListener('click', async () => {
    const p = (await api('GET', '/api/admin/patrollers')).patrollers.find(x => x.id === b.dataset.pedit);
    const r = await openDialog(`<form><h2>${esc(p.id)}</h2>
      <div class="field"><label for="e-label">${esc(t('patrollers.label'))}</label><input id="e-label" name="label" value="${esc(p.label)}" maxlength="64"></div>
      <div class="field"><label for="e-start">${esc(t('patrollers.windowStart'))}</label><input id="e-start" name="start" type="time" value="${hhmm(p.window_start_minute)}" required></div>
      <div class="field"><label for="e-len">${esc(t('patrollers.windowLenMinutes'))}</label><input id="e-len" name="len" type="number" min="10" max="1440" value="${p.window_minutes}" required></div>
      <p class="hint">${esc(t('patrollers.windowHint'))}</p>
      <div class="row-actions"><button type="button" class="btn ghost" data-close>${esc(t('common.cancel'))}</button><button class="btn">${esc(t('common.save'))}</button></div></form>`);
    if (!r) return;
    try { await api('PATCH', '/api/admin/patrollers/' + encodeURIComponent(p.id), {label: r.label, window_start_minute: toMinutes(r.start), window_minutes: +r.len}); render(); } catch (e) { fail(e); }
  }));
  $$('[data-preg]', root).forEach(b => b.addEventListener('click', async () => {
    try {
      const res = await api('POST', `/api/admin/patrollers/${encodeURIComponent(b.dataset.preg)}/registration`);
      const example = `curl -X POST ${location.origin}/api/v1/enroll -H 'Content-Type: application/json' -d '{"registration_token":"${res.secret}"}'`;
      await secretDialog(t('patrollers.regTitle', {id: b.dataset.preg}), t('patrollers.regBody'), res.secret, `<p class="hint">${esc(t('patrollers.regExample'))}</p><div class="secret">${esc(example)}</div>`);
    } catch (e) { fail(e); }
  }));
  $$('[data-ptoggle]', root).forEach(b => b.addEventListener('click', async () => {
    try { await api('PATCH', '/api/admin/patrollers/' + encodeURIComponent(b.dataset.ptoggle), {enabled: b.dataset.enabled !== 'true'}); render(); } catch (e) { fail(e); }
  }));
  $$('[data-pdel]', root).forEach(b => b.addEventListener('click', async () => {
    const r = await openDialog(`<form><h2>${esc(t('patrollers.deleteTitle', {id: b.dataset.pdel}))}</h2><p>${esc(t('patrollers.deleteBody'))}</p><div class="row-actions"><button type="button" class="btn ghost" data-close>${esc(t('common.cancel'))}</button><button class="btn">${esc(t('common.delete'))}</button></div></form>`);
    if (!r) return;
    try { await api('DELETE', '/api/admin/patrollers/' + encodeURIComponent(b.dataset.pdel)); render(); } catch (e) { fail(e); }
  }));
};

// ---------- access ----------
async function viewAccess(){
  const [tokenRes, st] = await Promise.all([api('GET', '/api/admin/tokens'), api('GET', '/api/admin/settings')]);
  const tokens = tokenRes.tokens;
  const now = Date.now();
  const scopes = {writer: ['scope.readPlaybooks', 'scope.writeDrafts', 'scope.readJournals', 'scope.readIssues'], patroller: ['scope.ownMissions', 'scope.ownJournals'], enrollment: ['scope.enroll']};
  const rows = tokens.filter(tk => tk.kind !== 'enrollment' || (isZero(tk.revoked_at) && new Date(tk.expires_at) > now)).map(tk => {
    const live = isZero(tk.revoked_at) && new Date(tk.expires_at) > now;
    return `<tr${live ? '' : ' class="dim"'}><td><b>${esc(tk.name)}</b><div class="dim small">${esc(tk.id)}</div></td><td>${esc(t('role.' + tk.kind))}</td>
      <td><div class="scopes">${scopes[tk.kind].map(s => `<span class="scope">${esc(t(s))}</span>`).join('')}</div></td>
      <td>${esc(when(tk.last_used_at) || '—')}</td><td>${esc(live ? dateOnly(tk.expires_at) : isZero(tk.revoked_at) ? t('access.expired') : t('access.revoked'))}</td>
      <td>${live ? `<button class="btn ghost small" data-revoke="${esc(tk.id)}">${esc(t('access.revoke'))}</button>` : ''}</td></tr>`;
  }).join('');
  return `<section class="view on"><div class="head"><div><h1>${esc(t('nav.access'))}</h1><div class="sub">${esc(t('access.sub'))}</div></div><button class="btn" id="issue-writer">${esc(t('access.issueWriter'))}</button></div>
    <div class="role-cards">
      <div class="pat"><div class="pat-h"><b>${esc(t('role.admin'))}</b><span class="tag t-info">${esc(t('access.webLogin'))}</span></div><p>${esc(t('access.adminDesc'))}</p></div>
      <div class="pat"><div class="pat-h"><b>${esc(t('role.patroller'))}</b><span class="tag t-info">${esc(t('access.perServer'))}</span></div><p>${esc(t('access.patrollerDesc'))}</p></div>
      <div class="pat"><div class="pat-h"><b>${esc(t('role.writer'))}</b><span class="tag t-info">${esc(t('access.apiToken'))}</span></div><p>${esc(t(st.writer_apply === 'review' ? 'access.writerDesc' : 'access.writerDescDirect'))}</p></div></div>
    ${rows ? `<div class="scroll"><table class="tbl"><thead><tr><th>${esc(t('access.name'))}</th><th>${esc(t('access.role'))}</th><th>${esc(t('access.scopes'))}</th><th>${esc(t('access.lastUsed'))}</th><th>${esc(t('access.expires'))}</th><th></th></tr></thead><tbody>${rows}</tbody></table></div>` : `<div class="panel empty">${esc(t('access.none'))}</div>`}
    <p class="dim small" style="margin-top:12px">${esc(t('access.hashNote'))}</p>
    <form class="panel" id="writer-form" style="margin-top:22px;max-width:720px"><h2>${esc(t('access.writerApply'))}</h2>
      <div class="field"><label style="font-weight:400;display:flex;gap:8px;align-items:flex-start"><input type="radio" name="writer_apply" value="direct" style="width:auto;margin-top:5px" ${st.writer_apply === 'direct' ? 'checked' : ''}><span><b>${esc(t('access.applyDirect'))}</b><br><span class="dim small">${esc(t('access.applyDirectDesc'))}</span></span></label></div>
      <div class="field"><label style="font-weight:400;display:flex;gap:8px;align-items:flex-start"><input type="radio" name="writer_apply" value="review" style="width:auto;margin-top:5px" ${st.writer_apply === 'review' ? 'checked' : ''}><span><b>${esc(t('access.applyReview'))}</b><br><span class="dim small">${esc(t('access.applyReviewDesc'))}</span></span></label></div>
    </form>
    <form class="panel" id="pw-form" style="margin-top:22px;max-width:520px"><h2>${esc(t('access.changePassword'))}</h2>
      <div class="field"><label for="pw-cur">${esc(t('access.currentPassword'))}</label><input id="pw-cur" name="current" type="password" autocomplete="current-password" required></div>
      <div class="field"><label for="pw-new">${esc(t('access.newPassword'))}</label><input id="pw-new" name="next" type="password" autocomplete="new-password" minlength="12" required><div class="hint">${esc(t('access.passwordHint'))}</div></div>
      <div class="row-actions"><button class="btn">${esc(t('access.changePassword'))}</button></div></form></section>`;
}
afterRender.access = root => {
  $('#issue-writer', root).addEventListener('click', async () => {
    const r = await openDialog(`<form><h2>${esc(t('access.issueWriter'))}</h2>
      <div class="field"><label for="w-name">${esc(t('access.name'))}</label><input id="w-name" name="name" required maxlength="64" placeholder="playbook-writer"></div>
      <div class="field"><label for="w-days">${esc(t('access.lifetime'))}</label><select id="w-days" name="days"><option value="30">${esc(t('directives.days', {n: 30}))}</option><option value="90">${esc(t('directives.days', {n: 90}))}</option><option value="180" selected>${esc(t('directives.days', {n: 180}))}</option><option value="365">${esc(t('directives.days', {n: 365}))}</option></select></div>
      <div class="row-actions"><button type="button" class="btn ghost" data-close>${esc(t('common.cancel'))}</button><button class="btn">${esc(t('access.issue'))}</button></div></form>`);
    if (!r) return;
    try { const res = await api('POST', '/api/admin/tokens', {name: r.name, lifetime_days: +r.days}); await secretDialog(t('access.issuedTitle'), t('access.issuedBody'), res.secret); render(); } catch (e) { fail(e); }
  });
  $$('[data-revoke]', root).forEach(b => b.addEventListener('click', async () => {
    try { await api('DELETE', '/api/admin/tokens/' + encodeURIComponent(b.dataset.revoke)); toast(t('access.revokedToast')); render(); } catch (e) { fail(e); }
  }));
  $$('#writer-form input[name=writer_apply]', root).forEach(r => r.addEventListener('change', async () => {
    try { await api('PATCH', '/api/admin/settings', {writer_apply: r.value}); toast(t('access.settingSaved')); render(); } catch (e) { fail(e); }
  }));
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
