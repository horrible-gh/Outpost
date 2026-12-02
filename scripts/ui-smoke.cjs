#!/usr/bin/env node
'use strict';

// Optional browser integration check. Requires Playwright in the Node environment.
// OUTPOST_TEST_BINARY=/path/to/outpost OUTPOST_CHROMIUM=/path/to/chromium \
//   node scripts/ui-smoke.cjs
// Without OUTPOST_TEST_BINARY, builds with OUTPOST_GO (or go) into a temporary directory.
// All accounts, records and files are synthetic and removed after the check.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const net = require('node:net');
const crypto = require('node:crypto');
const {spawn, execFileSync} = require('node:child_process');
const {chromium} = require('playwright');

const root = path.resolve(__dirname, '..');
const temp = fs.mkdtempSync(path.join(os.tmpdir(), 'outpost-ui-smoke-'));
const dataDir = path.join(temp, 'data');
const password = 'synthetic-ui-password-2026';
const now = Date.now();
const date = hours => new Date(now + hours * 3600000).toISOString();
const actor = {kind: 'admin', id: 'ui-smoke', name: 'ui-smoke'};
const markdown = '# 순찰 기록\n\n**확인 완료**\n\n| 대상 | 결과 |\n| --- | --- |\n| 테스트 | 정상 |\n\n' +
  '```powershell\nGet-Service\n```\n\n' + Array.from({length: 100}, (_, i) => `## 확인 ${i + 1}\n\n긴 일지를 독립적으로 읽는 테스트 본문입니다.\n`).join('\n');

function seed() {
  fs.mkdirSync(path.join(dataDir, 'journals'), {recursive: true});
  const salt = 'synthetic-ui-smoke-salt';
  const state = {
    schema_version: 1,
    admin: {login: 'ui-smoke', salt, iterations: 210000, password_hash: crypto.pbkdf2Sync(password, salt, 210000, 32, 'sha256').toString('hex'), updated_at: date(0)},
    sessions: [], patrollers: [], playbooks: [], missions: [], journals: [], issues: [], directives: [], tokens: [],
    sequence: {j: 65, m: 65, is: 90, dir: 90, tok: 135, pb: 47},
  };
  for (let i = 0; i < 45; i++) state.patrollers.push({id: `pat-${String(i).padStart(2, '0')}`, label: `테스트 순찰자 ${i}`, enabled: false, window_start_minute: 180, window_minutes: 60, created_at: date(-2000 + i)});
  for (let i = 1; i <= 65; i++) {
    const patroller = `pat-${String((i - 1) % 3).padStart(2, '0')}`;
    const submitted = date(-(65 - i) * 24);
    const meta = {id: `j-${i}`, mission_id: `m-${i}`, patroller_id: patroller, submitted_at: submitted,
      status: ['normal', 'warning', 'danger', 'unknown'][(i - 1) % 4], title: `순찰 테스트 ${String(i).padStart(3, '0')}`,
      summary: '브라우저 회귀 검사 전용 기록', findings: [{key: 'fixture', severity: 'info', message: '합성 테스트 결과'}],
      next: ['다음 확인'], playbooks: ['pb-history@v45'], file: `j-${i}.md`};
    state.journals.push(meta);
    state.missions.push({id: `m-${i}`, patroller_id: patroller, issued_at: submitted, deadline: submitted, status: 'completed', journal_id: meta.id, completed_at: submitted, playbooks: []});
    fs.writeFileSync(path.join(dataDir, 'journals', meta.file), `<!-- outpost-journal ${JSON.stringify(meta)} -->\n${markdown}`);
  }
  for (let i = 1; i <= 90; i++) {
    state.issues.push({id: `is-${i}`, patroller_id: 'pat-00', key: `fixture-${i}`, kind: 'finding', severity: 'warning',
      message: `이슈 테스트 ${String(i).padStart(3, '0')}`, status: i <= 45 ? 'closed' : 'open',
      first_seen_at: date(-200 + i), last_seen_at: date(-200 + i), report_count: 1,
      journal_ids: ['j-1'], ...(i <= 45 ? {closed_at: date(-100 + i), closed_by: actor, close_note: '테스트 종료'} : {})});
    state.directives.push({id: `dir-${i}`, title: `지시 테스트 ${String(i).padStart(3, '0')}`, body: '합성 지시 본문', target: 'pat-00', expiry: 'manual',
      created_at: date(-200 + i), ...(i <= 45 ? {ended_at: date(-100 + i)} : {})});
  }
  for (let i = 1; i <= 135; i++) state.tokens.push({id: `tok-${i}`, name: `테스트 토큰 ${String(i).padStart(3, '0')}`, kind: 'writer', hash: 'synthetic-non-credential',
    created_at: date(-200 + i), expires_at: date(i > 90 ? -1 : 1000), ...(i > 45 && i <= 90 ? {revoked_at: date(-1)} : {})});
  const version = (n, status = 'active', name = '이력 테스트 교범') => ({version: n, status, name, instructions: `# 교범 버전 ${n}\n\n` + markdown,
    allowed_commands: ['Get-Service'], patrollers: ['pat-00'], deadline_minutes: 60, base_version: Math.max(0, n - 1), author: actor, reason: `버전 ${n} 기록`, created_at: date(-100 + n)});
  state.playbooks.push({id: 'pb-history', created_at: date(-100), versions: Array.from({length: 45}, (_, i) => version(i + 1, i === 44 ? 'active' : 'superseded'))});
  for (let i = 1; i <= 45; i++) state.playbooks.push({id: `pb-${i}`, created_at: date(-500 + i), versions: [version(1, 'active', `교범 테스트 ${String(i).padStart(3, '0')}`)]});
  state.playbooks.push({id: 'pb-drafts', created_at: date(-100), versions: Array.from({length: 45}, (_, i) => ({...version(i + 1, 'pending', '승인 대기 테스트'), base_version: 0, approval_reasons: ['new_playbook']}))});
  fs.writeFileSync(path.join(dataDir, 'outpost-state.json'), JSON.stringify(state));
}

