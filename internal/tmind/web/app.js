'use strict';
/* TarsMind 0.1.0 前端：无第三方依赖，DOM API 构建动态区域。 */
const S = { token: '', mode: 'standalone', identity: null, projects: [], ws: null, pid: '', view: 'doc', editorMode: 'preview',
  selectedNode: '', selectedGroup: '', zoom: 0.85, panX: 0, panY: 0, mapFitted: false, rotX: 0, rotY: 0, catalog: [], personas: [], templates: [], dirty: false, saveTimer: null, sse: null };

const $ = id => document.getElementById(id);
function ce(tag, cls, text) { const e = document.createElement(tag); if (cls) e.className = cls; if (text !== undefined && text !== null) e.textContent = String(text); return e; }
function clear(n) { while (n && n.firstChild) n.removeChild(n.firstChild); }
function esc(s) { return String(s == null ? '' : s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;').replace(/'/g, '&#39;'); }
let toastTimer = null;
function toast(msg) { const t = $('toast'); t.textContent = msg; t.classList.remove('hidden'); clearTimeout(toastTimer); toastTimer = setTimeout(() => t.classList.add('hidden'), 2600); }

async function api(path, method, body, rawBody, extraHeaders) {
  const headers = { 'X-TarsMind-Token': S.token };
  const vr = $('roleSelect') ? $('roleSelect').value : '';
  if (vr) headers['X-TarsMind-View-Role'] = vr;
  let payload = null;
  if (rawBody) { payload = rawBody; headers['Content-Type'] = 'application/octet-stream'; }
  else if (body !== undefined && body !== null) { payload = JSON.stringify(body); headers['Content-Type'] = 'application/json'; }
  if (extraHeaders) Object.assign(headers, extraHeaders);
  const res = await fetch(path, { method: method || 'GET', headers, body: payload });
  if (rawBody) return res;
  let data = null;
  try { data = await res.json(); } catch (_) { data = null; }
  if (!res.ok) {
    const err = new Error((data && data.error) || ('HTTP ' + res.status));
    err.status = res.status; err.data = data || {};
    throw err;
  }
  return data || {};
}

/* ---------------- boot ---------------- */
async function boot() {
  try {
    const b = await fetch('/api/client/bootstrap').then(r => r.json());
    if (!b.ok) throw new Error('bootstrap failed');
    S.token = b.token; S.mode = b.mode || 'standalone'; S.identity = b.identity;
    document.cookie = 'tmind_token=' + encodeURIComponent(S.token) + '; path=/; SameSite=Strict';
    $('verBadge').textContent = 'v' + (b.version || '');
    $('modeBadge').textContent = S.mode === 'gateway-embedded' ? '网关嵌入模式' : '独立本地模式';
    $('sideFoot').textContent = (S.mode === 'gateway-embedded' ? '网关嵌入模式 · 复用网关身份' : '独立本地模式 · 数据仅保存在本机');
    renderIdentity();
    const p = await api('/api/projects');
    S.projects = p.projects || [];
    if (S.projects.length === 0) {
      const c = await api('/api/projects', 'POST', { name: '我的第一个项目', template: 'story', positioning: '跨客户端跨环境的智能体写作与交互编排' });
      S.projects = [{ id: c.id, name: c.snapshot.name }];
    }
    await selectProject(S.projects[0].id);
    loadCatalog(); loadPersonas(); loadTemplates();
    discoverGateway();
    if ('serviceWorker' in navigator) { navigator.serviceWorker.register('/sw.js').catch(() => {}); }
  } catch (e) { toast('初始化失败：' + e.message); }
}
function renderIdentity() {
  const id = S.identity || {};
  const vr = $('roleSelect').value;
  $('identityChip').textContent = vr ? ('预览角色 ' + vr) : ((id.displayName || id.name || '本地管理员') + ' · ' + (id.role || 'global_admin'));
}
async function discoverGateway() {
  try {
    const g = await api('/api/gateway/discover');
    const chip = $('gatewayChip');
    chip.textContent = g.reachable ? ('已发现网关 v' + (g.version || '?') + '（' + g.gateway + '）') : ('网关未连通：' + g.gateway);
    chip.style.color = g.reachable ? 'var(--ok)' : 'var(--muted)';
  } catch (_) { $('gatewayChip').textContent = '网关探测失败'; }
}

/* ---------------- projects ---------------- */
async function refreshProjects() {
  const p = await api('/api/projects'); S.projects = p.projects || [];
  const sel = $('projSelect'); clear(sel);
  S.projects.forEach(pr => { const o = ce('option', '', pr.name + ' (' + pr.nodes + ' 节点)'); o.value = pr.id; if (pr.id === S.pid) o.selected = true; sel.appendChild(o); });
}
async function selectProject(id) {
  S.pid = id; S.selectedNode = ''; S.selectedGroup = ''; S.mapFitted = false;
  const d = await api('/api/projects/' + id);
  S.ws = d.snapshot;
  await refreshProjects();
  $('projSelect').value = id;
  connectSSE();
  renderAll();
}
function connectSSE() {
  if (S.sse) { try { S.sse.close(); } catch (_) {} }
  if (!S.pid) return;
  const es = new EventSource('/api/projects/' + encodeURIComponent(S.pid) + '/events');
  S.sse = es;
  ['doc', 'mindmap', 'timeline', 'node', 'run', 'group', 'agent', 'connector'].forEach(t => es.addEventListener(t, () => { if (!S.dirty) silentReload(); }));
  es.addEventListener('message', ev => {
    try {
      const d = JSON.parse(ev.data).data;
      if (d && d.groupId && S.ws) { (S.ws.messages[d.groupId] = S.ws.messages[d.groupId] || []).push(d); if (S.view === 'chat') renderChat(); }
    } catch (_) {}
  });
}
let reloadTimer = null;
function silentReload() {
  clearTimeout(reloadTimer);
  reloadTimer = setTimeout(async () => { if (!S.pid) return; try { const d = await api('/api/projects/' + S.pid); S.ws = d.snapshot; renderAll(); } catch (_) {} }, 180);
}

/* ---------------- nav ---------------- */
const VIEW_META = {
  timeline: ['◷', '项目时间轴', '拖动排序、里程碑与心跳事件，改动实时同步'],
  chat: ['◌', '群聊与协作', '项目群 / 朋友小群 / 智能体协作群，命令直接操作画布'],
  system: ['▦', '系统目录', '系统 → 功能 → 端点，可添加为画布 system 节点并调用'],
  people: ['◎', '智能体与连接器', '职业模板、智能体一键部署与连接器探活']
};
function setView(v) {
  S.view = v;
  const editMode = (v === 'doc' || v === 'map');
  document.body.dataset.mode = editMode ? 'obsidian' : 'feishu';
  const sl = $('shellModeLabel'); if (sl) sl.textContent = editMode ? 'Vault' : '工作台';
  document.querySelectorAll('.view').forEach(el => el.classList.toggle('active', el.id === 'view-' + v));
  document.querySelectorAll('.nav-item,.bottom-nav button,.obs-tab').forEach(el => el.classList.toggle('active', el.dataset.view === v));
  document.body.classList.remove('drawer-open');
  const meta = VIEW_META[v];
  if (meta) {
    if ($('fsHeadIco')) $('fsHeadIco').textContent = meta[0];
    if ($('feishuTitle')) $('feishuTitle').textContent = meta[1];
    if ($('feishuSub')) $('feishuSub').textContent = meta[2];
  }
  if (v === 'doc') renderDoc();
  if (v === 'map') { renderMap(); if (!S.mapFitted) { fitMapView(); S.mapFitted = true; applyMapTransform(); } }
  if (v === 'timeline') renderTimeline();
  if (v === 'chat') renderChat();
  if (v === 'system') renderSystem();
  if (v === 'people') renderPeople();
}
function renderAll() {
  if (!S.ws) return;
  renderDoc(); renderMap(); renderTimeline(); renderChat(); renderSystem(); renderPeople();
}

