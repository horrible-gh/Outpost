'use strict';

/* Browser-only preview of the safe Markdown subset used by Outpost. Source
   HTML is always text; rendering never assigns source text to innerHTML. */
(function () {
  const labels = {
    ko: { title:'교범 보기', close:'닫기', smaller:'글자 작게', larger:'글자 크게', size:'본문 글자 크기', body:'교범 본문', empty:'표시할 내용이 없습니다.', readonly:'읽기 전용', table:'표', code:'코드' },
    en: { title:'View playbook', close:'Close', smaller:'Smaller text', larger:'Larger text', size:'Text size', body:'Document content', empty:'There is no content to display.', readonly:'Read only', table:'Table', code:'Code' },
    ja: { title:'マニュアルを表示', close:'閉じる', smaller:'文字を小さく', larger:'文字を大きく', size:'本文の文字サイズ', body:'マニュアル本文', empty:'表示する内容がありません。', readonly:'閲覧専用', table:'表', code:'コード' },
  };
  const words = () => labels[document.documentElement.lang.slice(0, 2)] || labels.en;
  const node = (tag, className, text) => {
    const el = document.createElement(tag);
    if (className) el.className = className;
    if (text !== undefined) el.textContent = text;
    return el;
  };

  function safeURL(value) {
    // Reject controls and backslashes before URL normalization. Entities are
    // deliberately not decoded: textContent/setAttribute never parse HTML.
    if (!value || /[\u0000-\u0020\u007f-\u009f\\]/.test(value)) return false;
    try {
      return ['http:', 'https:', 'mailto:'].includes(new URL(value, document.baseURI).protocol);
    } catch (_) { return false; }
  }

  function inline(parent, value, depth = 0, allowLinks = true) {
    if (depth > 12) { parent.append(document.createTextNode(value)); return; }
    const pattern = /\\[\\`*{}\[\]()#+.!_>~|\-]|`[^`\n]+`|!\[[^\]\n]*\]\([^\n)]*\)|\[[^\]\n]+\]\([^\s)\n]+\)|\*\*[^*\n]+\*\*|~~[^~\n]+~~|\*[^*\n]+\*/g;
    let end = 0;
    for (const match of value.matchAll(pattern)) {
      parent.append(document.createTextNode(value.slice(end, match.index)));
      const raw = match[0];
      if (raw[0] === '\\') parent.append(document.createTextNode(raw.slice(1)));
      else if (raw[0] === '`') parent.append(node('code', '', raw.slice(1, -1)));
      else if (raw.startsWith('![')) parent.append(document.createTextNode(raw));
      else if (raw[0] === '[') {
        const link = /^\[([^\]]+)\]\(([^)]+)\)$/.exec(raw);
        if (allowLinks && link && safeURL(link[2])) {
          const anchor = node('a');
          anchor.setAttribute('href', link[2]);
          anchor.target = '_blank';
          anchor.rel = 'noopener noreferrer';
          inline(anchor, link[1], depth + 1, false);
          parent.append(anchor);
        } else parent.append(document.createTextNode(raw));
      } else {
        const double = raw.startsWith('**') || raw.startsWith('~~');
        const el = node(raw.startsWith('**') ? 'strong' : raw.startsWith('~~') ? 'del' : 'em');
        inline(el, raw.slice(double ? 2 : 1, double ? -2 : -1), depth + 1, allowLinks);
        parent.append(el);
      }
      end = match.index + raw.length;
    }
    parent.append(document.createTextNode(value.slice(end)));
  }

  const heading = line => /^ {0,3}(#{1,6})[ \t]+(.+)$/.exec(line);
  const fence = line => /^ {0,3}(`{3,}|~{3,})(.*)$/.exec(line);
  const listItem = line => /^( *)([-+*]|\d+[.)])[ \t]+(.*)$/.exec(line);
  const rule = line => /^ {0,3}(?:(?:\*[ \t]*){3,}|(?:-[ \t]*){3,}|(?:_[ \t]*){3,})$/.test(line);
  const quote = line => /^ {0,3}>[ \t]?/.test(line);
  const blockStart = line => heading(line) || fence(line) || listItem(line) || rule(line) || quote(line);

  function cells(line) {
    line = line.trim();
    if (line.startsWith('|')) line = line.slice(1);
    const result = [];
    let cell = '', code = false;
    for (let i = 0; i < line.length; i++) {
      const c = line[i];
      if (c === '\\' && i + 1 < line.length) { cell += c + line[++i]; continue; }
      if (c === '`') code = !code;
      if (c === '|' && !code) { result.push(cell.trim()); cell = ''; }
      else cell += c;
    }
    if (cell.trim() || !line.endsWith('|')) result.push(cell.trim());
    return result;
  }

  function tableHeader(line, next) {
    if (!line.includes('|') || !next) return null;
    const head = cells(line), divider = cells(next);
    return head.length && head.length === divider.length && divider.every(c => /^:?-{3,}:?$/.test(c)) ? {head, divider} : null;
  }

  function blocks(lines, parent, depth = 0) {
    if (depth > 24) { parent.append(node('p', '', lines.join('\n'))); return; }
    let i = 0;
    while (i < lines.length) {
      const line = lines[i];
      if (!line.trim()) { i++; continue; }
      const startFence = fence(line);
      if (startFence) {
        const chunks = [], marker = startFence[1][0], min = startFence[1].length;
        const endFence = new RegExp('^ {0,3}' + marker + '{' + min + ',}[ \\t]*$');
        i++;
        while (i < lines.length) {
          if (endFence.test(lines[i])) { i++; break; }
          chunks.push(lines[i++]);
        }
        const pre = node('pre');
        pre.tabIndex = 0;
        pre.setAttribute('aria-label', words().code);
        const code = node('code', '', chunks.join('\n'));
        const language = startFence[2].trim().replace(/[^A-Za-z0-9_+.-]/g, '');
        if (language) code.className = 'language-' + language;
        pre.append(code);
        parent.append(pre);
        continue;
      }
      const table = tableHeader(line, lines[i + 1]);
      if (table) {
        const wrap = node('div', 'outpost-mdv-table');
        wrap.tabIndex = 0;
        wrap.setAttribute('role', 'region');
        wrap.setAttribute('aria-label', words().table);
        const element = node('table'), thead = node('thead'), tr = node('tr'), tbody = node('tbody');
        const appendRow = (container, tag, values) => {
          table.head.forEach((_, index) => {
            const cell = node(tag);
            if (tag === 'th') cell.scope = 'col';
            const format = table.divider[index];
            if (format.endsWith(':')) cell.style.textAlign = format.startsWith(':') ? 'center' : 'right';
            inline(cell, values[index] || '');
            container.append(cell);
          });
        };
        appendRow(tr, 'th', table.head);
        thead.append(tr);
        i += 2;
        while (i < lines.length && lines[i].trim() && lines[i].includes('|') && !blockStart(lines[i])) {
          const row = node('tr');
          appendRow(row, 'td', cells(lines[i++]));
          tbody.append(row);
        }
        element.append(thead, tbody);
        wrap.append(element);
        parent.append(wrap);
        continue;
      }
      const h = heading(line);
      if (h) {
        const el = node('h' + h[1].length);
        inline(el, h[2].replace(/[ \t]+#+[ \t]*$/, ''));
        parent.append(el);
        i++;
        continue;
      }
      if (rule(line)) { parent.append(node('hr')); i++; continue; }
      if (quote(line)) {
        const chunks = [];
        while (i < lines.length && quote(lines[i])) chunks.push(lines[i++].replace(/^ {0,3}>[ \t]?/, ''));
        const el = node('blockquote');
        blocks(chunks, el, depth + 1);
        parent.append(el);
        continue;
      }
      const firstItem = listItem(line);
      if (firstItem) {
        const base = firstItem[1].length, ordered = /^\d/.test(firstItem[2]);
        const list = node(ordered ? 'ol' : 'ul');
        const start = parseInt(firstItem[2], 10);
        if (ordered && start > 0 && start < 2147483647) list.start = start;
        while (i < lines.length) {
          const item = listItem(lines[i]);
          if (!item || item[1].length !== base || /^\d/.test(item[2]) !== ordered) break;
          const chunks = [item[3]], indent = item[1].length + item[2].length + 1;
          i++;
          while (i < lines.length) {
            const next = lines[i], nextItem = listItem(next);
            if (nextItem && nextItem[1].length <= base) break;
            if (!next.trim()) {
              // Blank lines belong to the item only when the next line is
              // indented; otherwise let the outer block parser continue.
              if (i + 1 < lines.length && /^ +\S/.test(lines[i + 1]) && lines[i + 1].search(/\S/) > base) { chunks.push(''); i++; continue; }
              break;
            }
            const leading = next.search(/\S/);
            if (leading > base) { chunks.push(next.slice(Math.min(indent, leading))); i++; }
            else if (!blockStart(next) && !tableHeader(next, lines[i + 1])) { chunks.push(next); i++; }
            else break;
          }
          const li = node('li');
          blocks(chunks, li, depth + 1);
          list.append(li);
          if (i < lines.length && !lines[i].trim()) break;
        }
        parent.append(list);
        continue;
      }
      const chunks = [line.trim()];
      i++;
      while (i < lines.length && lines[i].trim() && !blockStart(lines[i]) && !tableHeader(lines[i], lines[i + 1])) chunks.push(lines[i++].trim());
      const p = node('p');
      inline(p, chunks.join(' '));
      parent.append(p);
    }
  }

  function render(markdown) {
    const fragment = document.createDocumentFragment();
    const value = String(markdown ?? '').replace(/\r\n?/g, '\n').replace(/\t/g, '    ');
    if (!value.trim()) fragment.append(node('p', 'outpost-mdv-empty', words().empty));
    else blocks(value.split('\n'), fragment);
    return fragment;
  }

  let dialog, title, subtitle, smaller, larger, sizeLabel, closeButton, scroll, content, source, escapeHint;
  let size = 14, returnFocus = null;

  function resize() {
    content.style.setProperty('--outpost-mdv-size', size + 'px');
    sizeLabel.textContent = size + 'px';
    smaller.disabled = size <= 12;
    larger.disabled = size >= 28;
  }

  function setup() {
    if (dialog) return;
    dialog = node('dialog', 'outpost-mdv');
    dialog.id = 'outpost-markdown-viewer';
    dialog.setAttribute('aria-labelledby', 'outpost-mdv-title');
    const shell = node('div', 'outpost-mdv-shell'), head = node('header', 'outpost-mdv-head'), identity = node('div', 'outpost-mdv-identity');
    subtitle = node('div', 'outpost-mdv-subtitle');
    title = node('h2', 'outpost-mdv-title');
    title.id = 'outpost-mdv-title';
    identity.append(subtitle, title);
    const actions = node('div', 'outpost-mdv-actions'), zoom = node('div', 'outpost-mdv-zoom');
    zoom.setAttribute('role', 'group');
    zoom.id = 'outpost-mdv-zoom';
    smaller = node('button', '', 'A−');
    larger = node('button', '', 'A+');
    sizeLabel = node('output', 'outpost-mdv-size');
    sizeLabel.setAttribute('aria-live', 'polite');
    closeButton = node('button', 'outpost-mdv-close');
    for (const button of [smaller, larger, closeButton]) button.type = 'button';
    zoom.append(smaller, sizeLabel, larger);
    actions.append(zoom, closeButton);
    head.append(identity, actions);
    scroll = node('div', 'outpost-mdv-scroll');
    scroll.tabIndex = 0;
    scroll.setAttribute('role', 'region');
    content = node('article', 'outpost-mdv-content');
    scroll.append(content);
    const foot = node('footer', 'outpost-mdv-foot');
    source = node('span');
    escapeHint = node('span', 'outpost-mdv-escape');
    foot.append(source, escapeHint);
    shell.append(head, scroll, foot);
    dialog.append(shell);
    document.body.append(dialog);
    closeButton.addEventListener('click', () => dialog.close());
    smaller.addEventListener('click', () => { size = Math.max(12, size - 2); resize(); });
    larger.addEventListener('click', () => { size = Math.min(28, size + 2); resize(); });
    dialog.addEventListener('close', () => {
      // Native close events are queued; a caller may already have reopened it.
      if (dialog.open) return;
      document.body.classList.remove('outpost-mdv-open');
      // Do not keep a second copy of a long manual after the reader closes.
      content.replaceChildren();
      if (returnFocus?.isConnected && typeof returnFocus.focus === 'function') returnFocus.focus({preventScroll:true});
      returnFocus = null;
    });
    window.addEventListener('hashchange', () => { if (dialog.open) dialog.close(); });
  }

  function open(options = {}) {
    setup();
    const text = words();
    if (!dialog.open) returnFocus = options.trigger || document.activeElement;
    title.textContent = options.title || text.title;
    subtitle.textContent = options.subtitle || text.title;
    source.textContent = options.sourceLabel || text.readonly;
    closeButton.textContent = '× ' + text.close;
    closeButton.setAttribute('aria-label', text.close);
    smaller.setAttribute('aria-label', text.smaller);
    larger.setAttribute('aria-label', text.larger);
    document.getElementById('outpost-mdv-zoom').setAttribute('aria-label', text.size);
    scroll.setAttribute('aria-label', text.body);
    escapeHint.replaceChildren(node('kbd', '', 'Esc'), document.createTextNode(' ' + text.close));
    content.replaceChildren(render(options.markdown));
    size = 14;
    resize();
    if (!dialog.open) dialog.showModal();
    document.body.classList.add('outpost-mdv-open');
    scroll.scrollTop = 0;
    closeButton.focus({preventScroll:true});
  }

  window.OutpostMarkdownViewer = Object.freeze({open, render, close:() => { if (dialog?.open) dialog.close(); }});
})();
