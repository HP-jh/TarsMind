/* TarsMind Editor Shell —— 统一编辑器外壳交互：主题、侧栏折叠、命令面板、状态栏 */
(function () {
  const LS_THEME = 'tm-theme';
  const LS_SIDE = 'tm-side-collapsed';
  const root = document.documentElement;

  function getTheme() {
    return root.dataset.theme === 'dark' ? 'dark' : 'light';
  }
  function applyTheme(theme, persist) {
    const t = theme === 'dark' ? 'dark' : 'light';
    root.dataset.theme = t;
    if (document.body) document.body.dataset.theme = t;
    document.querySelectorAll('[data-ed-theme]').forEach(btn => {
      btn.textContent = t === 'dark' ? '☀' : '◐';
      btn.title = t === 'dark' ? '切换到浅色 (Ctrl+Shift+L)' : '切换到深色 (Ctrl+Shift+L)';
      btn.setAttribute('aria-label', btn.title);
    });
    const meta = document.querySelector('meta[name="theme-color"]');
    if (meta) meta.setAttribute('content', t === 'dark' ? '#171719' : '#efefeb');
    if (persist) { try { localStorage.setItem(LS_THEME, t); } catch (_) {} }
  }
  function toggleTheme() { applyTheme(getTheme() === 'dark' ? 'light' : 'dark', true); }

  function applySide(collapsed, persist) {
    document.body.classList.toggle('ed-side-collapsed', !!collapsed);
    document.querySelectorAll('[data-ed-side]').forEach(btn => {
      btn.title = collapsed ? '展开侧栏' : '折叠侧栏';
      btn.setAttribute('aria-label', btn.title);
      btn.classList.toggle('is-on', !!collapsed);
    });
    if (persist) { try { localStorage.setItem(LS_SIDE, collapsed ? '1' : '0'); } catch (_) {} }
  }
  function toggleSide() { applySide(!document.body.classList.contains('ed-side-collapsed'), true); }

  function el(tag, cls, text) {
    const n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text != null) n.textContent = text;
    return n;
  }

  function mountTopActions() {
    const bar = document.querySelector('.topbar') || document.querySelector('header.top');
    if (!bar || bar.querySelector('.ed-top-actions')) return;
    const wrap = el('div', 'ed-top-actions');
    const cmd = el('button', 'ed-icon-btn ed-hide-mobile', 'Ctrl K');
    cmd.type = 'button'; cmd.title = '命令面板 (Ctrl+K)'; cmd.setAttribute('aria-label', '打开命令面板');
    cmd.addEventListener('click', openPalette);
    const theme = el('button', 'ed-icon-btn', '◐');
    theme.type = 'button'; theme.dataset.edTheme = '1'; theme.title = '切换深色/浅色 (Ctrl+Shift+L)';
    theme.addEventListener('click', toggleTheme);
    const side = el('button', 'ed-icon-btn', '▤');
    side.type = 'button'; side.dataset.edSide = '1'; side.title = '折叠侧栏';
    side.addEventListener('click', toggleSide);
    wrap.append(cmd, theme, side);
    bar.appendChild(wrap);
  }

  function mountStatusbar() {
    if (document.querySelector('.ed-statusbar') || document.querySelector('.obs-statusbar')) return;
    const sb = el('div', 'ed-statusbar');
    const left = el('span');
    left.append(el('i'));
    const b = el('b', '', 'TarsMind Vault'); left.append(b);
    left.append(document.createTextNode('  ·  本地优先  ·  UTF-8  ·  自动保存'));
    const right = el('span', '', 'Ctrl+K 命令面板  ·  Ctrl+Shift+L 主题  ·  Alt+1/2/3 切换工作台');
    sb.append(left, right);
    document.body.appendChild(sb);
    document.body.classList.add('ed-has-statusbar');
  }

  function iconOf(node) {
    const ico = node.querySelector('.ni-ico,.st-ico,.obs-dot');
    if (ico) return ico.textContent.trim().slice(0, 2) || '·';
    const t = (node.dataset.tab || node.dataset.view || '').slice(0, 1).toUpperCase();
    return t || '·';
  }
  function labelOf(node) {
    const c = node.cloneNode(true);
    c.querySelectorAll('.obs-x,.st-badge,.tab-dot,.ni-ico,.st-ico,.obs-dot').forEach(x => x.remove());
    return (c.textContent || '').replace(/\s+/g, ' ').trim() || '未命名';
  }

  function collectCommands() {
    const list = [];
    const seen = new Set();
    const add = (label, ico, hint, run) => {
      const key = label + '|' + (hint || '');
      if (!label || seen.has(key)) return;
      seen.add(key);
      list.push({ label, ico: ico || '·', hint: hint || '', run });
    };
    // 页面级工作台
    const here = location.pathname.replace(/\/+$/, '') || '/';
    const pages = [
      ['/', '▤', '写作工作台', 'Alt+1'],
      ['/org.html', '▦', '协作组织', 'Alt+2'],
      ['/agent.html', '◎', '智能体工作台', 'Alt+3'],
    ];
    pages.forEach(([href, ico, name, key]) => {
      if (href !== here) add('前往：' + name, ico, key, () => { location.href = href; });
    });
    // 当前页面视图 / 页签
    const navSel = here === '/' ? '.nav-item[data-view]' : here === '/org.html' ? '.side-tab[data-tab]' : '.tab[data-tab]';
    document.querySelectorAll(navSel).forEach(node => {
      const on = node.classList.contains('active');
      add((on ? '当前：' : '切换：') + labelOf(node), iconOf(node), node.dataset.view || node.dataset.tab ? '视图' : '', () => node.click());
    });
    // 常用动作
    add('切换深色 / 浅色主题', '◐', 'Ctrl+Shift+L', toggleTheme);
    add('折叠 / 展开左侧边栏', '▤', '视图', toggleSide);
    const docSave = document.getElementById('btnDocSave');
    if (docSave) add('保存当前文档', '⌘', 'Ctrl+S', () => docSave.click());
    const mapSave = document.getElementById('btnMapSave');
    if (mapSave) add('保存当前思维导图', '⌘', '保存', () => mapSave.click());
    const mapTest = document.getElementById('btnMapTest');
    if (mapTest) add('测试当前思维导图', '🧪', '导图', () => mapTest.click());
    const mapOpt = document.getElementById('btnMapOptimize');
    if (mapOpt) add('智能体自动优化导图', '✨', '导图', () => mapOpt.click());
    return list;
  }

  let palette = null, paletteInput = null, paletteList = null, paletteItems = [], paletteIndex = 0;

  function ensurePalette() {
    if (palette) return;
    palette = el('div', 'ed-palette hidden');
    palette.setAttribute('role', 'dialog');
    palette.setAttribute('aria-modal', 'true');
    palette.setAttribute('aria-label', '命令面板');
    const panel = el('div', 'ed-palette-panel');
    const head = el('div', 'ed-palette-head');
    const mark = el('span', '', '>');
    paletteInput = el('input', 'ed-palette-input');
    paletteInput.type = 'text'; paletteInput.placeholder = '输入命令、视图或页面名称…'; paletteInput.autocomplete = 'off'; paletteInput.spellcheck = false;
    head.append(mark, paletteInput);
    paletteList = el('div', 'ed-palette-list');
    panel.append(head, paletteList);
    palette.appendChild(panel);
    document.body.appendChild(palette);
    palette.addEventListener('mousedown', e => { if (e.target === palette) closePalette(); });
    paletteInput.addEventListener('input', () => { paletteIndex = 0; renderPalette(); });
    paletteInput.addEventListener('keydown', e => {
      if (e.key === 'Escape') { e.preventDefault(); closePalette(); }
      else if (e.key === 'ArrowDown') { e.preventDefault(); if (paletteItems.length) { paletteIndex = (paletteIndex + 1) % paletteItems.length; paintPalette(); } }
      else if (e.key === 'ArrowUp') { e.preventDefault(); if (paletteItems.length) { paletteIndex = (paletteIndex - 1 + paletteItems.length) % paletteItems.length; paintPalette(); } }
      else if (e.key === 'Enter') { e.preventDefault(); runPalette(); }
    });
  }

  function renderPalette() {
    const q = (paletteInput.value || '').trim().toLowerCase();
    const all = collectCommands();
    const tokens = q.split(/\s+/).filter(Boolean);
    paletteItems = all.filter(c => {
      const hay = (c.label + ' ' + c.hint).toLowerCase();
      return tokens.every(t => hay.includes(t));
    });
    if (paletteIndex >= paletteItems.length) paletteIndex = 0;
    paletteList.textContent = '';
    if (!paletteItems.length) {
      paletteList.appendChild(el('div', 'ed-palette-empty', '没有匹配的命令'));
      return;
    }
    paletteItems.forEach((c, i) => {
      const row = el('div', 'ed-palette-item' + (i === paletteIndex ? ' active' : ''));
      row.append(el('span', 'ico', c.ico), document.createTextNode(c.label));
      if (c.hint) row.append(el('span', 'k', c.hint));
      row.addEventListener('mousemove', () => { if (paletteIndex !== i) { paletteIndex = i; paintPalette(); } });
      row.addEventListener('click', () => { paletteIndex = i; runPalette(); });
      paletteList.appendChild(row);
    });
  }
  function paintPalette() {
    [...paletteList.querySelectorAll('.ed-palette-item')].forEach((n, i) => n.classList.toggle('active', i === paletteIndex));
    const cur = paletteList.querySelector('.ed-palette-item.active');
    if (cur) cur.scrollIntoView({ block: 'nearest' });
  }
  function openPalette() {
    ensurePalette();
    palette.classList.remove('hidden');
    paletteInput.value = '';
    paletteIndex = 0;
    renderPalette();
    setTimeout(() => { paletteInput.focus(); paletteInput.select(); }, 0);
  }
  function closePalette() {
    if (!palette) return;
    palette.classList.add('hidden');
  }
  function runPalette() {
    const c = paletteItems[paletteIndex];
    if (!c) return;
    closePalette();
    try { c.run(); } catch (_) {}
  }

  function onKey(e) {
    const mod = e.ctrlKey || e.metaKey;
    if (mod && !e.shiftKey && !e.altKey && e.key.toLowerCase() === 'k') { e.preventDefault(); openPalette(); return; }
    if (mod && e.shiftKey && e.key.toLowerCase() === 'l') { e.preventDefault(); toggleTheme(); return; }
    if (e.altKey && !mod && ['1', '2', '3'].includes(e.key)) {
      const target = { '1': '/', '2': '/org.html', '3': '/agent.html' }[e.key];
      if (target && target !== (location.pathname.replace(/\/+$/, '') || '/')) { e.preventDefault(); location.href = target; }
    }
    if (e.key === 'Escape' && palette && !palette.classList.contains('hidden')) { e.preventDefault(); closePalette(); }
  }

  function init() {
    let savedTheme = 'light';
    try { savedTheme = localStorage.getItem(LS_THEME) || root.dataset.theme || 'light'; } catch (_) {}
    applyTheme(savedTheme, false);
    mountTopActions();
    applyTheme(getTheme(), false);
    let savedSide = false;
    try { savedSide = localStorage.getItem(LS_SIDE) === '1'; } catch (_) {}
    applySide(savedSide, false);
    mountStatusbar();
    document.addEventListener('keydown', onKey);
  }
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init);
  else init();
})();