/* ---------------- markdown ---------------- */
function inlineMd(s) {
  s = esc(s);
  s = s.replace(/`([^`]+)`/g, '<code>$1</code>');
  s = s.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
  s = s.replace(/(^|\W)\*([^*\n]+)\*(?=\W|$)/g, '$1<em>$2</em>');
  s = s.replace(/\[\[([A-Za-z0-9_-]+)(?:\|([^\]]+))?\]\]/g, (m, id, label) => '<span class="wikilink" data-node="' + id + '">[[' + (label || id) + ']]</span>');
  s = s.replace(/!\[([^\]]*)\]\((data:[^)]{0,4000})\)/g, '<span class="file-attach">附件：$1</span>');
  s = s.replace(/\[附件:?([^\]]+)\]\((data:[^)]{0,4000})\)/g, '<span class="file-attach">附件：$1</span>');
  return s;
}
function markdownToHtml(md) {
  const lines = String(md || '').replace(/\r\n/g, '\n').split('\n');
  const out = []; let i = 0; let inCode = false; let codeBuf = [];
  while (i < lines.length) {
    let ln = lines[i];
    if (/^\s*```/.test(ln)) {
      if (inCode) { out.push('<pre><code>' + esc(codeBuf.join('\n')) + '</code></pre>'); codeBuf = []; inCode = false; }
      else inCode = true;
      i++; continue;
    }
    if (inCode) { codeBuf.push(ln); i++; continue; }
    if (/^\s*\|.*\|\s*$/.test(ln) && i + 1 < lines.length && /^\s*\|?\s*:?-{2,}/.test(lines[i + 1])) {
      const rows = [ln]; i += 2;
      while (i < lines.length && /^\s*\|.*\|\s*$/.test(lines[i])) { rows.push(lines[i]); i++; }
      let t = '<table>'; rows.forEach((r, ri) => {
        const cells = r.trim().replace(/^\||\|$/g, '').split('|');
        t += '<tr>' + cells.map(c => (ri === 0 ? '<th>' : '<td>') + inlineMd(c.trim()) + (ri === 0 ? '</th>' : '</td>')).join('') + '</tr>';
      });
      out.push(t + '</table>'); continue;
    }
    let m;
    if ((m = ln.match(/^(#{1,3})\s+(.*)$/))) { const n = m[1].length; out.push('<h' + n + '>' + inlineMd(m[2]) + '</h' + n + '>'); i++; continue; }
    if (/^\s*([-*])\s+\[([ xX])\]\s+/.test(ln)) {
      let l = '<ul>'; while (i < lines.length && (m = lines[i].match(/^\s*[-*]\s+\[([ xX])\]\s+(.*)$/))) { l += '<li>' + (m[1].toLowerCase() === 'x' ? '☑ ' : '☐ ') + inlineMd(m[2]) + '</li>'; i++; }
      out.push(l + '</ul>'); continue;
    }
    if (/^\s*[-*]\s+/.test(ln)) {
      let l = '<ul>'; while (i < lines.length && (m = lines[i].match(/^\s*[-*]\s+(.*)$/))) { l += '<li>' + inlineMd(m[1]) + '</li>'; i++; }
      out.push(l + '</ul>'); continue;
    }
    if (/^\s*\d+\.\s+/.test(ln)) {
      let l = '<ol>'; while (i < lines.length && (m = lines[i].match(/^\s*\d+\.\s+(.*)$/))) { l += '<li>' + inlineMd(m[1]) + '</li>'; i++; }
      out.push(l + '</ol>'); continue;
    }
    if (/^\s*>\s?/.test(ln)) {
      let l = '<blockquote>'; while (i < lines.length && (m = lines[i].match(/^\s*>\s?(.*)$/))) { l += inlineMd(m[1]) + '<br>'; i++; }
      out.push(l + '</blockquote>'); continue;
    }
    if (/^\s*(-{3,}|\*{3,})\s*$/.test(ln)) { out.push('<hr>'); i++; continue; }
    if (ln.trim() === '') { i++; continue; }
    let para = [ln]; i++;
    while (i < lines.length && lines[i].trim() !== '' && !/^(#{1,3}\s|```|\s*[-*]\s|\s*\d+\.\s|\s*>|\s*\|)/.test(lines[i])) { para.push(lines[i]); i++; }
    out.push('<p>' + para.map(inlineMd).join('<br>') + '</p>');
  }
  if (inCode) out.push('<pre><code>' + esc(codeBuf.join('\n')) + '</code></pre>');
  return out.join('\n');
}
function domToMarkdown(root) {
  const lines = [];
  const inlineOf = n => {
    let t = '';
    n.childNodes.forEach(c => {
      if (c.nodeType === 3) { t += c.nodeValue.replace(/</g, '&lt;'); return; }
      if (c.nodeType !== 1) return;
      const tag = c.tagName.toLowerCase(); const inner = inlineOf(c);
      if (tag === 'strong' || tag === 'b') t += '**' + inner + '**';
      else if (tag === 'em' || tag === 'i') t += '*' + inner + '*';
      else if (tag === 'code') t += '`' + c.textContent + '`';
      else if (c.classList && c.classList.contains('wikilink')) t += '[[' + (c.dataset.node || '') + ']]';
      else if (c.classList && c.classList.contains('file-attach')) t += '[' + c.textContent + ']';
      else if (tag === 'br') t += '\n';
      else t += inner;
    });
    return t;
  };
  root.childNodes.forEach(n => {
    if (n.nodeType === 3) { if (n.nodeValue.trim()) lines.push(n.nodeValue); return; }
    if (n.nodeType !== 1) return;
    const tag = n.tagName.toLowerCase();
    if (tag === 'h1') lines.push('# ' + inlineOf(n));
    else if (tag === 'h2') lines.push('## ' + inlineOf(n));
    else if (tag === 'h3') lines.push('### ' + inlineOf(n));
    else if (tag === 'ul' || tag === 'ol') { let k = 0; n.querySelectorAll(':scope > li').forEach(li => { k++; lines.push((tag === 'ol' ? k + '. ' : '- ') + inlineOf(li)); }); }
    else if (tag === 'blockquote') lines.push('> ' + inlineOf(n).replace(/\n/g, ' '));
    else if (tag === 'pre') lines.push('```\n' + n.textContent + '\n```');
    else if (tag === 'table') { const rows = n.querySelectorAll('tr'); rows.forEach((tr, ri) => { const cells = Array.from(tr.children).map(td => inlineOf(td)); lines.push('| ' + cells.join(' | ') + ' |'); if (ri === 0) lines.push('|' + cells.map(() => '---').join('|') + '|'); }); }
    else if (tag === 'hr') lines.push('---');
    else { const tx = inlineOf(n); if (tx.trim()) lines.push(tx); }
    lines.push('');
  });
  return lines.join('\n').replace(/\n{3,}/g, '\n\n').trimEnd() + '\n';
}

/* ---------------- doc ---------------- */
function renderDoc() {
  if (!S.ws) return;
  const pn = S.ws.name || '未命名项目';
  if ($('docProjectName')) $('docProjectName').textContent = pn;
  if ($('mapProjectName')) $('mapProjectName').textContent = pn;
  if ($('fsProjectName')) $('fsProjectName').textContent = pn + ' · 修订 r' + S.ws.rev;
  const src = $('docSource'), prev = $('docPreview');
  src.value = S.ws.doc || '';
  prev.innerHTML = markdownToHtml(S.ws.doc || '');
  $('docState').textContent = '修订 r' + S.ws.rev + ' · 文档 v' + S.ws.docVersion;
  renderDocSide();
}
function renderDocSide() {
  const md = S.ws.doc || '';
  const ol = $('docOutline'); clear(ol);
  md.split('\n').forEach(ln => { const m = ln.match(/^(#{1,3})\s+(.*)$/); if (m) { const it = ce('div', 'list-item', '  '.repeat(m[1].length - 1) + m[2]); it.style.cursor = 'pointer'; it.addEventListener('click', () => { const hs = $('docPreview').querySelectorAll('h1,h2,h3'); for (const h of hs) { if (h.textContent === m[2]) { h.scrollIntoView({ block: 'center' }); h.style.outline = '2px solid #5b9dff'; setTimeout(() => h.style.outline = '', 1200); break; } } }); ol.appendChild(it); } });
  if (!ol.children.length) ol.appendChild(ce('div', 'muted small', '暂无标题'));
  const links = $('docLinks'); clear(links);
  const refs = []; const re = /\[\[([A-Za-z0-9_-]+)(?:\|([^\]]+))?\]\]/g; let m;
  while ((m = re.exec(md))) refs.push({ id: m[1], label: m[2] || m[1] });
  const nodeMap = {}; (S.ws.mindmap.nodes || []).forEach(n => { nodeMap[n.id] = n; });
  refs.forEach(r => {
    const n = nodeMap[r.id]; const it = ce('div', 'list-item', '[[' + r.id + ']] → ' + (n ? n.title : '（未找到节点）'));
    it.style.cursor = 'pointer'; it.addEventListener('click', () => { S.selectedNode = r.id; setView('map'); });
    links.appendChild(it);
  });
  // 反向链接：其它项目文档中提到当前节点
  const nodeTitleToId = {}; (S.ws.mindmap.nodes || []).forEach(n => { nodeTitleToId[n.title] = n.id; });
  Object.keys(nodeTitleToId).forEach(t => { if (t && md.indexOf('[[' + nodeTitleToId[t] + ']]') < 0 && md.indexOf(t) >= 0 && t.length > 1) { links.appendChild(ce('div', 'list-item muted', '正文提及：' + t + '（' + nodeTitleToId[t] + '）')); } });
  if (!links.children.length) links.appendChild(ce('div', 'muted small', '用 [[节点ID]] 建立双链'));
  const tags = $('docTags'); clear(tags);
  const found = new Set(); const tre = /(^|\s)#([\p{L}\p{N}_-]{1,24})/gu; while ((m = tre.exec(md))) found.add(m[2]);
  found.forEach(t => tags.appendChild(ce('span', 'tag', '#' + t)));
  if (!found.size) tags.appendChild(ce('span', 'muted small', '暂无标签'));
  const revs = $('docRevisions'); clear(revs);
  (S.ws.revisions || []).slice().reverse().slice(0, 12).forEach(r => {
    const it = ce('div', 'list-item', '#' + r.rev + ' ' + r.kind + ' · ' + r.summary + ' · ' + r.by);
    if (r.doc) { const b = ce('button', 'btn btn-sm', '恢复'); b.addEventListener('click', async () => { try { await api('/api/projects/' + S.pid + '/revisions/' + r.rev + '/restore', 'POST', {}); await silentReload(); toast('已恢复修订 #' + r.rev); } catch (e) { toast(e.message); } }); it.appendChild(b); }
    revs.appendChild(it);
  });
}
async function saveDoc(force) {
  if (!S.ws || (!S.dirty && !force)) return;
  S.dirty = false;
  try {
    const r = await api('/api/projects/' + S.pid + '/doc', 'POST', { baseRev: S.ws.rev, doc: $('docSource').value });
    S.ws.rev = r.rev; S.ws.docVersion = r.docVersion; S.ws.doc = $('docSource').value;
    $('docState').textContent = '已保存 · 修订 r' + S.ws.rev + ' · 文档 v' + S.ws.docVersion;
    const d = await api('/api/projects/' + S.pid); S.ws = d.snapshot; renderDocSide();
  } catch (e) {
    if (e.status === 409) { toast('版本冲突：已刷新为最新，请重新编辑'); const d = await api('/api/projects/' + S.pid); S.ws = d.snapshot; renderDoc(); }
    else toast('保存失败：' + e.message);
  }
}
function scheduleDocSave() { S.dirty = true; $('docState').textContent = '未保存的修改…'; clearTimeout(S.saveTimer); S.saveTimer = setTimeout(() => saveDoc(false), 900); }
function syncFromPreview() { $('docSource').value = domToMarkdown($('docPreview')); scheduleDocSave(); }
async function upsertNodeLine(node) {
  if (!node || !S.ws) return;
  let md = S.ws.doc || '';
  const line = '- [[' + node.id + ']] ' + node.title + '（' + node.status + '）';
  const re = new RegExp('^- \\[\\[' + node.id.replace(/[^A-Za-z0-9_-]/g, '') + '\\]\\].*$', 'm');
  if (re.test(md)) md = md.replace(re, line);
  else {
    if (!/^## 导图节点\s*$/m.test(md)) md = md.replace(/\s*$/, '\n\n## 导图节点\n\n');
    md = md.replace(/(## 导图节点\s*\n)/, '$1\n' + line + '\n');
  }
  if (md === S.ws.doc) return;
  try {
    const r = await api('/api/projects/' + S.pid + '/doc', 'POST', { baseRev: S.ws.rev, doc: md });
    S.ws.rev = r.rev; S.ws.docVersion = r.docVersion; S.ws.doc = md;
    $('docSource').value = md; $('docPreview').innerHTML = markdownToHtml(md); $('docState').textContent = '已写回文档 · r' + S.ws.rev;
  } catch (_) { /* 冲突时下次刷新再同步 */ }
}

/* ---------------- map ---------------- */
function nodeColorByLayer(l) { return l; }
function renderMap() {
  if (!S.ws) return;
  const world = $('mapWorld'); clear(world);
  const stage = $('mapStage');
  // 层参考环
  for (let l = 0; l < 9; l++) {
    const ring = ce('div', 'map-grid');
    const size = 260 + l * 90;
    ring.style.cssText = 'width:' + size + 'px;height:' + size + 'px;left:' + (-size / 2) + 'px;top:' + (-size / 2) + 'px;transform:translateZ(' + (l * 60) + 'px)';
    world.appendChild(ring);
  }
  const nodes = S.ws.mindmap.nodes || [];
  const byId = {}; nodes.forEach(n => { byId[n.id] = n; });
  // 图谱连线：父节点 → 子节点（回正时是 2D 图谱视图；旋转进入 3D 时自动隐藏连线）
  nodes.forEach(n => {
    const p = byId[n.parentId]; if (!p) return;
    const px = Number(p.x) || 0, py = Number(p.y) || 0, pz = (Number(p.layer) || 0) * 60 + (Number(p.z) || 0);
    const dx = (Number(n.x) || 0) - px, dy = (Number(n.y) || 0) - py;
    const len = Math.max(14, Math.hypot(dx, dy));
    const edge = ce('div', 'map-edge');
    edge.style.width = len.toFixed(1) + 'px';
    edge.style.transform = 'translate3d(' + px + 'px,' + py + 'px,' + pz + 'px) rotateZ(' + (Math.atan2(dy, dx) * 180 / Math.PI).toFixed(2) + 'deg)';
    world.appendChild(edge);
  });
  nodes.forEach(n => {
    const lv = Number(n.layer) || 0;
    const el = ce('div', 'map-node layer-' + lv + ' status-' + (n.status || 'pending') + (S.selectedNode === n.id ? ' selected' : ''));
    el.dataset.node = n.id;
    el.style.transform = 'translate3d(' + (Number(n.x) || 0) + 'px,' + (Number(n.y) || 0) + 'px,' + (lv * 60 + (Number(n.z) || 0)) + 'px)';
    el.appendChild(ce('div', 'nd-title', (n.type === 'system' ? '⚙ ' : '') + n.title));
    el.appendChild(ce('div', 'nd-sub', n.id + ' · L' + lv + ' · ' + (n.status || 'pending') + (n.groupId ? ' · 群' + n.groupId : '')));
    bindNodeDrag(el, n);
    world.appendChild(el);
  });
  applyMapTransform();
  const leg = $('mapLayers'); clear(leg);
  (S.ws.mindmap.layers || []).forEach(l => { const t = ce('span', 'tag', l.index + ' ' + l.name); t.title = l.hint || ''; leg.appendChild(t); });
  renderInspector();
}
function fitMapView() {
  if (!S.ws) return;
  const stage = $('mapStage'); const sw = stage.clientWidth, sh = stage.clientHeight;
  if (sw < 80 || sh < 80) return;
  const nodes = S.ws.mindmap.nodes || [];
  if (!nodes.length) { S.zoom = 1; S.panX = 0; S.panY = 0; return; }
  let minX = Infinity, maxX = -Infinity, minY = Infinity, maxY = -Infinity;
  nodes.forEach(n => {
    const x = Number(n.x) || 0, y = Number(n.y) || 0;
    if (x < minX) minX = x; if (x > maxX) maxX = x;
    if (y < minY) minY = y; if (y > maxY) maxY = y;
  });
  // 节点卡片约 160×48，四周留出空间，并给画布底部提示条留出余量
  const boxW = (maxX - minX) + 190, boxH = (maxY - minY) + 66;
  const cx = (minX + maxX) / 2, cy = (minY + maxY) / 2;
  const z = Math.max(0.45, Math.min(0.95, Math.min((sw * 0.88) / boxW, (sh * 0.78) / boxH)));
  S.zoom = Math.round(z * 100) / 100;
  S.panX = Math.round(-cx * S.zoom);
  S.panY = Math.round(-cy * S.zoom - sh * 0.02);
}
function applyMapTransform() {
  const w = $('mapWorld');
  w.style.transform = 'translate(' + S.panX + 'px,' + S.panY + 'px) rotateX(' + S.rotX + 'deg) rotateY(' + S.rotY + 'deg) scale(' + S.zoom + ')';
  const is3d = Math.abs(S.rotX) > 1 || Math.abs(S.rotY) > 1;
  w.classList.toggle('is-3d', is3d);
  $('mapStage').classList.toggle('is-3d', is3d);
}
function bindNodeDrag(el, n) {
  let start = null;
  el.addEventListener('pointerdown', ev => {
    if (ev.button !== undefined && ev.button !== 0) return;
    ev.stopPropagation(); el.setPointerCapture(ev.pointerId);
    start = { x: ev.clientX, y: ev.clientY, nx: Number(n.x) || 0, ny: Number(n.y) || 0, moved: false };
  });
  el.addEventListener('pointermove', ev => {
    if (!start) return;
    const dx = (ev.clientX - start.x) / S.zoom, dy = (ev.clientY - start.y) / S.zoom;
    if (Math.abs(dx) + Math.abs(dy) > 4) start.moved = true;
    n.x = Math.round(start.nx + dx); n.y = Math.round(start.ny + dy);
    el.style.transform = 'translate3d(' + n.x + 'px,' + n.y + 'px,' + ((Number(n.layer) || 0) * 60 + (Number(n.z) || 0)) + 'px)';
  });
  el.addEventListener('pointerup', async ev => {
    if (!start) return; const moved = start.moved; start = null;
    S.selectedNode = n.id; if (!moved) { renderMap(); return; }
    try {
      const r = await api('/api/projects/' + S.pid + '/nodes/' + n.id + '/patch', 'POST', { x: n.x, y: n.y });
      Object.assign(n, r.node); S.ws.rev = r.rev; S.ws.mindmapVersion = r.mindmapVersion;
      upsertNodeLine(n); renderMap();
    } catch (e) { toast('写回失败：' + e.message); }
  });
  el.addEventListener('dblclick', ev => { ev.stopPropagation(); resetMapView(); });
}
function resetMapView() { S.rotX = 0; S.rotY = 0; fitMapView(); $('mapRotate').value = 0; $('mapRotY').value = 0; applyMapTransform(); }
function renderInspector() {
  const box = $('nodeInspector'); clear(box);
  const n = (S.ws.mindmap.nodes || []).find(x => x.id === S.selectedNode);
  if (!n) {
    const d = ce('div', 'inspector-empty');
    d.appendChild(document.createTextNode('点击画布中的节点'));
    d.appendChild(ce('br'));
    d.appendChild(ce('span', '', '查看与编辑节点属性'));
    box.appendChild(d); return;
  }
  const ih = ce('div', 'obs-side-title');
  ih.appendChild(ce('span', '节点检查器 · ' + n.id));
  ih.appendChild(ce('small', '', 'NODE'));
  box.appendChild(ih);
  const groups = S.ws.groups || [];
  const addField = (label, input) => { const l = ce('label', '', label); l.appendChild(input); box.appendChild(l); };
  const title = ce('input', 'inp'); title.value = n.title || ''; addField('标题', title);
  const status = ce('select', 'inp'); ['pending', 'running', 'waiting', 'done', 'blocked', 'failed'].forEach(s => { const o = ce('option', '', s); o.value = s; if (s === n.status) o.selected = true; status.appendChild(o); }); addField('状态', status);
  const layer = ce('select', 'inp'); (S.ws.mindmap.layers || []).forEach(l => { const o = ce('option', '', l.index + ' · ' + l.name); o.value = l.index; if (l.index === n.layer) o.selected = true; layer.appendChild(o); }); addField('层（平面调整）', layer);
  const fp = ce('input', 'inp'); fp.type = 'number'; fp.value = n.layer; addField('层高（Z 附加）', fp);
  const gsel = ce('select', 'inp'); const g0 = ce('option', '', '（不绑定群）'); g0.value = ''; gsel.appendChild(g0); groups.forEach(g => { const o = ce('option', '', g.name + ' · ' + g.boundNodes.length + ' 节点'); o.value = g.id; if (g.id === n.groupId) o.selected = true; gsel.appendChild(o); }); addField('绑定群（groupId）', gsel);
  if (n.type === 'system' || n.systemId) { const si = ce('input', 'inp'); si.value = n.systemId || ''; si.disabled = true; addField('systemId', si); }
  if (n.type === 'choice') { const sel = ce('select', 'inp'); const d = ce('option', '', '未选择'); d.value = ''; sel.appendChild(d); (n.options || []).forEach(op => { const o = ce('option', '', op); o.value = op; if (op === n.selected) o.selected = true; sel.appendChild(o); }); addField('人工 A/B 选择', sel); sel.addEventListener('change', async () => { try { const r = await api('/api/projects/' + S.pid + '/nodes/' + n.id + '/patch', 'POST', { selected: sel.value }); Object.assign(n, r.node); S.ws.rev = r.rev; await upsertNodeLine(n); renderInspector(); renderDoc(); } catch (e) { toast(e.message); } }); }
  const prompt = ce('textarea'); prompt.value = n.prompt || ''; addField('提示词 / 上下文', prompt);
  const output = ce('textarea'); output.value = n.output || ''; addField('输出 / 内容', output);
  const row = ce('div', 'row');
  const save = ce('button', 'btn btn-primary btn-sm', '保存节点');
  save.addEventListener('click', async () => {
    try {
      const body = { title: title.value, status: status.value, layer: Number(layer.value), z: Number(fp.value) || 0, groupId: gsel.value, prompt: prompt.value, output: output.value };
      const r = await api('/api/projects/' + S.pid + '/nodes/' + n.id + '/patch', 'POST', body);
      Object.assign(n, r.node); S.ws.rev = r.rev; S.ws.mindmapVersion = r.mindmapVersion;
      await upsertNodeLine(n); renderMap(); renderDoc(); toast('已保存并写回文档');
    } catch (e) { toast('保存失败：' + e.message); }
  });
  const run = ce('button', 'btn btn-sm', '运行节点');
  run.addEventListener('click', async () => {
    try {
      const r = await api('/api/projects/' + S.pid + '/nodes/' + n.id + '/run', 'POST', {});
      n.status = 'running'; n.output = r.run.output; await silentReload(); toast('运行记录：' + r.run.status + (r.simulated ? '（本地模拟，未接入真实模型）' : ''));
    } catch (e) { toast(e.message); }
  });
  row.appendChild(save); row.appendChild(run); box.appendChild(row);
  if (n.groupId && n.groupId === S.selectedGroup) box.appendChild(ce('div', 'muted small', '已绑定当前群'));
}

/* ---------------- timeline ---------------- */
function tlEvents() { return ((S.ws.timeline || {}).events || []).slice().sort((a, b) => a.order - b.order); }
function renderTimeline() {
  if (!S.ws) return;
  const list = $('tlList'); clear(list); const evs = tlEvents();
  if (!evs.length) list.appendChild(ce('div', 'muted', '暂无时间轴事件'));
  evs.forEach(ev => {
    const row = ce('div', 'tl-item'); row.draggable = true; row.dataset.eid = ev.id;
    const handle = ce('div', 'tl-handle', '≡'); handle.title = '拖动调整顺序'; row.appendChild(handle);
    const main = ce('div', 'tl-main');
    main.appendChild(ce('div', 'tl-title', (ev.milestone ? '★ ' : '') + ev.title));
    const meta = ce('div', 'tl-meta');
    const msLabel = ce('label', '', ''); const ms = ce('input'); ms.type = 'checkbox'; ms.checked = !!ev.milestone; msLabel.appendChild(ms); msLabel.appendChild(document.createTextNode(' 里程碑'));
    ms.addEventListener('change', async () => { try { await api('/api/projects/' + S.pid + '/timeline/' + ev.id, 'PATCH', { milestone: ms.checked }); await silentReload(); } catch (e) { toast(e.message); } });
    const at = ce('input', 'inp'); at.style.cssText = 'min-height:30px;width:170px;font-size:12px'; at.value = ev.at || ''; at.placeholder = '时间点 ISO/自定义'; at.addEventListener('change', async () => { try { await api('/api/projects/' + S.pid + '/timeline/' + ev.id, 'PATCH', { at: at.value }); await silentReload(); } catch (e) { toast(e.message); } });
    meta.appendChild(msLabel); meta.appendChild(at); meta.appendChild(ce('span', '', ev.kind + (ev.nodeId ? ' · ' + ev.nodeId : '') + ' · #' + ev.order));
    main.appendChild(meta); row.appendChild(main); list.appendChild(row);
    row.addEventListener('dragstart', e => { e.dataTransfer.setData('text/plain', ev.id); row.classList.add('dragging'); });
    row.addEventListener('dragend', () => row.classList.remove('dragging'));
  });
  if (!list.dataset.bound) {
    list.dataset.bound = '1';
    list.addEventListener('dragover', e => { e.preventDefault(); const dragging = list.querySelector('.dragging'); if (!dragging) return; const after = dragAfter(list.querySelectorAll('.tl-item:not(.dragging)'), e.clientY); if (after == null) list.appendChild(dragging); else list.insertBefore(dragging, after); });
    list.addEventListener('drop', e => { e.preventDefault(); const ids = Array.from(list.querySelectorAll('.tl-item')).map(x => x.dataset.eid); saveReorder(ids); });
  }
  const box = $('tl3d'); clear(box);
  evs.forEach(ev => { const s = ce('div', 'tl-slab' + (ev.milestone ? ' milestone' : ''), (ev.milestone ? '★ ' : '') + ev.title + (ev.at ? ' · ' + ev.at : '')); box.appendChild(s); });
}
function dragAfter(items, y) { let best = null, bestOff = -Infinity; items.forEach(it => { const r = it.getBoundingClientRect(); const off = y - r.top - r.height / 2; if (off < 0 && off > bestOff) { bestOff = off; best = it; } }); return best; }
async function saveReorder(ids) {
  try {
    const r = await api('/api/projects/' + S.pid + '/timeline/reorder', 'POST', { baseRev: S.ws.rev, ids });
    S.ws.rev = r.rev; S.ws.timelineVersion = r.timelineVersion; S.ws.timeline.events = r.events; renderTimeline(); toast('时间轴顺序已保存');
  } catch (e) { if (e.status === 409) { toast('时间轴已被他人修改，已刷新'); silentReload(); } else toast(e.message); }
}

/* ---------------- chat ---------------- */
function currentGroup() { return (S.ws.groups || []).find(g => g.id === S.selectedGroup); }
function renderChat() {
  if (!S.ws) return;
  const gl = $('chatGroupList'); clear(gl);
  (S.ws.groups || []).forEach(g => {
    const el = ce('div', 'chat-group-item' + (g.id === S.selectedGroup ? ' active' : ''));
    el.appendChild(ce('div', '', '# ' + g.name + ' · ' + (g.kind === 'friends' ? '朋友小群' : g.kind === 'agents' ? '智能体协作群' : '项目群')));
    el.appendChild(ce('div', 'muted small', g.members.length + ' 成员 · ' + g.boundNodes.length + ' 绑定节点 · ' + ((S.ws.messages || {})[g.id] || []).length + ' 消息'));
    el.addEventListener('click', () => { S.selectedGroup = g.id; renderChat(); loadMessages(g.id); });
    gl.appendChild(el);
  });
  if (!(S.ws.groups || []).length) gl.appendChild(ce('div', 'muted small', '还没有群，点右上角“建群”'));
  const g = currentGroup();
  $('chatTitle').textContent = g ? g.name : '选择一个群';
  $('chatMembers').textContent = g ? g.members.map(m => m.name + '（' + m.kind + '/' + m.role + (m.online ? '·在线' : '') + '）').join('、') + (g.boundNodes.length ? ' · 绑定节点：' + g.boundNodes.join(',') : '') : '';
  renderMsgs();
}
function renderMsgs() {
  const box = $('chatMsgs'); clear(box);
  const g = currentGroup(); if (!g) return;
  const me = S.identity ? S.identity.name : 'admin';
  ((S.ws.messages || {})[g.id] || []).forEach(m => {
    const kind = m.kind === 'system' ? ' sys' : (m.kind === 'command' ? ' cmd' : (m.from === me ? ' me' : ''));
    const b = ce('div', 'bubble' + kind);
    if (m.kind !== 'system') b.appendChild(ce('div', 'who', (m.fromName || m.from) + ' · ' + (m.role || '') + (m.kind === 'command' ? ' · 命令' : '')));
    b.appendChild(document.createTextNode(m.text + (m.kind === 'command' ? (m.resultOk === false ? '  ✗ 未生效' : '  ✓ 已生效') : '')));
    box.appendChild(b);
  });
  box.scrollTop = box.scrollHeight;
}
async function loadMessages(gid) {
  try { const r = await api('/api/projects/' + S.pid + '/groups/' + gid + '/messages'); S.ws.messages = S.ws.messages || {}; S.ws.messages[gid] = r.messages || []; renderChat(); } catch (_) {}
}

/* ---------------- system ---------------- */
async function loadCatalog() { try { const r = await api('/api/catalog'); S.catalog = r.systems || []; } catch (_) {} }
function renderSystem() {
  const grid = $('sysGrid'); clear(grid);
  if (!S.catalog.length) { grid.appendChild(ce('div', 'muted', '加载系统目录…')); return; }
  S.catalog.forEach(sys => {
    const card = ce('div', 'sys-card');
    card.appendChild(ce('h4', '', sys.id + ' · ' + sys.name));
    const ul = ce('ul'); sys.functions.forEach(f => ul.appendChild(ce('li', '', f))); card.appendChild(ul);
    card.appendChild(ce('div', 'small muted', '调用方：' + sys.callers.join(' / ')));
    card.appendChild(ce('div', 'small muted', '角色：' + sys.roles.join(', ') + ' · 运行端：' + sys.runtime));
    card.appendChild(ce('div', 'small', '状态：' + sys.status));
    const row = ce('div', 'row');
    const add = ce('button', 'btn btn-sm', '添加为 system 节点'); add.addEventListener('click', () => addSystemNode(sys)); row.appendChild(add);
    const inv = ce('button', 'btn btn-sm', '调用'); inv.addEventListener('click', async () => {
      try {
        const r = await api('/api/mcp/call', 'POST', { tool: 'tarsmind.tool.call', projectId: S.pid, systemId: sys.id, function: sys.functions[0] || 'invoke', nodeId: S.selectedNode || '' });
        toast('调用 ' + sys.id + ' → ' + r.mode + (r.event ? '（已写入时间轴）' : '（仅映射，未执行真实外部动作）'));
        if (r.mode === 'executed') silentReload();
      } catch (e) { toast(e.message); }
    });
    row.appendChild(inv); card.appendChild(row); grid.appendChild(card);
  });
}
async function addSystemNode(sys) {
  const mm = JSON.parse(JSON.stringify(S.ws.mindmap));
  const id = 'sys-' + sys.id.replace(/[^A-Za-z0-9]/g, '-');
  if (mm.nodes.some(n => n.id === id)) { toast('画布上已有该系统节点'); return; }
  const idx = mm.nodes.length;
  mm.nodes.push({ id, parentId: 'n1', type: 'system', title: sys.name, layer: 2, systemId: sys.id, prompt: sys.functions.join('；'), status: 'pending', x: 360 + (idx % 3) * 70, y: -90 + (idx % 5) * 46, z: 12 });
  mm.edges.push({ from: 'n1', to: id, label: '系统' });
  try {
    const r = await api('/api/projects/' + S.pid + '/mindmap', 'PUT', { baseRev: S.ws.rev, mindmap: mm });
    S.ws.rev = r.rev; S.ws.mindmapVersion = r.mindmapVersion; await silentReload(); toast('已添加 system 节点 ' + id);
  } catch (e) { toast('添加失败：' + e.message); }
}

/* ---------------- people ---------------- */
async function loadPersonas() { try { const r = await api('/api/personas'); S.personas = r.personas || []; } catch (_) {} }
async function loadTemplates() { try { const r = await api('/api/agent-templates'); S.templates = r.templates || []; } catch (_) {} }
function renderPeople() {
  if (!S.ws) return;
  const pg = $('personaGrid'); clear(pg);
  S.personas.forEach(p => {
    const card = ce('div', 'sys-card');
    card.appendChild(ce('h4', '', p.name + ' · ' + p.id + (p.id === S.ws.personaId ? '（当前）' : '')));
    card.appendChild(ce('div', 'small muted', p.description || ''));
    card.appendChild(ce('div', 'small muted', '模块：' + (p.defaultModules || []).join(', ') + ' · 偏好模型：' + (p.preferredProviders || []).join(', ')));
    card.appendChild(ce('div', 'small muted', '记忆提示：' + (p.memoryPrompt || '')));
    const b = ce('button', 'btn btn-sm', '应用职业'); b.addEventListener('click', async () => { try { const r = await api('/api/projects/' + S.pid + '/persona', 'POST', { personaId: p.id }); toast('已应用职业：' + r.persona.name); silentReload(); } catch (e) { toast(e.message); } });
    card.appendChild(b); pg.appendChild(card);
  });
  const tg = $('agentTpl'); clear(tg);
  S.templates.forEach(t => {
    const card = ce('div', 'sys-card');
    card.appendChild(ce('h4', '', t.name + ' · ' + t.id));
    card.appendChild(ce('div', 'small muted', t.systemPrompt));
    card.appendChild(ce('div', 'small muted', '沙箱：' + t.sandbox + ' · 连接器：' + t.connector + ' · 工具：' + (t.toolWhitelist || []).join(', ')));
    const b = ce('button', 'btn btn-sm', '一键部署'); b.addEventListener('click', async () => { try { await api('/api/projects/' + S.pid + '/agents', 'POST', { templateId: t.id }); toast('已部署：' + t.name); silentReload(); } catch (e) { toast(e.message); } });
    card.appendChild(b); tg.appendChild(card);
  });
  const al = $('agentList'); clear(al);
  (S.ws.agents || []).forEach(a => {
    const it = ce('div', 'list-item', a.name + '（' + a.templateId + '）· ' + a.sandbox + ' · 连接器 ' + a.connector + ' · ' + a.status);
    const del = ce('button', 'btn btn-sm btn-danger', '移除'); del.addEventListener('click', async () => { try { await api('/api/projects/' + S.pid + '/agents/' + a.id, 'DELETE'); silentReload(); } catch (e) { toast(e.message); } });
    it.appendChild(del); al.appendChild(it);
  });
  if (!al.children.length) al.appendChild(ce('div', 'muted small', '尚未部署智能体'));
  const cl = $('connectorList'); clear(cl);
  (S.ws.connectors || []).forEach(c => {
    const it = ce('div', 'list-item');
    it.appendChild(ce('div', '', c.kind + ' · ' + c.name + ' · ' + (c.baseUrl || '(stdio/本地)')));
    it.appendChild(ce('div', 'small muted', '状态：' + c.status + (c.keyMasked ? ' · 密钥：' + c.keyMasked : '') + (c.lastProbe ? ' · 最近探活 ' + c.lastProbe : '') + (c.lastError ? ' · ' + c.lastError : '')));
    const probe = ce('button', 'btn btn-sm', '探活'); probe.addEventListener('click', async () => { try { const r = await api('/api/projects/' + S.pid + '/connectors/' + c.id + '/probe', 'POST', {}); toast(r.reachable ? '探活成功：reachable' : '探活失败：' + (r.connector.lastError || 'unreachable')); silentReload(); } catch (e) { toast(e.message); } });
    const del = ce('button', 'btn btn-sm btn-danger', '删除'); del.addEventListener('click', async () => { try { await api('/api/projects/' + S.pid + '/connectors/' + c.id, 'DELETE'); silentReload(); } catch (e) { toast(e.message); } });
    it.appendChild(probe); it.appendChild(del); cl.appendChild(it);
  });
  if (!cl.children.length) cl.appendChild(ce('div', 'muted small', '暂无连接器'));
}

/* ---------------- wire events ---------------- */
function wire() {
  document.querySelectorAll('.nav-item,.bottom-nav button,.obs-tab').forEach(b => b.addEventListener('click', () => setView(b.dataset.view)));
  $('roleSelect').addEventListener('change', async () => { renderIdentity(); try { const me = await api('/api/identity/me'); S.identity = me.identity; } catch (_) {} renderIdentity(); silentReload(); });
  $('projSelect').addEventListener('change', e => selectProject(e.target.value));
  $('btnNewProj').addEventListener('click', async () => { const c = await api('/api/projects', 'POST', { name: '故事导图 ' + new Date().toLocaleTimeString(), template: 'story', positioning: '9 层协作与人工选择' }); await refreshProjects(); await selectProject(c.id); });
  $('btnNewBlank').addEventListener('click', async () => { const c = await api('/api/projects', 'POST', { name: '空白项目 ' + new Date().toLocaleTimeString(), template: 'blank' }); await refreshProjects(); await selectProject(c.id); });
  $('btnExport').addEventListener('click', async () => { const res = await fetch('/api/projects/' + S.pid + '/export.tmind', { headers: { 'X-TarsMind-Token': S.token } }); const blob = await res.blob(); const a = ce('a'); a.href = URL.createObjectURL(blob); a.download = (S.ws.name || 'project') + '.tmind'; a.click(); toast('已导出 .tmind'); });
  $('fileImport').addEventListener('change', async e => { const f = e.target.files[0]; if (!f) return; const buf = await f.arrayBuffer(); const bytes = new Uint8Array(buf); let bin = ''; for (let i = 0; i < bytes.length; i += 0x8000) bin += String.fromCharCode.apply(null, bytes.subarray(i, i + 0x8000)); const b64 = btoa(bin); try { if (f.name.endsWith('.tmind')) { const r = await api('/api/projects/import-tmind', 'POST', { dataBase64: b64, name: f.name }); await refreshProjects(); await selectProject(r.id); } else { const txt = new TextDecoder().decode(bytes); const obj = JSON.parse(txt); const r = await api('/api/projects', 'POST', { name: obj.name || f.name, template: 'story' }); await api('/api/projects/' + r.id + '/import-mindmap', 'POST', { data: obj }); await refreshProjects(); await selectProject(r.id); } toast('导入成功'); } catch (err) { toast('导入失败（网关旧导图请用 .mindmap.json 内容导入）：' + err.message); } });
  $('docModes').addEventListener('click', e => { const b = e.target.closest('button'); if (!b) return; S.editorMode = b.dataset.mode; document.querySelectorAll('#docModes button').forEach(x => x.classList.toggle('active', x === b)); $('docWrap').className = 'doc-wrap mode-' + S.editorMode; });
  $('richTool').addEventListener('click', e => {
    const b = e.target.closest('button'); if (!b) return;
    const pv = $('docPreview'); pv.focus();
    if (b.dataset.cmd) { const parts = b.dataset.cmd.split(':'); try { document.execCommand(parts[0], false, parts[1] ? '<' + parts[1] + '>' : null); } catch (_) {} syncFromPreview(); }
    else if (b.dataset.act === 'table') { document.execCommand('insertHTML', false, '<table><tr><th>列1</th><th>列2</th></tr><tr><td>内容</td><td>内容</td></tr></table><p><br></p>'); syncFromPreview(); }
    else if (b.dataset.act === 'wiki') { const id = prompt('要链接的节点 ID（如 n1）', S.selectedNode || 'n1'); if (id) { document.execCommand('insertHTML', false, ' <span class="wikilink" data-node="' + esc(id) + '">[[' + esc(id) + ']]</span> '); syncFromPreview(); } }
  });
  $('docSource').addEventListener('input', () => { $('docPreview').innerHTML = markdownToHtml($('docSource').value); scheduleDocSave(); });
  $('docPreview').addEventListener('input', () => { clearTimeout(S.saveTimer); S.dirty = true; $('docState').textContent = '未保存的修改…'; S.saveTimer = setTimeout(syncFromPreview, 900); });
  $('docPreview').addEventListener('click', e => { const w = e.target.closest('.wikilink'); if (w) { S.selectedNode = w.dataset.node; setView('map'); toast('已定位节点 ' + w.dataset.node); } });
  $('btnDocSave').addEventListener('click', () => { if (S.editorMode === 'preview') syncFromPreview(); saveDoc(true); });
  $('docSearch').addEventListener('input', () => { const q = $('docSearch').value.trim(); const box = $('docSearchResults'); clear(box); if (!q) return; (S.ws.doc || '').split('\n').forEach((ln, i) => { if (ln.toLowerCase().includes(q.toLowerCase())) box.appendChild(ce('div', 'list-item', 'L' + (i + 1) + ' · ' + ln.slice(0, 80))); }); });
  $('btnDocxExport').addEventListener('click', async () => { const res = await api('/api/projects/' + S.pid + '/docx/export', 'POST', null, new Uint8Array(0)); const blob = await res.blob(); const a = ce('a'); a.href = URL.createObjectURL(blob); a.download = (S.ws.name || 'doc') + '.docx'; a.click(); toast('已导出最小 .docx（仅段落/标题样式）'); });
  $('fileDocx').addEventListener('change', async e => { const f = e.target.files[0]; if (!f) return; const buf = await f.arrayBuffer(); try { const r = await api('/api/projects/' + S.pid + '/docx/import', 'POST', null, buf); await silentReload(); toast('已导入 Word 文本'); } catch (err) { toast('Word 导入失败：' + err.message); } });
  $('fileAttach').addEventListener('change', async e => { const f = e.target.files[0]; if (!f) return; if (f.size > 512 * 1024) { toast('附件过大（演示界面限制 512KB 内联）'); return; } const rd = new FileReader(); rd.onload = () => { $('docSource').value = $('docSource').value.replace(/\s*$/, '\n\n[附件:' + f.name + '](' + rd.result + ')\n'); $('docPreview').innerHTML = markdownToHtml($('docSource').value); scheduleDocSave(); toast('已插入附件引用'); }; rd.readAsDataURL(f); });
  // map controls
  $('mapRotate').addEventListener('input', e => { S.rotX = Number(e.target.value); applyMapTransform(); });
  $('mapRotY').addEventListener('input', e => { S.rotY = Number(e.target.value); applyMapTransform(); });
  $('btnMapZoomIn').addEventListener('click', () => { S.zoom = Math.min(2.2, S.zoom * 1.15); applyMapTransform(); });
  $('btnMapZoomOut').addEventListener('click', () => { S.zoom = Math.max(0.45, S.zoom / 1.15); applyMapTransform(); });
  $('btnMapReset').addEventListener('click', resetMapView);
  $('mapStage').addEventListener('dblclick', resetMapView);
  $('mapStage').addEventListener('wheel', e => { e.preventDefault(); S.zoom = Math.max(0.45, Math.min(2.2, S.zoom * (e.deltaY < 0 ? 1.08 : 0.93))); applyMapTransform(); }, { passive: false });
  $('mapStage').addEventListener('pointerdown', e => { if (e.target === $('mapStage') || e.target.classList.contains('map-grid')) { S.selectedNode = ''; renderMap(); } });
  $('btnMapSave').addEventListener('click', async () => { try { const r = await api('/api/projects/' + S.pid + '/mindmap', 'PUT', { baseRev: S.ws.rev, mindmap: S.ws.mindmap }); S.ws.rev = r.rev; S.ws.mindmapVersion = r.mindmapVersion; toast('导图已保存'); } catch (e) { toast('保存失败：' + e.message); } });
  $('btnMapValidate').addEventListener('click', async () => { const r = await api('/api/projects/' + S.pid + '/validate', 'POST', {}); toast(r.ok ? '校验通过：9 层语义与引用一致' : '校验发现问题：' + (r.errors || []).join('；')); });
  // timeline
  $('btnAddHeartbeat').addEventListener('click', async () => { try { await api('/api/projects/' + S.pid + '/heartbeat', 'POST', { kind: 'heartbeat', title: '手动心跳：' + (S.selectedNode || '项目') + ' 状态同步', nodeId: S.selectedNode || '' }); await silentReload(); toast('心跳事件已写入时间轴'); } catch (e) { toast(e.message); } });
  $('btnTl3d').addEventListener('click', () => $('tl3d').classList.toggle('hidden'));
  // chat
  $('btnNewGroup').addEventListener('click', async () => {
    const name = prompt('群名称（如：项目群 / 朋友小群 / 智能体协作群）', '项目群'); if (!name) return;
    const kindRaw = prompt('群类型：friends=朋友小群 / project=项目群 / agents=智能体协作群', 'project') || 'project';
    const members = (S.ws.agents || []).map(a => ({ id: a.id, name: a.name, kind: 'agent', role: 'agent', online: true }));
    try { const r = await api('/api/projects/' + S.pid + '/groups', 'POST', { name, kind: kindRaw, members }); S.selectedGroup = r.group.id; await silentReload(); renderChat(); toast('已创建群：' + name); } catch (e) { toast(e.message); }
  });
  $('btnBindNode').addEventListener('click', async () => { if (!S.selectedNode) { toast('请先在 3D 导图中选中一个节点'); return; } if (!S.selectedGroup) { toast('请先选择一个群'); return; } try { await api('/api/projects/' + S.pid + '/nodes/' + S.selectedNode + '/patch', 'POST', { groupId: S.selectedGroup }); await silentReload(); toast('节点 ' + S.selectedNode + ' 已绑定当前群'); } catch (e) { toast(e.message); } });
  $('chatForm').addEventListener('submit', async e => {
    e.preventDefault(); const text = $('chatText').value.trim(); if (!text) return; if (!S.selectedGroup) { toast('请先建群或选择群'); return; }
    try { const r = await api('/api/projects/' + S.pid + '/groups/' + S.selectedGroup + '/messages', 'POST', { text }); $('chatText').value = ''; if (!r.ok) toast('命令未生效：' + (r.error || '')); await silentReload(); await loadMessages(S.selectedGroup); } catch (err) { toast(err.message); }
  });
  // connectors
  $('connForm').addEventListener('submit', async e => {
    e.preventDefault();
    try { await api('/api/projects/' + S.pid + '/connectors', 'POST', { kind: $('connKind').value, name: $('connName').value, baseUrl: $('connUrl').value, apiKey: $('connKey').value }); $('connKey').value = ''; toast('配置已保存（status=configured，尚未探活）'); await silentReload(); } catch (err) { toast(err.message); }
  });
}
function touchNone(res) { if (!res) return res; return res; }

document.addEventListener('DOMContentLoaded', () => { wire(); boot(); });