async function unusedPort() {
  return new Promise((resolve, reject) => {
    const server = net.createServer();
    server.once('error', reject);
    server.listen(0, '127.0.0.1', () => { const port = server.address().port; server.close(() => resolve(port)); });
  });
}

let server, browser, logs = '', failed = false;
async function main() {
  seed();
  const binary = process.env.OUTPOST_TEST_BINARY || path.join(temp, 'outpost');
  if (!process.env.OUTPOST_TEST_BINARY) execFileSync(process.env.OUTPOST_GO || 'go', ['build', '-o', binary, './cmd/outpost'], {cwd: root, stdio: 'inherit'});
  const port = await unusedPort(), base = `http://127.0.0.1:${port}`;
  server = spawn(binary, ['-listen', `127.0.0.1:${port}`, '-data', dataDir], {cwd: root, stdio: ['ignore', 'pipe', 'pipe']});
  server.stdout.on('data', x => { logs += x; }); server.stderr.on('data', x => { logs += x; });
  for (let i = 0; i < 150; i++) {
    if (server.exitCode !== null) throw new Error(`server exited: ${logs}`);
    try { if ((await fetch(base + '/api/admin/setup')).ok) break; } catch (_) {}
    if (i === 149) throw new Error('server did not start: ' + logs);
    await new Promise(resolve => setTimeout(resolve, 100));
  }
  browser = await chromium.launch({headless: true, ...(process.env.OUTPOST_CHROMIUM ? {executablePath: process.env.OUTPOST_CHROMIUM} : {}), args: ['--no-sandbox', '--disable-dev-shm-usage', '--disable-gpu']});
  const context = await browser.newContext({viewport: {width: 1440, height: 1000}, locale: 'ko-KR'});
  const page = await context.newPage();
  page.setDefaultTimeout(10000);
  const errors = [], apiRequests = [];
  page.on('pageerror', e => errors.push(e.message));
  page.on('request', request => { const u = new URL(request.url()); if (request.method() === 'GET' && u.pathname.startsWith('/api/')) apiRequests.push(u); });
  const check = (condition, message) => assert.ok(condition, message);
  const count = async (selector, expected) => assert.equal(await page.locator(selector).count(), expected, selector);
  const current = (key, number) => `[data-page-list="${key}"] button[data-page="${number}"][aria-current="page"]`;
  async function turn(key, number) {
    await page.locator(`[data-page-list="${key}"] button.page-number[data-page="${number}"]`).click();
    await page.waitForSelector(current(key, number));
  }
  async function visit(hash, ready) { await page.goto(base + '/#/' + hash); await page.waitForSelector(ready); }
  async function closeViewer() { await page.keyboard.press('Escape'); await page.waitForFunction(() => !document.body.classList.contains('outpost-mdv-open')); }
  async function screenshot(name) {
    if (!process.env.OUTPOST_SCREENSHOT_DIR) return;
    fs.mkdirSync(process.env.OUTPOST_SCREENSHOT_DIR, {recursive: true});
    await page.screenshot({path: path.join(process.env.OUTPOST_SCREENSHOT_DIR, name + '.png')});
  }

  await page.goto(base + '/#/journals');
  await page.locator('#gate-login').fill('ui-smoke'); await page.locator('#gate-password').fill(password); await page.locator('#gate-submit').click();
  await page.waitForSelector('#jdoc h1');
  await count('#jlist .jrow', 20);
  const pageOne = await page.locator('#jlist .jrow').first().getAttribute('data-jid');
  await turn('journals', 2); await page.waitForSelector('#jdoc h1');
  await count('#jlist .jrow', 20);
  const pageTwo = await page.locator('#jlist .jrow').first().getAttribute('data-jid');
  assert.notEqual(pageOne, pageTwo, 'journal page advances');
  await page.locator('#jlist .jrow').nth(2).click(); await page.waitForSelector('#jdoc h1');
  check(await page.locator(current('journals', 2)).count(), 'selecting a journal keeps page two');
  assert.equal(await page.locator('#jlist .jrow').first().getAttribute('data-jid'), pageTwo);
  const scroll = await page.evaluate(() => {
    const list = document.querySelector('#jlist'), doc = document.querySelector('#jdoc');
    list.scrollTop = 100; doc.scrollTop = 200;
    return {list: list.scrollTop, doc: doc.scrollTop, page: window.scrollY, height: document.documentElement.scrollHeight, viewport: innerHeight};
  });
  check(scroll.list > 0 && scroll.doc > 0 && scroll.page === 0, 'journal list and body scroll independently');
  check(scroll.height <= scroll.viewport + 2, 'long journals do not grow the page');
  await screenshot('journals-desktop');
  const filtered = page.waitForResponse(r => r.url().includes('/api/v1/journals?') && new URL(r.url()).searchParams.get('patroller') === 'pat-00');
  await page.selectOption('#journal-filters [name="patroller"]', 'pat-00');
  const filterData = await (await filtered).json(); assert.equal(filterData.total, 22);
  await page.waitForSelector(current('journals', 1));
  check(filterData.journals.every(j => !('markdown' in j) && !('findings' in j) && !('file' in j)), 'list carries only summaries');

  await visit('issues', '[data-page-list="issues"]');
  await turn('issues', 3); await count('.tbl tbody tr', 5);
  await page.locator('[data-istatus="closed"]').click(); await page.waitForSelector(current('issues', 1));
  await turn('issues', 3); await count('.tbl tbody tr', 5);
  check((await page.locator('.tbl tbody').innerText()).includes('이슈 테스트 001'), 'old closed issues remain reachable');

  await visit('directives', '[data-page-list="directives-ended"]');
  await page.locator('#d-title').fill('저장 전 지시');
  await turn('directives-active', 3); await turn('directives-ended', 3);
  assert.equal(await page.locator('#d-title').inputValue(), '저장 전 지시', 'list paging preserves unfinished directive');
  check((await page.locator('#directives-ended').innerText()).includes('지시 테스트 001'), 'old ended directives remain reachable');

  await visit('patrollers', '[data-page-list="patrollers"]');
  await page.locator('#p-label').fill('저장 전 순찰자');
  await turn('patrollers', 3); await count('#pat-list-area .pat', 5);
  assert.equal(await page.locator('#p-label').inputValue(), '저장 전 순찰자');

  await visit('access', '[data-page-list="tokens"]');
  await turn('tokens', 3); await count('#token-list-area tbody tr', 5);
  await page.selectOption('#token-status', 'revoked'); await page.waitForSelector(current('tokens', 1));
  await turn('tokens', 3); await count('#token-list-area tbody tr', 5);

  await visit('playbooks/edit/pb-history', '#pb-history [data-history-version]');
  const unsaved = '# 저장 전 교범\n\n| 대상 | 결과 |\n| --- | --- |\n| 서버 | 정상 |\n\n<script>window.fixtureExecuted=true</script>\n\n[금지](javascript:alert(1)) [링크](https://example.com)\n\n![이미지](https://example.com/no-fetch.png)';
  await page.locator('#pb-body').fill(unsaved);
  await turn('versions', 2);
  await turn('playbooks', 2);
  assert.equal(await page.locator('#pb-body').inputValue(), unsaved, 'paging leaves edited Markdown intact');
  await page.locator('#pb-reader').click(); await page.waitForSelector('#outpost-markdown-viewer[open]');
  assert.equal(await page.locator('.outpost-mdv-content').evaluate(el => getComputedStyle(el).fontSize), '14px');
  await count('.outpost-mdv-content table', 1); await count('.outpost-mdv-content script,.outpost-mdv-content img', 0); await count('.outpost-mdv-content a', 1);
  check((await page.locator('.outpost-mdv-content').innerText()).includes('저장 전 교범'), 'viewer uses current editor content');
  check(!(await page.evaluate(() => window.fixtureExecuted)), 'raw HTML was not executed');
  await page.locator('.outpost-mdv-zoom button').last().click();
  assert.equal(await page.locator('.outpost-mdv-content').evaluate(el => getComputedStyle(el).fontSize), '16px');
  await screenshot('playbook-viewer-desktop'); await closeViewer();
  assert.equal(await page.evaluate(() => document.activeElement.id), 'pb-reader', 'viewer returns focus');
  await turn('versions', 3); await count('#pb-history [data-history-version]', 5);
  await page.locator('[data-history-version="1"]').click(); await page.waitForSelector('#outpost-markdown-viewer[open]');
  check((await page.locator('.outpost-mdv-content').innerText()).includes('교범 버전 1'), 'old version body loads on demand'); await closeViewer();
  assert.equal(await page.locator('#pb-body').inputValue(), unsaved);

  // Hold the older response until a second version has already opened.
  // A late response must never replace the document the reader selected last.
  let releaseOldVersion, oldVersionStarted;
  const oldVersionHeld = new Promise(resolve => { releaseOldVersion = resolve; });
  const oldVersionSeen = new Promise(resolve => { oldVersionStarted = resolve; });
  const oldVersionURL = base + '/api/v1/playbooks/pb-history/versions/1';
  await page.route(oldVersionURL, async route => { oldVersionStarted(); await oldVersionHeld; await route.continue(); });
  try {
    await page.locator('[data-history-version="1"]').click(); await oldVersionSeen;
    await page.locator('[data-history-version="2"]').click(); await page.waitForSelector('#outpost-markdown-viewer[open]');
    check((await page.locator('.outpost-mdv-content').innerText()).includes('교범 버전 2'), 'newer selected version opens first');
    const oldVersionResponse = page.waitForResponse(r => r.url() === oldVersionURL);
    releaseOldVersion(); await oldVersionResponse;
    await page.waitForFunction(() => !document.querySelector('[data-history-version="1"]').disabled);
    check((await page.locator('.outpost-mdv-content').innerText()).includes('교범 버전 2'), 'late older version cannot replace the latest preview');
    await closeViewer();
  } finally { releaseOldVersion(); await page.unroute(oldVersionURL); }
  assert.equal(await page.locator('#pb-body').inputValue(), unsaved);
  await page.selectOption('#pb-group', 'pending'); await page.waitForSelector(current('playbooks', 1));
  await turn('playbooks', 3); await count('#pb-list .pbrow', 5);

  await visit('today', '[data-page-list="roster"]'); await turn('roster', 3); await count('.board .lane', 5);

  await page.setViewportSize({width: 390, height: 844});
  await visit('journals', '#jlist .jrow');
  await page.locator('#jlist .jrow').first().click(); await page.waitForSelector('.journal-wrap.mobile-detail #jdoc h1');
  check(!(await page.locator('#jlist').isVisible()), 'mobile detail hides list');
  await screenshot('journal-mobile');
  await page.locator('#jreader').click(); await page.waitForSelector('#outpost-markdown-viewer[open]');
  const mobile = await page.locator('#outpost-markdown-viewer').boundingBox();
  check(mobile.x >= 0 && mobile.x + mobile.width <= 391, 'viewer fits mobile width');
  await closeViewer(); await page.locator('#jback').click();
  check(await page.locator('#jlist').isVisible(), 'mobile returns to list');

  // Two failed detail requests exercise both returning to the list and retrying
  // from the error view; all successful responses still come from the server.
  const errorRow = page.locator('#jlist .jrow').nth(1);
  const errorID = await errorRow.getAttribute('data-jid');
  const errorTitle = await errorRow.locator('.r1 b').innerText();
  const errorURL = base + '/api/v1/journals/' + errorID;
  await page.route(errorURL, route => route.fulfill({status: 500, contentType: 'application/json', body: JSON.stringify({error: 'synthetic detail failure'})}));
  await errorRow.click(); await page.waitForSelector('.journal-wrap.mobile-detail #jretry');
  check(await page.locator('#jback').isVisible(), 'mobile failed detail retains Back');
  await page.locator('#jback').click();
  check(await page.locator('#jlist').isVisible(), 'failed detail can return to the list');
  assert.equal(await page.evaluate(() => document.activeElement.dataset.jid), errorID, 'Back focuses the selected journal');
  await page.locator(`#jlist .jrow[data-jid="${errorID}"]`).click(); await page.waitForSelector('#jretry');
  await page.unroute(errorURL);
  await page.locator('#jretry').click(); await page.waitForSelector('.journal-wrap.mobile-detail #jdoc h1');
  assert.equal(await page.locator('#jdoc > h1.doc-title').innerText(), errorTitle, 'retry loads the requested journal');
  await page.locator('#jback').click();
  assert.equal(await page.evaluate(() => document.activeElement.dataset.jid), errorID);

  for (const request of apiRequests) {
    if (['/api/v1/playbooks', '/api/admin/tokens'].includes(request.pathname)) check(request.searchParams.has('page'), `no history-wide fetch: ${request.pathname}`);
    if (/^\/api\/v1\/playbooks\/[^/]+$/.test(request.pathname)) assert.equal(request.searchParams.get('view'), 'current', 'editor fetches one current version');
  }
  assert.deepEqual(errors, [], 'browser JavaScript errors');
  console.log('PASS: paged histories, filters, preserved forms, independent scrolling, Markdown viewer, stale preview protection and mobile error recovery.');
}

main().catch(error => { failed = true; console.error(error.stack || error); if (logs) console.error(logs); process.exitCode = 1; }).finally(async () => {
  if (browser) await browser.close();
  if (server && server.exitCode === null) {
    server.kill('SIGTERM');
    await new Promise(resolve => { server.once('exit', resolve); setTimeout(() => { if (server.exitCode === null) server.kill('SIGKILL'); resolve(); }, 6000).unref(); });
  }
  if (failed && process.env.OUTPOST_KEEP_TEST_DATA === '1') console.error('Synthetic fixture retained at ' + temp);
  else fs.rmSync(temp, {recursive: true, force: true});
});
