'use strict';
/* TarsMind 0.1.0 前端：无第三方依赖，DOM API 构建动态区域。 */
const S = { token: '', mode: 'standalone', identity: null, projects: [], ws: null, pid: '', view: 'doc', editorMode: 'edit',
  selectedNode: '', selectedGroup: '', zoom: 0.85, panX: 0, panY: 0, mapFitted: false, rotX: 0, rotY: 0, catalog: [], personas: [], templates: [],
  dirty: false, saveTimer: null, docSideTimer: null, saveInFlight: false, isComposing: false, renderedDoc: null, sse: null,
  nodeTypes: [], platformAgents: [], mcpServers: [], mapFilter: 'all', mapStatusFilter: '', inspectorDirty: false,
  mapDrawerMode: '', mapOptimizing: false, mapLastReport: null, mapLastOptimize: null, optAgentId: '' };

const NODE_TYPES_FALLBACK = [
  { id: 'keypoint', label: '要点', icon: '◆', hint: '普通要点、说明或占位节点' },
  { id: 'prompt', label: '提示词', icon: '✎', hint: '任务提示词、约束与交付要求' },
  { id: 'context', label: '参考上下文', icon: '▤', hint: '引用文档、节点输出或外部资料作为上下文' },
  { id: 'fetch', label: '抓取源', icon: '↯', hint: '抓取 URL 正文并沉淀到节点输出' },
  { id: 'agent', label: '智能体', icon: '✦', hint: '绑定平台智能体，按提示词与工具执行' },
  { id: 'tool', label: '工具', icon: '⚒', hint: '直接调用 MCP 工具或内置工具并传参' },
  { id: 'run', label: '运行任务', icon: '▶', hint: '显式运行任务节点（与运行中状态区分）' },
  { id: 'config', label: '配置', icon: '⚙', hint: '模型、沙箱、轮次等键值配置' },
  { id: 'collab', label: '协作', icon: '⇄', hint: '多智能体并行分工与汇总' },
  { id: 'review', label: '复核', icon: '✓', hint: '事实核查、风险与合规复核' },
  { id: 'choice', label: '人工决策', icon: '⑂', hint: 'A/B 选项由人拍板' },
  { id: 'output', label: '产物', icon: '▣', hint: '阶段或最终交付物' },
  { id: 'module', label: '模块沉淀', icon: '◈', hint: '把可复用内容沉淀为模块' },
  { id: 'system', label: '系统', icon: '⌂', hint: '系统目录中的系统/网关入口' }
];
const BUILTIN_TOOLS = [
  { name: 'tm.context', label: '上下文构建', desc: '项目文档 + 引用节点 + 来源' },
  { name: 'tm.list_nodes', label: '节点列表', desc: '读取导图节点摘要' },
  { name: 'tm.doc.read', label: '文档读取', desc: '读取当前项目文档' },
  { name: 'tm.fetch_url', label: '网页抓取', desc: '抓取 URL 正文' },
  { name: 'tm.map_test', label: '导图测试', desc: '校验结构/绑定/布局，返回评分与问题列表' },
  { name: 'tm.map_snapshot', label: '创建快照', desc: '保存导图与文档节点行，供后续回滚' },
  { name: 'tm.map_snapshots', label: '快照列表', desc: '查看可回滚的导图快照' },
  { name: 'tm.map_rollback', label: '快照回滚', desc: '回滚到指定快照（回滚前自动备份）' },
  { name: 'tm.map_apply', label: '批量改图', desc: '原子增删改节点/连线，自动快照+校验+同步文档' }
];
const STATUS_LABEL = { pending: '待处理', running: '运行中', waiting: '等待中', done: '已完成', blocked: '受阻', failed: '失败' };
function nodeTypes() { return (S.nodeTypes && S.nodeTypes.length) ? S.nodeTypes : NODE_TYPES_FALLBACK; }
function nodeTypeMeta(t) { const id = t || 'keypoint'; return nodeTypes().find(x => x.id === id) || { id, label: id, icon: '◆', hint: '' }; }
function statusLabel(s) { return STATUS_LABEL[s || 'pending'] || (s || 'pending'); }
function hostOf(u) { try { return new URL(u).host; } catch (_) { return u || ''; } }
function snippet(s, n) { s = String(s == null ? '' : s).replace(/\s+/g, ' ').trim(); return s.length > n ? s.slice(0, n) + '…' : s; }
try { const savedMode = localStorage.getItem('tm-editor-mode'); if (['edit', 'read', 'split', 'source'].includes(savedMode)) S.editorMode = savedMode; } catch (_) {}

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
    loadCatalog(); loadPersonas(); loadTemplates(); await loadMapMeta();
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
  clearTimeout(S.saveTimer); clearTimeout(S.docSideTimer);
  S.pid = id; S.selectedNode = ''; S.selectedGroup = ''; S.mapFitted = false;
  S.mapDrawerMode = ''; S.mapOptimizing = false; S.mapLastReport = null; S.mapLastOptimize = null;
  if ($('mapDrawer')) $('mapDrawer').classList.add('hidden');
  S.dirty = false; S.saveInFlight = false; S.isComposing = false; S.renderedDoc = null;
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
  ['doc', 'mindmap', 'timeline', 'node', 'run', 'group', 'agent', 'connector', 'snapshot', 'org'].forEach(t => es.addEventListener(t, () => { if (!S.dirty) silentReload(); }));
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
  reloadTimer = setTimeout(async () => { if (!S.pid) return; try { const d = await api('/api/projects/' + S.pid); S.ws = d.snapshot; renderAll(); refreshProjects().catch(() => {}); } catch (_) {} }, 180);
}
async function reloadNow() {
  clearTimeout(reloadTimer);
  if (!S.pid) return;
  try { const d = await api('/api/projects/' + S.pid); S.ws = d.snapshot; renderAll(); await refreshProjects(); } catch (_) {}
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
  if (v === 'map') {
    renderMap(); if (!S.mapFitted) { fitMapView(); S.mapFitted = true; applyMapTransform(); }
    loadMapMeta().then(() => { if (S.view === 'map' && !S.inspectorDirty) renderInspector(); });
  }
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
  s = s.replace(/~~([^~]+)~~/g, '<del>$1</del>');
  s = s.replace(/==([^=]+)==/g, '<mark>$1</mark>');
  s = s.replace(/(^|\W)\*([^*\n]+)\*(?=\W|$)/g, '$1<em>$2</em>');
  s = s.replace(/\[\[([A-Za-z0-9_-]+)(?:\|([^\]]+))?\]\]/g, (m, id, label) => '<span class="wikilink" data-node="' + id + '" title="Ctrl+点击打开节点 ' + id + '">[[' + (label || id) + ']]</span>');
  s = s.replace(/\[([^\]]+)\]\((https?:\/\/[^)\s]+)\)/g, '<a class="ext-link" href="$2" target="_blank" rel="noopener noreferrer">$1</a>');
  s = s.replace(/!\[([^\]]*)\]\((data:[^)]{0,400000})\)/g, '<span class="file-attach">附件：$1</span>');
  s = s.replace(/\[附件:?([^\]]+)\]\((data:[^)]{0,400000})\)/g, '<span class="file-attach" data-name="$1" data-url="$2">附件：$1</span>');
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
    if (/^\s*([-*])\s+\[([ xX])\]\s*/.test(ln)) {
      let l = '<ul>'; while (i < lines.length && (m = lines[i].match(/^\s*[-*]\s+\[([ xX])\]\s*(.*)$/))) {
        const done = m[1].toLowerCase() === 'x';
        l += '<li class="task-item' + (done ? ' task-done' : '') + '">' + inlineMd(m[2]) + '</li>'; i++;
      }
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
      const qlines = [];
      while (i < lines.length && (m = lines[i].match(/^\s*>\s?(.*)$/))) { if (m[1].trim()) qlines.push(m[1]); i++; }
      if (qlines.length) out.push('<blockquote>' + qlines.map(inlineMd).join('<br>') + '</blockquote>');
      continue;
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
      if (c.nodeType === 3) { t += c.nodeValue; return; }
      if (c.nodeType !== 1) return;
      const tag = c.tagName.toLowerCase(); const inner = inlineOf(c);
      if (tag === 'strong' || tag === 'b') t += '**' + inner + '**';
      else if (tag === 'em' || tag === 'i') t += '*' + inner + '*';
      else if (tag === 'del' || tag === 's' || tag === 'strike') t += '~~' + inner + '~~';
      else if (tag === 'mark') t += '==' + inner + '==';
      else if (tag === 'code') t += '`' + c.textContent + '`';
      else if (c.classList && c.classList.contains('wikilink')) t += '[[' + (c.dataset.node || '') + ']]';
      else if (c.classList && c.classList.contains('file-attach')) {
        const url = c.dataset.url || '';
        t += url ? '[' + (c.dataset.name || c.textContent.replace(/^附件：?/, '')) + '](' + url + ')' : c.textContent;
      } else if (tag === 'a') { const href = c.getAttribute('href') || ''; t += href ? '[' + inner + '](' + href + ')' : inner; }
      else if (tag === 'br') t += '\n';
      else t += inner;
    });
    return t;
  };
  const pushBlocks = nodes => {
    Array.from(nodes).forEach(n => {
      if (n.nodeType === 3) { const tx = n.nodeValue.replace(/\s+/g, ' ').trim(); if (tx) { lines.push(tx); lines.push(''); } return; }
      if (n.nodeType !== 1) return;
      const tag = n.tagName.toLowerCase();
      if (tag === 'p' || tag === 'div' || tag === 'section' || tag === 'article') {
        const hasBlock = Array.from(n.children).some(c => /^(p|div|section|article|h[1-6]|ul|ol|blockquote|pre|table|hr)$/.test(c.tagName.toLowerCase()));
        if (hasBlock) { pushBlocks(n.childNodes); return; }
        const tx = inlineOf(n).replace(/\n+$/, '');
        if (tx.trim()) lines.push(tx);
        lines.push('');
      } else if (/^h[1-6]$/.test(tag)) {
        const lv = Math.min(3, Number(tag[1])); const tx = inlineOf(n).trim();
        if (tx) { lines.push('#'.repeat(lv) + ' ' + tx); lines.push(''); }
      } else if (tag === 'ul' || tag === 'ol') {
        let k = 0;
        Array.from(n.children).forEach(li => {
          if (li.tagName.toLowerCase() !== 'li') return;
          k++;
          let inner = inlineOf(li).replace(/\n+/g, ' ').trim();
          let prefix = tag === 'ol' ? k + '. ' : '- ';
          if (li.classList && li.classList.contains('task-item')) prefix += (li.classList.contains('task-done') ? '[x] ' : '[ ] ');
          else if (/^☑\s*/.test(inner)) { prefix = '- [x] '; inner = inner.replace(/^☑\s*/, ''); }
          else if (/^☐\s*/.test(inner)) { prefix = '- [ ] '; inner = inner.replace(/^☐\s*/, ''); }
          else if (/^\[[xX]\]\s*/.test(inner)) { prefix = '- [x] '; inner = inner.replace(/^\[[xX]\]\s*/, ''); }
          else if (/^\[ \]\s*/.test(inner)) { prefix = '- [ ] '; inner = inner.replace(/^\[ \]\s*/, ''); }
          lines.push(prefix + inner);
        });
        lines.push('');
      } else if (tag === 'blockquote') {
        const qlines = inlineOf(n).split('\n').map(l => l.trim()).filter(Boolean);
        if (qlines.length) { qlines.forEach(l => lines.push('> ' + l)); lines.push(''); }
      } else if (tag === 'pre') {
        lines.push('```'); n.textContent.replace(/\n+$/, '').split('\n').forEach(l => lines.push(l)); lines.push('```'); lines.push('');
      } else if (tag === 'table') {
        Array.from(n.querySelectorAll('tr')).forEach((tr, ri) => {
          const cells = Array.from(tr.children).map(td => inlineOf(td).replace(/\n+/g, ' ').replace(/\|/g, '\\|').trim());
          lines.push('| ' + cells.join(' | ') + ' |');
          if (ri === 0) lines.push('| ' + cells.map(() => '---').join(' | ') + ' |');
        });
        lines.push('');
      } else if (tag === 'hr') { lines.push('---'); lines.push(''); }
      else { const tx = inlineOf(n).trim(); if (tx) { lines.push(tx); lines.push(''); } }
    });
  };
  pushBlocks(root.childNodes);
  return lines.join('\n').replace(/\n{3,}/g, '\n\n').replace(/\s+$/, '') + '\n';
}

/* ---------------- doc ---------------- */
function docStats(md) {
  const raw = String(md || '');
  const text = raw.replace(/```[\s\S]*?```/g, ' ')
    .replace(/\[\[([A-Za-z0-9_-]+)(?:\|([^\]]+))?\]\]/g, (m, id, label) => label || id)
    .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
    .replace(/[#>*_`~=\-\[\]()|!]/g, ' ')
    .replace(/\s+/g, ' ').trim();
  const cjk = (text.match(/[\u3400-\u9fff]/g) || []).length;
  const latin = (text.replace(/[\u3400-\u9fff]/g, ' ').match(/[A-Za-z0-9]+(?:['’-][A-Za-z0-9]+)*/g) || []).length;
  return { words: cjk + latin, lines: raw ? raw.split('\n').length : 0 };
}
function setDocStatus(kind, md) {
  const el = $('docState'); if (!el) return;
  const text = md != null ? md : ($('docSource') ? $('docSource').value : '');
  const st = docStats(text);
  el.classList.toggle('dirty', kind === 'dirty' || kind === 'error');
  el.classList.toggle('error', kind === 'error');
  if (kind === 'dirty') el.textContent = '未保存的修改 · ' + st.words + ' 字';
  else if (kind === 'saving') el.textContent = '保存中… · ' + st.words + ' 字';
  else if (kind === 'error') el.textContent = '保存失败，修改仍保留在本地 · ' + st.words + ' 字';
  else el.textContent = '已保存 · 修订 r' + (S.ws ? S.ws.rev : 0) + ' · 文档 v' + (S.ws ? S.ws.docVersion : 0) + ' · ' + st.words + ' 字';
}
function previewIsEmpty() { const pv = $('docPreview'); return !pv.textContent.trim() && !pv.querySelector('table,hr,pre'); }
function setPreviewHtml(md) {
  const pv = $('docPreview');
  pv.innerHTML = markdownToHtml(md);
  pv.classList.toggle('is-empty', !String(md || '').trim());
}
function applyDocToEditor(md) {
  const src = $('docSource'), prev = $('docPreview');
  src.value = md;
  setPreviewHtml(md);
  S.renderedDoc = md; S.dirty = false; S.saveInFlight = false;
  setDocStatus('saved', md);
}
function renderDoc(force) {
  if (!S.ws) return;
  const pn = S.ws.name || '未命名项目';
  if ($('docProjectName')) $('docProjectName').textContent = pn;
  if ($('mapProjectName')) $('mapProjectName').textContent = pn;
  if ($('fsProjectName')) $('fsProjectName').textContent = pn + ' · 修订 r' + S.ws.rev;
  const md = S.ws.doc || '';
  const src = $('docSource'), prev = $('docPreview');
  const activeInEditor = document.activeElement && (document.activeElement === src || prev.contains(document.activeElement));
  const busy = S.dirty || S.saveInFlight || S.isComposing || activeInEditor;
  // 本地正在编辑/保存时，SSE 刷新绝不覆盖编辑器 DOM，避免跳光标、丢选区与破坏撤销栈
  if (force || S.renderedDoc === null) {
    applyDocToEditor(md);
  } else if (!busy && md !== S.renderedDoc) {
    applyDocToEditor(md);
  }
  if (!S.dirty && !S.saveInFlight && !S.isComposing) setDocStatus('saved', src.value);
  renderDocSide();
}
function jumpToSourceLine(lineIdx, opts) {
  opts = opts || {};
  if (S.editorMode === 'edit' || S.editorMode === 'read') setEditorMode('source');
  const ta = $('docSource'); const lines = ta.value.split('\n');
  lineIdx = Math.max(0, Math.min(lines.length - 1, lineIdx));
  let pos = 0; for (let i = 0; i < lineIdx; i++) pos += lines[i].length + 1;
  ta.focus();
  if (opts.selectLen) ta.setSelectionRange(pos + (opts.col || 0), pos + (opts.col || 0) + opts.selectLen);
  else ta.setSelectionRange(pos, pos);
  const lh = parseFloat(getComputedStyle(ta).lineHeight) || 26;
  ta.scrollTop = Math.max(0, lineIdx * lh - ta.clientHeight * 0.35);
}
function jumpToOutline(item, idx) {
  if (S.editorMode === 'source' || S.editorMode === 'split') { jumpToSourceLine(item.line); return; }
  const hs = $('docPreview').querySelectorAll('h1,h2,h3'); const h = hs[idx]; if (!h) return;
  h.scrollIntoView({ behavior: 'smooth', block: 'center' });
  h.classList.remove('flash'); void h.offsetWidth; h.classList.add('flash');
  setTimeout(() => h.classList.remove('flash'), 1300);
}
function outlineLabel(s) {
  return String(s || '').replace(/\[\[([A-Za-z0-9_-]+)(?:\|([^\]]+))?\]\]/g, (m, id, label) => label || id)
    .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1').replace(/[*_`~=]/g, '');
}
function renderDocSide() {
  const md = $('docSource') ? $('docSource').value : ((S.ws && S.ws.doc) || '');
  const ol = $('docOutline'); clear(ol);
  const outline = [];
  md.split('\n').forEach((ln, i) => { const m = ln.match(/^(#{1,3})\s+(.*)$/); if (m) outline.push({ level: m[1].length, text: m[2], line: i }); });
  outline.forEach((item, idx) => {
    const it = ce('div', 'list-item outline-item', '  '.repeat(item.level - 1) + outlineLabel(item.text));
    it.title = '跳转到第 ' + (item.line + 1) + ' 行';
    it.style.cursor = 'pointer';
    it.addEventListener('click', () => jumpToOutline(item, idx));
    ol.appendChild(it);
  });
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
function setEditorMode(mode, silent) {
  if (!['edit', 'read', 'split', 'source'].includes(mode)) mode = 'edit';
  S.editorMode = mode;
  try { localStorage.setItem('tm-editor-mode', mode); } catch (_) {}
  document.querySelectorAll('#docModes button').forEach(x => { const on = x.dataset.mode === mode; x.classList.toggle('active', on); x.setAttribute('aria-pressed', on ? 'true' : 'false'); });
  const wrap = $('docWrap'), prev = $('docPreview'), src = $('docSource');
  const prevRatio = prev.scrollHeight > prev.clientHeight ? prev.scrollTop / (prev.scrollHeight - prev.clientHeight) : 0;
  const srcRatio = src.scrollHeight > src.clientHeight ? src.scrollTop / (src.scrollHeight - src.clientHeight) : 0;
  wrap.className = 'doc-wrap mode-' + mode;
  prev.setAttribute('contenteditable', mode === 'edit' ? 'true' : 'false');
  prev.setAttribute('aria-readonly', mode === 'edit' ? 'false' : 'true');
  const tw = document.querySelector('.obs-toolbar-wrap'); if (tw) tw.style.display = mode === 'read' ? 'none' : '';
  const saveBtn = $('btnDocSave'); if (saveBtn) saveBtn.disabled = mode === 'read';
  if (!silent) {
    const md = src.value;
    setPreviewHtml(md); S.renderedDoc = md;
    if (mode === 'edit') requestAnimationFrame(() => { if (prev.scrollHeight > prev.clientHeight) prev.scrollTop = prevRatio * (prev.scrollHeight - prev.clientHeight); prev.focus({ preventScroll: true }); });
    else if (mode === 'read') requestAnimationFrame(() => { if (prev.scrollHeight > prev.clientHeight) prev.scrollTop = prevRatio * (prev.scrollHeight - prev.clientHeight); });
    else if (mode === 'source') requestAnimationFrame(() => { src.focus({ preventScroll: true }); if (src.scrollHeight > src.clientHeight) src.scrollTop = srcRatio * (src.scrollHeight - src.clientHeight); });
    updateToolbarState();
  }
}
function updateToolbarState() {
  if (S.editorMode !== 'edit') { document.querySelectorAll('#richTool button').forEach(b => b.classList.remove('on')); return; }
  document.querySelectorAll('#richTool button[data-cmd]').forEach(b => {
    const c = (b.dataset.cmd || '').split(':')[0]; let on = false;
    try { if (['bold', 'italic', 'strikeThrough', 'insertUnorderedList', 'insertOrderedList'].includes(c)) on = document.queryCommandState(c); } catch (_) {}
    b.classList.toggle('on', !!on);
  });
}
function applyToolbarCommand(btn) {
  if (S.editorMode === 'read') return;
  if (S.editorMode === 'source' || S.editorMode === 'split') { applyMarkdownAction(btn); return; }
  const pv = $('docPreview'); pv.focus();
  const cmd = btn.dataset.cmd, act = btn.dataset.act;
  if (cmd) {
    const parts = cmd.split(':');
    try { document.execCommand(parts[0], false, parts[1] ? '<' + parts[1] + '>' : null); } catch (_) {}
  } else if (act === 'table') {
    document.execCommand('insertHTML', false, '<table><tr><th>列1</th><th>列2</th></tr><tr><td>内容</td><td>内容</td></tr></table><p><br></p>');
  } else if (act === 'task') {
    document.execCommand('insertUnorderedList');
    document.execCommand('insertText', false, '☐ ');
  } else if (act === 'wiki') {
    const sel = window.getSelection(); const selText = sel && !sel.isCollapsed ? sel.toString().replace(/\s+/g, ' ').trim() : '';
    const id = prompt('要链接的节点 ID（如 n1）', S.selectedNode || 'n1'); if (!id) return;
    const safeId = id.replace(/[^A-Za-z0-9_-]/g, ''); if (!safeId) return;
    const label = selText && selText.length <= 40 ? selText : safeId;
    pv.focus();
    document.execCommand('insertHTML', false, '<span class="wikilink" data-node="' + esc(safeId) + '">[[' + esc(safeId === label ? safeId : safeId + '|' + label) + ']]</span>');
  }
  syncFromPreview();
  updateToolbarState();
}
function mdWrapSelection(ta, pre, post, placeholder) {
  const s = ta.selectionStart, e = ta.selectionEnd, val = ta.value;
  const sel = val.slice(s, e) || placeholder || '';
  ta.value = val.slice(0, s) + pre + sel + post + val.slice(e);
  ta.focus(); ta.setSelectionRange(s + pre.length, s + pre.length + sel.length);
  ta.dispatchEvent(new Event('input', { bubbles: true }));
}
function mdLinePrefix(ta, mode) {
  const s = ta.selectionStart, e = ta.selectionEnd, val = ta.value;
  const ls = val.lastIndexOf('\n', s - 1) + 1;
  let le = val.indexOf('\n', e); if (le < 0) le = val.length;
  const block = val.slice(ls, le); const lines = block.split('\n');
  let next;
  if (mode === 'ol') next = lines.map((l, i) => (i + 1) + '. ' + l.replace(/^(#{1,3}\s|>\s?|[-*+]\s|\d+\.\s|-\s\[[ xX]\]\s*)/, '')).join('\n');
  else {
    const prefix = mode === 'task' ? '- [ ] ' : mode === 'quote' ? '> ' : mode === 'h1' ? '# ' : mode === 'h2' ? '## ' : mode === 'h3' ? '### ' : '- ';
    const strip = /^(#{1,3}\s|>\s?|[-*+]\s|\d+\.\s|-\s\[[ xX]\]\s*)/;
    const all = lines.length && lines.every(l => l.startsWith(prefix));
    next = lines.map(l => {
      const base = l.replace(strip, '');
      return all ? base : prefix + base;
    }).join('\n');
  }
  ta.value = val.slice(0, ls) + next + val.slice(le);
  ta.focus(); ta.setSelectionRange(ls, ls + next.length);
  ta.dispatchEvent(new Event('input', { bubbles: true }));
}
function insertWikiInSource(ta) {
  const s = ta.selectionStart, e = ta.selectionEnd, val = ta.value, sel = val.slice(s, e).replace(/\s+/g, ' ').trim();
  const id = prompt('要链接的节点 ID（如 n1）', S.selectedNode || 'n1'); if (!id) return;
  const safeId = id.replace(/[^A-Za-z0-9_-]/g, ''); if (!safeId) return;
  const snip = sel && sel.length <= 40 ? '[[' + safeId + '|' + sel + ']]' : '[[' + safeId + ']]';
  ta.value = val.slice(0, s) + snip + val.slice(e);
  ta.focus(); ta.setSelectionRange(s + snip.length, s + snip.length);
  ta.dispatchEvent(new Event('input', { bubbles: true }));
}
function applyMarkdownAction(btn) {
  const ta = $('docSource'); ta.focus();
  const cmd = btn.dataset.cmd || '', act = btn.dataset.act || '';
  const s = ta.selectionStart, e = ta.selectionEnd, val = ta.value, sel = val.slice(s, e);
  if (cmd === 'formatBlock:h1') mdLinePrefix(ta, 'h1');
  else if (cmd === 'formatBlock:h2') mdLinePrefix(ta, 'h2');
  else if (cmd === 'formatBlock:h3') mdLinePrefix(ta, 'h3');
  else if (cmd === 'formatBlock:blockquote') mdLinePrefix(ta, 'quote');
  else if (cmd === 'formatBlock:pre') {
    const inner = sel || '代码';
    const snip = '```\n' + inner + '\n```';
    ta.value = val.slice(0, s) + snip + val.slice(e); ta.setSelectionRange(s + 4, s + 4 + inner.length);
    ta.dispatchEvent(new Event('input', { bubbles: true }));
  } else if (cmd === 'insertUnorderedList') mdLinePrefix(ta, 'ul');
  else if (cmd === 'insertOrderedList') mdLinePrefix(ta, 'ol');
  else if (cmd === 'bold') mdWrapSelection(ta, '**', '**', '加粗文字');
  else if (cmd === 'italic') mdWrapSelection(ta, '*', '*', '斜体文字');
  else if (cmd === 'strikeThrough') mdWrapSelection(ta, '~~', '~~', '删除线');
  else if (act === 'task') mdLinePrefix(ta, 'task');
  else if (act === 'wiki') insertWikiInSource(ta);
  else if (act === 'table') {
    const snip = '\n| 列1 | 列2 |\n| --- | --- |\n| 内容 | 内容 |\n';
    ta.value = val.slice(0, s) + snip + val.slice(e);
    const p = s + snip.indexOf('内容') + 2; ta.setSelectionRange(p, p);
    ta.dispatchEvent(new Event('input', { bubbles: true }));
  }
}
function indentSourceSelection(ta, indent) {
  const s = ta.selectionStart, e = ta.selectionEnd, val = ta.value;
  if (s === e && indent) {
    ta.value = val.slice(0, s) + '  ' + val.slice(e); ta.focus(); ta.setSelectionRange(s + 2, s + 2);
    ta.dispatchEvent(new Event('input', { bubbles: true })); return;
  }
  const ls = val.lastIndexOf('\n', s - 1) + 1;
  let le = val.indexOf('\n', e); if (le < 0) le = val.length;
  let removed = 0;
  const next = val.slice(ls, le).split('\n').map(l => {
    if (indent) return '  ' + l;
    const n = (l.match(/^ {1,2}/) || [''])[0].length; removed += n; return l.slice(n);
  }).join('\n');
  ta.value = val.slice(0, ls) + next + val.slice(le);
  ta.focus();
  if (indent) ta.setSelectionRange(s + 2, e + 2 * next.split('\n').length);
  else ta.setSelectionRange(Math.max(ls, s - removed), Math.max(ls, e - removed));
  ta.dispatchEvent(new Event('input', { bubbles: true }));
}
function tryMarkdownSpaceShortcut(e) {
  const sel = window.getSelection(); if (!sel || !sel.rangeCount || !sel.isCollapsed) return false;
  const root = $('docPreview');
  const node = sel.anchorNode; const el = node && (node.nodeType === 1 ? node : node.parentElement);
  if (!el || !root.contains(el) || el.closest('pre,table')) return false;
  let block = el.closest('p,div,h1,h2,h3,blockquote');
  if (!block) return false;
  const isRoot = block === root; // 空编辑器里文字可能直接挂在根容器下，此时只替换根内容，绝不能替换根节点
  if (!isRoot && block.tagName.toLowerCase() === 'li') return false;
  const r = document.createRange(); r.selectNodeContents(block); r.setEnd(sel.anchorNode, sel.anchorOffset);
  const before = r.toString();
  if (!/^(#{1,3}|[-*+]|1\.|>|\[ ?\]|- \[[ xX]?\])$/.test(before)) return false;
  e.preventDefault();
  // 取出标记之后的剩余文字（通常为空），再用干净的块元素直接替换当前块，避免 execCommand 把上一块裹进列表
  let rest = '';
  try {
    const after = document.createRange(); after.setStart(sel.anchorNode, sel.anchorOffset); after.setEnd(block, block.childNodes.length);
    const tmp = document.createElement('div'); tmp.appendChild(after.cloneContents()); rest = tmp.textContent;
  } catch (_) { rest = ''; }
  const mark = before.trim();
  let newEl, caretEl;
  if (/^#{1,3}$/.test(mark)) {
    newEl = document.createElement('h' + mark.length);
    if (rest) newEl.textContent = rest; else newEl.appendChild(document.createElement('br'));
    caretEl = newEl;
  } else if (mark === '>') {
    newEl = document.createElement('blockquote');
    if (rest) newEl.textContent = rest; else newEl.appendChild(document.createElement('br'));
    caretEl = newEl;
  } else {
    newEl = document.createElement(mark === '1.' ? 'ol' : 'ul');
    const li = document.createElement('li');
    if (/^\[|^- \[/.test(mark)) li.className = 'task-item';
    if (rest) li.textContent = rest; else li.appendChild(document.createElement('br'));
    newEl.appendChild(li); caretEl = li;
  }
  if (isRoot) { root.innerHTML = ''; root.appendChild(newEl); }
  else block.parentNode.replaceChild(newEl, block);
  root.classList.remove('is-empty');
  const cr = document.createRange(); cr.selectNodeContents(caretEl); cr.collapse(true);
  sel.removeAllRanges(); sel.addRange(cr);
  syncFromPreview();
  return true;
}
function insertPlainTextInPreview(text) {
  const lines = String(text).replace(/\r\n?/g, '\n').split('\n');
  lines.forEach((line, idx) => {
    if (idx > 0) document.execCommand('insertParagraph', false);
    if (line) document.execCommand('insertText', false, line);
  });
  syncFromPreview();
}
function previewKeydown(e) {
  if (S.editorMode !== 'edit') return;
  if ((e.ctrlKey || e.metaKey) && !e.altKey) {
    const k = e.key.toLowerCase();
    if (k === 's') return;
    if (k === 'b' || k === 'i') { e.preventDefault(); document.execCommand(k === 'b' ? 'bold' : 'italic'); syncFromPreview(); updateToolbarState(); return; }
    if (k === 'k') { e.preventDefault(); const btn = document.querySelector('#richTool button[data-act="wiki"]'); if (btn) applyToolbarCommand(btn); return; }
  }
  if (e.key === 'Tab' && !e.ctrlKey && !e.metaKey && !e.altKey) {
    e.preventDefault();
    document.execCommand('insertText', false, '  ');
    syncFromPreview(); return;
  }
  if (e.key === 'Enter' && !e.shiftKey && !e.ctrlKey && !e.metaKey && !e.altKey && !e.isComposing) {
    const sel = window.getSelection();
    if (sel && sel.rangeCount) {
      const node = sel.anchorNode; const el = node && (node.nodeType === 1 ? node : node.parentElement);
      const bq = el && el.closest ? el.closest('blockquote') : null;
      if (bq && $('docPreview').contains(bq)) {
        const bR = document.createRange(); bR.selectNodeContents(bq);
        try { bR.setEnd(sel.anchorNode, sel.anchorOffset); } catch (_) {}
        let aText = '';
        try { const aR = document.createRange(); aR.setStart(sel.anchorNode, sel.anchorOffset); aR.setEnd(bq, bq.childNodes.length); aText = aR.toString(); } catch (_) {}
        if (!bR.toString().trim() && !aText.trim()) {
          // 空的引用行再按一次 Enter 直接退出引用，变成普通段落
          e.preventDefault();
          const p = document.createElement('p'); p.appendChild(document.createElement('br'));
          const parent = bq.parentNode;
          if (bq.nextSibling) parent.insertBefore(p, bq.nextSibling); else parent.appendChild(p);
          parent.removeChild(bq);
          const r = document.createRange(); r.setStart(p, 0); r.collapse(true);
          sel.removeAllRanges(); sel.addRange(r);
          syncFromPreview();
          return;
        }
      }
    }
  }
  if (e.key === ' ' && !e.ctrlKey && !e.metaKey && !e.altKey && !e.isComposing) {
    if (tryMarkdownSpaceShortcut(e)) return;
  }
}
function sourceKeydown(e) {
  const ta = e.target;
  if ((e.ctrlKey || e.metaKey) && !e.altKey) {
    const k = e.key.toLowerCase();
    if (k === 's') return;
    if (k === 'b') { e.preventDefault(); mdWrapSelection(ta, '**', '**', '加粗文字'); return; }
    if (k === 'i') { e.preventDefault(); mdWrapSelection(ta, '*', '*', '斜体文字'); return; }
    if (k === 'k') { e.preventDefault(); insertWikiInSource(ta); return; }
  }
  if (e.key === 'Tab' && !e.ctrlKey && !e.metaKey && !e.altKey) { e.preventDefault(); indentSourceSelection(ta, !e.shiftKey); return; }
  if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
    const s = ta.selectionStart, en = ta.selectionEnd;
    if (s !== en) return;
    const val = ta.value, ls = val.lastIndexOf('\n', s - 1) + 1, line = val.slice(ls, s);
    const lm = line.match(/^(\s*)([-*+]|\d+\.)\s+(\[[ xX]\]\s+)?(.*)$/);
    if (lm) {
      e.preventDefault();
      if (!lm[4].trim()) {
        ta.value = val.slice(0, ls) + val.slice(s); ta.setSelectionRange(ls, ls);
      } else {
        let mk = lm[2]; if (/^\d+\.$/.test(mk)) mk = (parseInt(mk, 10) + 1) + '.';
        const ins = '\n' + lm[1] + mk + ' ' + (lm[3] ? '[ ] ' : '');
        ta.value = val.slice(0, s) + ins + val.slice(en); ta.setSelectionRange(s + ins.length, s + ins.length);
      }
      ta.dispatchEvent(new Event('input', { bubbles: true })); return;
    }
    const bm = line.match(/^(\s*>\s?)(.*)$/);
    if (bm) {
      e.preventDefault();
      if (!bm[2].trim()) { ta.value = val.slice(0, ls) + val.slice(s); ta.setSelectionRange(ls, ls); }
      else { const ins = '\n' + bm[1]; ta.value = val.slice(0, s) + ins + val.slice(en); ta.setSelectionRange(s + ins.length, s + ins.length); }
      ta.dispatchEvent(new Event('input', { bubbles: true }));
    }
  }
}
function syncFromPreview() {
  if (!S.ws || S.editorMode !== 'edit') return;
  const md = domToMarkdown($('docPreview'));
  const src = $('docSource');
  if (src.value !== md) src.value = md;
  $('docPreview').classList.toggle('is-empty', previewIsEmpty());
  scheduleDocSave(md);
}
function scheduleDocSave(md) {
  if (md == null) md = $('docSource').value;
  S.dirty = true; setDocStatus('dirty', md);
  clearTimeout(S.saveTimer); clearTimeout(S.docSideTimer);
  S.docSideTimer = setTimeout(() => { if (S.ws && !S.isComposing) renderDocSide(); }, 180);
  S.saveTimer = setTimeout(() => saveDoc(false), 900);
}
async function saveDoc(force) {
  if (!S.ws) return;
  if (S.isComposing) return;
  if (!S.dirty) {
    if (force) { setDocStatus('saved', $('docSource').value); toast('已保存'); }
    return;
  }
  clearTimeout(S.saveTimer); clearTimeout(S.docSideTimer);
  const md = $('docSource').value;
  S.dirty = false; S.saveInFlight = true; setDocStatus('saving', md);
  try {
    const r = await api('/api/projects/' + S.pid + '/doc', 'POST', { baseRev: S.ws.rev, doc: md });
    S.ws.rev = r.rev; S.ws.docVersion = r.docVersion; S.ws.doc = md;
    S.renderedDoc = md; S.saveInFlight = false;
    const d = await api('/api/projects/' + S.pid);
    if (d.snapshot && S.ws) { d.snapshot.doc = md; S.ws = d.snapshot; S.renderedDoc = md; }
    if (S.dirty) setDocStatus('dirty', $('docSource').value);
    else if (!S.isComposing) setDocStatus('saved', $('docSource').value);
    renderDocSide();
    if (force) toast('已保存');
  } catch (e) {
    S.saveInFlight = false; S.dirty = true; setDocStatus('error', $('docSource').value);
    if (e.status === 409) {
      toast('版本冲突：已刷新为最新，请重新编辑');
      const d = await api('/api/projects/' + S.pid); S.ws = d.snapshot; S.renderedDoc = null; S.dirty = false; renderDoc(true);
    } else toast('保存失败：' + e.message);
  }
}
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
    S.ws.rev = r.rev; S.ws.docVersion = r.docVersion; S.ws.doc = md; S.renderedDoc = md;
    if (!S.dirty) { $('docSource').value = md; setPreviewHtml(md); setDocStatus('saved', md); }
  } catch (_) { /* 冲突时下次刷新再同步 */ }
}

/* ---------------- map ---------------- */
function nodeColorByLayer(l) { return l; }
function renderMap() {
  if (!S.ws) return;
  const world = $('mapWorld'); clear(world);
  // 层参考环
  for (let l = 0; l < 9; l++) {
    const ring = ce('div', 'map-grid');
    const size = 260 + l * 90;
    ring.style.cssText = 'width:' + size + 'px;height:' + size + 'px;left:' + (-size / 2) + 'px;top:' + (-size / 2) + 'px;transform:translateZ(' + (l * 60) + 'px)';
    world.appendChild(ring);
  }
  const allNodes = S.ws.mindmap.nodes || [];
  const byId = {}; allNodes.forEach(n => { byId[n.id] = n; });
  const filterType = S.mapFilter || 'all';
  const filterStatus = S.mapStatusFilter || '';
  const visible = allNodes.filter(n => (filterType === 'all' || (n.type || 'keypoint') === filterType) && (!filterStatus || (n.status || 'pending') === filterStatus));
  const visIds = {}; visible.forEach(n => { visIds[n.id] = true; });
  // 图谱连线 + 关系标签：既画父子树边，也画 connect_nodes 产生的跨节点引用边。
  const edges = [];
  const edgeSeen = {};
  (S.ws.mindmap.edges || []).forEach(e => {
    if (!e || !e.to || !byId[e.to]) return;
    if (e.from && !byId[e.from]) return;
    const k = (e.from || '') + '→' + e.to;
    if (edgeSeen[k]) return;
    edgeSeen[k] = true; edges.push(e);
  });
  visible.forEach(n => {
    if (n.parentId && byId[n.parentId]) {
      const k = n.parentId + '→' + n.id;
      if (!edgeSeen[k]) { edgeSeen[k] = true; edges.push({ from: n.parentId, to: n.id, label: '' }); }
    }
  });
  edges.forEach(e => {
    if (!e.from || !visIds[e.from] || !visIds[e.to]) return;
    const a = byId[e.from], b = byId[e.to];
    const px = Number(a.x) || 0, py = Number(a.y) || 0, pz = (Number(a.layer) || 0) * 60 + (Number(a.z) || 0);
    const dx = (Number(b.x) || 0) - px, dy = (Number(b.y) || 0) - py;
    const len = Math.max(14, Math.hypot(dx, dy));
    const cross = b.parentId !== a.id;
    const edge = ce('div', 'map-edge' + (cross ? ' map-edge-cross' : ''));
    edge.style.width = len.toFixed(1) + 'px';
    edge.style.transform = 'translate3d(' + px + 'px,' + py + 'px,' + pz + 'px) rotateZ(' + (Math.atan2(dy, dx) * 180 / Math.PI).toFixed(2) + 'deg)';
    world.appendChild(edge);
    if (e.label) {
      const ld = ce('div', 'map-edge-label' + (cross ? ' cross' : ''), e.label);
      ld.style.transform = 'translate3d(' + ((px + dx / 2).toFixed(1)) + 'px,' + ((py + dy / 2).toFixed(1)) + 'px,' + pz + 'px) translate(-50%,-50%)';
      world.appendChild(ld);
    }
  });
  visible.forEach(n => {
    const lv = Number(n.layer) || 0;
    const t = nodeTypeMeta(n.type);
    const st = n.status || 'pending';
    const el = ce('div', 'map-node type-' + t.id + ' layer-' + lv + ' status-' + st + (S.selectedNode === n.id ? ' selected' : ''));
    el.dataset.node = n.id; el.dataset.type = t.id; el.dataset.status = st;
    el.title = t.label + ' · ' + statusLabel(st) + (n.prompt ? '\n' + n.prompt : '');
    el.style.transform = 'translate3d(' + (Number(n.x) || 0) + 'px,' + (Number(n.y) || 0) + 'px,' + (lv * 60 + (Number(n.z) || 0)) + 'px)';
    const head = ce('div', 'nd-head');
    head.appendChild(ce('span', 'nd-type-ico', t.icon));
    head.appendChild(ce('span', 'nd-title', n.title));
    if (st === 'running') head.appendChild(ce('span', 'nd-live', '●'));
    el.appendChild(head);
    el.appendChild(ce('div', 'nd-sub', n.id + ' · ' + t.label + ' · L' + lv + ' · ' + statusLabel(st)));
    const meta = ce('div', 'nd-meta');
    if (['agent', 'run', 'prompt'].includes(t.id) && (n.agentId || n.skill)) {
      const pa = (S.platformAgents || []).find(a => a.id === n.agentId);
      meta.appendChild(ce('span', 'nd-chip chip-agent', '✦ ' + (pa ? pa.name : (n.agentId ? n.agentId : n.skill))));
    }
    if (t.id === 'fetch' && n.url) meta.appendChild(ce('span', 'nd-chip chip-fetch', '↯ ' + hostOf(n.url)));
    if (t.id === 'tool' && n.tool) meta.appendChild(ce('span', 'nd-chip chip-tool', '⚒ ' + n.tool));
    if (n.tools && n.tools.length) meta.appendChild(ce('span', 'nd-chip chip-tool', '⚒ ' + (n.tools.includes('*') ? '全部工具' : n.tools.length + ' 工具')));
    if (n.context || (n.sources && n.sources.length)) meta.appendChild(ce('span', 'nd-chip chip-ctx', '▤ 上下文' + ((n.sources && n.sources.length) ? '·' + n.sources.length : '')));
    if (t.id === 'config' && n.config) meta.appendChild(ce('span', 'nd-chip chip-cfg', '⚙ ' + Object.keys(n.config).length + ' 项'));
    if (meta.childNodes.length) el.appendChild(meta);
    if (st === 'running') el.appendChild(ce('div', 'nd-echo live', '正在执行，等待回显…'));
    else if (n.output) el.appendChild(ce('div', 'nd-echo', snippet(n.output, 54)));
    else if (st === 'failed' && n.lastRunAt) el.appendChild(ce('div', 'nd-echo err', '执行失败，查看检查器输出'));
    else if (n.prompt) el.appendChild(ce('div', 'nd-echo muted', snippet(n.prompt, 42)));
    bindNodeDrag(el, n);
    world.appendChild(el);
  });
  applyMapTransform();
  if ($('mapSnapCount')) $('mapSnapCount').textContent = String(((S.ws.mapSnapshots || []).length));
  // 类型过滤图例（含数量）
  const leg = $('mapLayers'); clear(leg);
  const counts = {}; allNodes.forEach(n => { const k = n.type || 'keypoint'; counts[k] = (counts[k] || 0) + 1; });
  const mkChip = (id, label, active) => {
    const c = ce('button', 'map-filter-chip' + (active ? ' active' : ''), label);
    c.type = 'button';
    c.addEventListener('click', () => { S.mapFilter = id; renderMap(); });
    leg.appendChild(c);
  };
  mkChip('all', '全部 ' + allNodes.length, filterType === 'all');
  nodeTypes().forEach(t => { if (counts[t.id]) mkChip(t.id, t.icon + ' ' + t.label + ' ' + counts[t.id], filterType === t.id); });
  if (filterType !== 'all' || filterStatus) {
    const info = ce('span', 'map-filter-info', '显示 ' + visible.length + '/' + allNodes.length + ' 节点');
    leg.appendChild(info);
  }
  if (!(S.inspectorDirty && S.inspectorNode === S.selectedNode && S.inspectorNode)) renderInspector();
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
  // 节点卡片约 190×86，四周留出空间，并给画布底部提示条留出余量
  const boxW = (maxX - minX) + 230, boxH = (maxY - minY) + 100;
  const cx = (minX + maxX) / 2, cy = (minY + maxY) / 2;
  const z = Math.max(0.42, Math.min(0.92, Math.min((sw * 0.9) / boxW, (sh * 0.8) / boxH)));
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
    const changed = S.selectedNode !== n.id;
    S.selectedNode = n.id; if (changed) S.inspectorDirty = false;
    if (!moved) { renderMap(); return; }
    try {
      const r = await api('/api/projects/' + S.pid + '/nodes/' + n.id + '/patch', 'POST', { x: n.x, y: n.y });
      Object.assign(n, r.node); S.ws.rev = r.rev; S.ws.mindmapVersion = r.mindmapVersion;
      upsertNodeLine(n); renderMap();
    } catch (e) { toast('写回失败：' + e.message); }
  });
  el.addEventListener('dblclick', ev => { ev.stopPropagation(); resetMapView(); });
}
function resetMapView() { S.rotX = 0; S.rotY = 0; fitMapView(); $('mapRotate').value = 0; $('mapRotY').value = 0; applyMapTransform(); }

function availableToolRules() {
  const rules = [{ rule: '*', label: '全部工具（*，含外部 MCP 与委托）', title: '不限制，等同智能体白名单 *' }];
  BUILTIN_TOOLS.forEach(t => rules.push({ rule: t.name, label: t.label + ' · ' + t.name, title: t.desc }));
  (S.mcpServers || []).forEach(s => (s.tools || []).forEach(t => rules.push({ rule: s.id + '.' + t.name, label: s.name + ' / ' + t.name, title: t.description || '' })));
  return rules;
}

function fillToolOptions(serverSel, toolSel, currentTool, currentArgs) {
  const sid = serverSel.value;
  clear(toolSel);
  let opts = [];
  if (sid === 'builtin') opts = BUILTIN_TOOLS.map(t => ({ name: t.name, label: t.name + ' · ' + t.label }));
  else {
    const srv = (S.mcpServers || []).find(s => s.id === sid);
    opts = ((srv && srv.tools) || []).map(t => ({ name: t.name, label: t.name + (t.description ? ' · ' + snippet(t.description, 30) : '') }));
  }
  if (!opts.some(o => o.name === currentTool)) {
    if (currentTool) opts.unshift({ name: currentTool, label: currentTool + (sid !== 'builtin' ? '（未在服务器工具清单中）' : '') });
    else if (!opts.length) opts.push({ name: '', label: '（该服务器暂无已发现工具，请先探活/发现）' });
  }
  opts.forEach(o => { const el = ce('option', '', o.label); el.value = o.name; if (o.name === currentTool) el.selected = true; toolSel.appendChild(el); });
}

function renderInspector() {
  const box = $('nodeInspector'); clear(box);
  const n = (S.ws.mindmap.nodes || []).find(x => x.id === S.selectedNode);
  if (!n) {
    S.inspectorNode = ''; S.inspectorDirty = false;
    const d = ce('div', 'inspector-empty');
    d.appendChild(document.createTextNode('点击画布中的节点'));
    d.appendChild(ce('br'));
    d.appendChild(ce('span', '', '配置智能体 · 工具白名单 · 参考上下文 · 抓取源'));
    box.appendChild(d); return;
  }
  S.inspectorNode = n.id; S.inspectorDirty = false;
  const curType = n._draftType || n.type || 'keypoint';
  const meta = nodeTypeMeta(curType);
  const ih = ce('div', 'obs-side-title insp-head');
  ih.appendChild(ce('span', '', (meta.icon || '◆') + ' 节点检查器 · ' + n.id));
  ih.appendChild(ce('small', '', meta.label.toUpperCase ? meta.label : 'NODE'));
  box.appendChild(ih);
  if (meta.hint) box.appendChild(ce('div', 'insp-type-hint', meta.hint));
  const groups = S.ws.groups || [];
  let markDirty = () => { S.inspectorDirty = true; };
  const addField = (label, input, hint) => {
    const l = ce('label', 'insp-field');
    l.appendChild(ce('span', 'insp-label', label));
    l.appendChild(input);
    if (hint) l.appendChild(ce('div', 'insp-hint', hint));
    box.appendChild(l);
    input.addEventListener('input', markDirty);
    input.addEventListener('change', markDirty);
    return input;
  };
  const addSection = (title, sub) => {
    const s = ce('div', 'insp-section');
    s.appendChild(ce('div', 'insp-section-title', title + (sub ? ' · ' + sub : '')));
    box.appendChild(s); return s;
  };
  const title = ce('input', 'inp'); title.value = n.title || ''; addField('标题', title);
  const typeSel = ce('select', 'inp');
  nodeTypes().forEach(t => { const o = ce('option', '', t.icon + ' ' + t.label); o.value = t.id; if (t.id === curType) o.selected = true; typeSel.appendChild(o); });
  typeSel.addEventListener('change', () => { n._draftType = typeSel.value; S.inspectorDirty = false; renderInspector(); });
  addField('节点类型', typeSel);
  const status = ce('select', 'inp'); ['pending', 'running', 'waiting', 'done', 'blocked', 'failed'].forEach(s => { const o = ce('option', '', statusLabel(s) + ' · ' + s); o.value = s; if (s === (n.status || 'pending')) o.selected = true; status.appendChild(o); }); addField('状态', status);
  const layer = ce('select', 'inp'); (S.ws.mindmap.layers || []).forEach(l => { const o = ce('option', '', l.index + ' · ' + l.name); o.value = l.index; if (l.index === n.layer) o.selected = true; layer.appendChild(o); }); addField('所属层', layer);
  const zRow = ce('div', 'insp-row2');
  const fp = ce('input', 'inp'); fp.type = 'number'; fp.value = n.z || 0;
  const gsel = ce('select', 'inp'); const g0 = ce('option', '', '（不绑定群）'); g0.value = ''; gsel.appendChild(g0); groups.forEach(g => { const o = ce('option', '', g.name + ' · ' + g.boundNodes.length + ' 节点'); o.value = g.id; if (g.id === n.groupId) o.selected = true; gsel.appendChild(o); });
  const zWrap = ce('label', 'insp-field'); zWrap.appendChild(ce('span', 'insp-label', 'Z 附加层高')); zWrap.appendChild(fp); zRow.appendChild(zWrap);
  const gWrap = ce('label', 'insp-field'); gWrap.appendChild(ce('span', 'insp-label', '绑定群')); gWrap.appendChild(gsel); zRow.appendChild(gWrap);
  box.appendChild(zRow); fp.addEventListener('input', markDirty); gsel.addEventListener('change', markDirty);

  // ---- 智能体 / 运行 / 提示词：绑定平台智能体 + 工具白名单 + 技能 ----
  let agentSel = null, runtime = null, skill = null, toolsBox = null, toolCustom = null;
  if (['agent', 'run', 'prompt'].includes(curType)) {
    addSection('智能体与工具', 'EXECUTE');
    agentSel = ce('select', 'inp');
    const none = ce('option', '', S.platformAgents.length ? '（未绑定 · 运行将回退为本地模拟）' : '（暂无平台智能体，请到智能体工作台创建）'); none.value = ''; agentSel.appendChild(none);
    (S.platformAgents || []).forEach(a => { const p = (S.platformAgents || []).find(x => x.id === a.providerId); const o = ce('option', '', a.name + ' · ' + a.id + ((a.allowedTools && a.allowedTools.length) ? ' · 工具 ' + a.allowedTools.join(',') : '')); o.value = a.id; if (a.id === n.agentId) o.selected = true; agentSel.appendChild(o); });
    addField('指定智能体', agentSel, '智能体在「智能体工作台」配置模型与系统提示词；这里把节点绑定到它执行。');
    const row2 = ce('div', 'insp-row2');
    runtime = ce('input', 'inp'); runtime.value = n.runtime || ''; runtime.placeholder = 'local / gateway';
    skill = ce('input', 'inp'); skill.value = n.skill || ''; skill.placeholder = 'planner / writer…';
    const rw = ce('label', 'insp-field'); rw.appendChild(ce('span', 'insp-label', '运行环境')); rw.appendChild(runtime); row2.appendChild(rw);
    const sw = ce('label', 'insp-field'); sw.appendChild(ce('span', 'insp-label', '技能 / 角色匹配')); sw.appendChild(skill); row2.appendChild(sw);
    box.appendChild(row2); runtime.addEventListener('input', markDirty); skill.addEventListener('input', markDirty);

    const toolsField = ce('div', 'insp-field');
    toolsField.appendChild(ce('span', 'insp-label', '节点可用工具（覆盖智能体白名单；不勾选=沿用智能体配置）'));
    toolsBox = ce('div', 'tool-picker');
    const selectedTools = Array.isArray(n.tools) ? n.tools : [];
    const rules = availableToolRules();
    const listed = new Set(rules.map(r => r.rule));
    rules.forEach(r => {
      const lab = ce('label', 'tool-opt'); lab.title = r.title || '';
      const cb = ce('input'); cb.type = 'checkbox'; cb.value = r.rule; cb.checked = selectedTools.includes(r.rule);
      cb.addEventListener('change', () => {
        markDirty();
        if (r.rule === '*' && cb.checked) toolsBox.querySelectorAll('input[type=checkbox]').forEach(x => { if (x !== cb) x.checked = false; });
        else if (cb.checked) { const star = toolsBox.querySelector('input[value="*"]'); if (star) star.checked = false; }
      });
      lab.appendChild(cb); lab.appendChild(ce('span', '', r.label));
      toolsBox.appendChild(lab);
    });
    const customTools = selectedTools.filter(x => !listed.has(x));
    toolCustom = ce('input', 'inp'); toolCustom.value = customTools.join(', '); toolCustom.placeholder = '自定义规则，逗号分隔，如 serverID.toolName';
    toolCustom.addEventListener('input', markDirty);
    toolsField.appendChild(toolsBox); toolsField.appendChild(toolCustom);
    toolsField.appendChild(ce('div', 'insp-hint', '内置工具 tm.* 在节点运行时可直接读取项目文档/节点/网页；外部工具格式为“服务器ID.工具名”。'));
    box.appendChild(toolsField);
  }

  // ---- 参考上下文与引用来源（所有类型可用，context/fetch/agent 最常用） ----
  addSection('参考上下文', 'CONTEXT');
  const ctx = ce('textarea'); ctx.value = n.context || ''; ctx.placeholder = '给智能体的背景资料、约束、参考片段…'; addField('上下文内容', ctx);
  const sources = ce('textarea'); sources.value = (n.sources || []).join('\n'); sources.placeholder = '每行一个：节点 ID（如 n2）、doc、或 https://…'; addField('引用来源', sources, '节点 ID 会带上该节点的任务与输出；doc 带上项目文档；URL 会在运行时抓取正文。');
  const refSel = ce('select', 'inp');
  const r0 = ce('option', '', '＋ 从导图节点引用…'); r0.value = ''; refSel.appendChild(r0);
  (S.ws.mindmap.nodes || []).forEach(x => { if (x.id === n.id) return; const o = ce('option', '', x.id + ' · ' + x.title + '（' + nodeTypeMeta(x.type).label + '）'); o.value = x.id; refSel.appendChild(o); });
  refSel.addEventListener('change', () => {
    if (!refSel.value) return;
    const cur = sources.value.trim(); const lines = cur ? cur.split(/\n/) : [];
    if (!lines.includes(refSel.value)) lines.push(refSel.value);
    sources.value = lines.join('\n'); refSel.value = ''; markDirty();
  });
  box.appendChild(refSel);

  // ---- 类型专属字段 ----
  let url = null, fetchMode = null, serverSel = null, toolSel = null, toolArgs = null, configText = null, optionsText = null, sysId = null;
  if (curType === 'fetch' || n.url) {
    addSection('抓取源', 'FETCH');
    url = ce('input', 'inp'); url.value = n.url || ''; url.placeholder = 'https://example.com/article'; addField('URL', url, '运行节点即抓取正文（HTML 自动清洗为纯文本，限制 1MiB）。');
    fetchMode = ce('select', 'inp'); [['text', 'text · 清洗 HTML 为正文'], ['raw', 'raw · 保留原始响应']].forEach(([v, l]) => { const o = ce('option', '', l); o.value = v; if (v === (n.fetchMode || 'text')) o.selected = true; fetchMode.appendChild(o); }); addField('抓取模式', fetchMode);
  }
  if (curType === 'tool') {
    addSection('工具调用', 'TOOL');
    serverSel = ce('select', 'inp');
    const ob = ce('option', '', '内置工具（builtin / tm.*）'); ob.value = 'builtin'; serverSel.appendChild(ob);
    (S.mcpServers || []).forEach(s => { const o = ce('option', '', s.name + ' · ' + s.id + ' [' + s.status + ']'); o.value = s.id; serverSel.appendChild(o); });
    const curSid = n.serverId || (String(n.tool || '').startsWith('tm.') ? 'builtin' : 'builtin');
    if (![...serverSel.options].some(o => o.value === curSid) && curSid) { const o = ce('option', '', curSid + '（已不在服务器列表）'); o.value = curSid; serverSel.appendChild(o); }
    serverSel.value = curSid;
    toolSel = ce('select', 'inp');
    fillToolOptions(serverSel, toolSel, n.tool || '', n.args || {});
    toolArgs = ce('textarea'); toolArgs.value = JSON.stringify(n.args || {}, null, 2);
    serverSel.addEventListener('change', () => { markDirty(); fillToolOptions(serverSel, toolSel, '', {}); });
    addField('工具来源', serverSel, '内置工具无需联网；外部 MCP 工具需先在智能体工作台保存服务器并发现工具。');
    addField('调用的工具', toolSel);
    addField('参数 JSON', toolArgs, '传给工具的 arguments 对象，例如 {"limit": 2000}。');
  }
  if (curType === 'config' || (n.config && Object.keys(n.config || {}).length)) {
    addSection('配置项', 'CONFIG');
    configText = ce('textarea');
    configText.value = Object.entries(n.config || {}).map(([k, v]) => k + '=' + v).join('\n');
    configText.placeholder = 'key=value，每行一项，如\nmodel=gpt-4o-mini\nmaxRounds=6';
    addField('键值配置', configText, '配置节点作为编排说明/参数清单保存，可被引用为参考上下文。');
  }
  if (curType === 'choice') {
    addSection('人工决策', 'CHOICE');
    optionsText = ce('textarea'); optionsText.value = (n.options || []).join('\n'); optionsText.placeholder = '每行一个候选项';
    addField('候选项', optionsText);
    const sel = ce('select', 'inp'); const d = ce('option', '', '未选择'); d.value = ''; sel.appendChild(d); (n.options || []).forEach(op => { const o = ce('option', '', op); o.value = op; if (op === n.selected) o.selected = true; sel.appendChild(o); }); addField('当前选择', sel);
    sel.addEventListener('change', async () => { try { const r = await api('/api/projects/' + S.pid + '/nodes/' + n.id + '/patch', 'POST', { selected: sel.value }); Object.assign(n, r.node); S.ws.rev = r.rev; await upsertNodeLine(n); renderMap(); renderDoc(); toast('人工选择已保存'); } catch (e) { toast(e.message); } });
  }
  if (curType === 'system' || n.systemId) {
    sysId = ce('input', 'inp'); sysId.value = n.systemId || ''; sysId.disabled = true; addField('systemId', sysId);
  }

  const prompt = ce('textarea'); prompt.value = n.prompt || ''; prompt.placeholder = '任务提示词 / 约束 / 交付物说明'; addField('提示词 / 任务', prompt);
  const output = ce('textarea'); output.value = n.output || ''; output.placeholder = '运行结果或人工填写的输出'; output.style.minHeight = '96px'; addField('输出 / 回显内容', output);
  if (n.lastRunAt) box.appendChild(ce('div', 'muted small', '最近运行：' + n.lastRunAt + (n.lastRunId ? ' · ' + n.lastRunId : '')));

  function collect() {
    const body = { title: title.value, type: curType, status: status.value, layer: Number(layer.value), z: Number(fp.value) || 0, groupId: gsel.value, prompt: prompt.value, output: output.value, context: ctx.value, sources: sources.value.split(/\n/).map(x => x.trim()).filter(Boolean) };
    if (agentSel) {
      body.agentId = agentSel.value; body.runtime = runtime.value.trim(); body.skill = skill.value.trim();
      let tools = Array.from(toolsBox.querySelectorAll('input[type=checkbox]:checked')).map(x => x.value);
      if (toolCustom.value.trim()) tools = tools.concat(toolCustom.value.split(/[,\n]/).map(x => x.trim()).filter(Boolean));
      body.tools = Array.from(new Set(tools));
    }
    if (url) { body.url = url.value.trim(); body.fetchMode = fetchMode.value; }
    if (serverSel) {
      let args = {}; const raw = toolArgs.value.trim();
      if (raw) { try { args = JSON.parse(raw); } catch (e) { throw new Error('工具参数不是合法 JSON：' + e.message); } if (!args || typeof args !== 'object' || Array.isArray(args)) throw new Error('工具参数必须是 JSON 对象'); }
      body.serverId = serverSel.value === 'builtin' ? 'builtin' : serverSel.value; body.tool = toolSel ? toolSel.value : ''; body.args = args;
    }
    if (configText) { const cfg = {}; configText.value.split(/\n/).forEach(ln => { const i = ln.indexOf('='); if (i > 0) cfg[ln.slice(0, i).trim()] = ln.slice(i + 1).trim(); }); body.config = cfg; }
    if (optionsText) body.options = optionsText.value.split(/\n/).map(x => x.trim()).filter(Boolean);
    if (sysId) body.systemId = sysId.value;
    return body;
  }
  async function saveNode(showToast) {
    const body = collect();
    const r = await api('/api/projects/' + S.pid + '/nodes/' + n.id + '/patch', 'POST', body);
    delete n._draftType; Object.assign(n, r.node); S.ws.rev = r.rev; S.ws.mindmapVersion = r.mindmapVersion;
    S.inspectorDirty = false;
    await upsertNodeLine(n); renderMap(); renderDoc();
    if (showToast) toast('节点已保存并写回文档');
    return r;
  }
  const row = ce('div', 'row insp-actions');
  const save = ce('button', 'btn btn-primary btn-sm', '保存节点');
  save.addEventListener('click', async () => { try { await saveNode(true); } catch (e) { toast('保存失败：' + e.message); } });
  const runLabels = { agent: '▶ 运行智能体', run: '▶ 运行任务', prompt: '▶ 运行节点', fetch: '↯ 抓取正文', tool: '⚒ 调用工具', context: '▤ 构建上下文' };
  const runLabel = runLabels[curType] || '▶ 运行节点';
  const run = ce('button', 'btn btn-sm', runLabel);
  if (n.status === 'running') { run.disabled = true; run.textContent = '⏳ 运行中…'; }
  run.addEventListener('click', async () => {
    try {
      await saveNode(false);
      run.disabled = true; run.textContent = '⏳ 运行中…';
      toast('正在执行「' + n.title + '」…');
      const r = await api('/api/projects/' + S.pid + '/nodes/' + n.id + '/run', 'POST', {});
      const rec = r.run || {};
      if (r.ok) toast(r.echoed ? '执行完成，结果已回显到节点' : (r.simulated ? '本地模拟记录（未绑定真实模型/智能体）' : '执行完成'));
      else toast('执行失败：' + (r.error || rec.error || '未知错误'));
      S.inspectorDirty = false; S.selectedNode = n.id;
      await reloadNow();
    } catch (e) { toast('运行失败：' + e.message); run.disabled = false; run.textContent = runLabel; }
  });
  row.appendChild(save); row.appendChild(run); box.appendChild(row);
  if (n.groupId && n.groupId === S.selectedGroup) box.appendChild(ce('div', 'muted small', '已绑定当前群'));
}

/* ---------------- timeline ---------------- */
function tlEvents() { return ((S.ws.timeline || {}).events || []).slice().sort((a, b) => a.order - b.order); }
const TL_KIND_LABEL = { milestone: '里程碑', run: '运行', message: '消息', heartbeat: '心跳', 'agent-echo': '智能体回显', fetch: '抓取', tool: '工具', context: '上下文', optimize: '导图优化', rollback: '快照回滚', 'org-plan': '组织规划', 'org-cycle': '协作周期', 'org-task': '协作任务', 'org-human': '人类协同', 'org-sync': '组织同步', 'org-replan': 'CEO 复盘' };
function timelineKindLabel(k) { return TL_KIND_LABEL[k] || k; }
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
    meta.appendChild(msLabel); meta.appendChild(at); meta.appendChild(ce('span', '', timelineKindLabel(ev.kind) + (ev.nodeId ? ' · ' + ev.nodeId : '') + ' · #' + ev.order));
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
async function loadMapMeta() {
  try {
    const [nt, ag, srv] = await Promise.all([api('/api/node-types'), api('/api/agents'), api('/api/mcp/servers')]);
    S.nodeTypes = nt.types || NODE_TYPES_FALLBACK;
    S.platformAgents = ag.agents || [];
    S.mcpServers = srv.servers || [];
  } catch (_) { S.nodeTypes = S.nodeTypes.length ? S.nodeTypes : NODE_TYPES_FALLBACK; }
  const sel = $('newNodeType');
  if (sel) {
    const cur = sel.value;
    clear(sel);
    nodeTypes().forEach(t => { const o = ce('option', '', t.icon + ' ' + t.label); o.value = t.id; if (t.id === cur) o.selected = true; sel.appendChild(o); });
    if (!cur) sel.value = 'keypoint';
  }
}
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
  setEditorMode(S.editorMode, true);
  $('docModes').addEventListener('click', e => { const b = e.target.closest('button'); if (!b) return; setEditorMode(b.dataset.mode); });
  // 工具栏按下时不移走焦点，保住编辑区里的选区
  $('richTool').addEventListener('mousedown', e => { if (e.target.closest('button')) e.preventDefault(); });
  $('richTool').addEventListener('click', e => { const b = e.target.closest('button'); if (!b) return; applyToolbarCommand(b); });
  $('docSource').addEventListener('input', () => {
    if (S.isComposing) return;
    const md = $('docSource').value;
    setPreviewHtml(md); S.renderedDoc = md;
    scheduleDocSave(md);
  });
  $('docSource').addEventListener('compositionstart', () => { S.isComposing = true; });
  $('docSource').addEventListener('compositionend', () => {
    S.isComposing = false;
    const md = $('docSource').value; setPreviewHtml(md); S.renderedDoc = md; scheduleDocSave(md); renderDocSide();
  });
  $('docSource').addEventListener('keydown', sourceKeydown);
  $('docPreview').addEventListener('input', () => { if (S.editorMode === 'edit' && !S.isComposing) syncFromPreview(); });
  $('docPreview').addEventListener('compositionstart', () => { S.isComposing = true; });
  $('docPreview').addEventListener('compositionend', () => { S.isComposing = false; if (S.editorMode === 'edit') syncFromPreview(); });
  $('docPreview').addEventListener('keydown', previewKeydown);
  $('docPreview').addEventListener('paste', e => {
    if (S.editorMode !== 'edit') return;
    const text = (e.clipboardData || window.clipboardData).getData('text/plain');
    if (!text) return;
    e.preventDefault();
    insertPlainTextInPreview(text);
  });
  $('docPreview').addEventListener('click', e => {
    const a = e.target.closest('a.ext-link');
    if (a) {
      if (S.editorMode === 'read') return;
      e.preventDefault();
      if (e.ctrlKey || e.metaKey) window.open(a.href, '_blank', 'noopener');
      return;
    }
    const w = e.target.closest('.wikilink');
    if (!w) return;
    if (S.editorMode === 'edit' && !(e.ctrlKey || e.metaKey)) return; // 编辑时普通点击只放光标，Ctrl+点击才跳转
    e.preventDefault();
    S.selectedNode = w.dataset.node; setView('map'); toast('已定位节点 ' + w.dataset.node);
  });
  $('btnDocSave').addEventListener('click', () => { if (S.editorMode === 'edit' && !S.isComposing) syncFromPreview(); saveDoc(true); });
  $('docSearch').addEventListener('input', () => {
    const q = $('docSearch').value.trim(); const box = $('docSearchResults'); clear(box); if (!q) return;
    const md = $('docSource').value || ''; const ql = q.toLowerCase(); let count = 0;
    md.split('\n').forEach((ln, i) => {
      const idx = ln.toLowerCase().indexOf(ql); if (idx < 0) return;
      count++;
      const it = ce('div', 'list-item', 'L' + (i + 1) + ' · ' + (ln.trim().slice(0, 78) || '(空行)'));
      it.title = '点击跳到源码并选中匹配内容'; it.style.cursor = 'pointer';
      it.addEventListener('click', () => jumpToSourceLine(i, { col: idx, selectLen: q.length }));
      box.appendChild(it);
    });
    if (!count) box.appendChild(ce('div', 'muted small', '没有匹配内容'));
  });
  document.addEventListener('selectionchange', () => { if (S.view === 'doc') updateToolbarState(); });
  document.addEventListener('keydown', e => {
    if ((e.ctrlKey || e.metaKey) && !e.altKey && (e.key === 's' || e.key === 'S') && S.view === 'doc') {
      e.preventDefault();
      if (S.editorMode === 'edit' && !S.isComposing) syncFromPreview();
      saveDoc(true);
    }
  });
  window.addEventListener('beforeunload', e => { if (S.dirty) { e.preventDefault(); e.returnValue = ''; } });
  $('btnDocxExport').addEventListener('click', async () => { const res = await api('/api/projects/' + S.pid + '/docx/export', 'POST', null, new Uint8Array(0)); const blob = await res.blob(); const a = ce('a'); a.href = URL.createObjectURL(blob); a.download = (S.ws.name || 'doc') + '.docx'; a.click(); toast('已导出最小 .docx（仅段落/标题样式）'); });
  $('fileDocx').addEventListener('change', async e => { const f = e.target.files[0]; if (!f) return; const buf = await f.arrayBuffer(); try { const r = await api('/api/projects/' + S.pid + '/docx/import', 'POST', null, buf); await silentReload(); toast('已导入 Word 文本'); } catch (err) { toast('Word 导入失败：' + err.message); } });
  $('fileAttach').addEventListener('change', async e => {
    const f = e.target.files[0]; if (!f) return;
    if (f.size > 512 * 1024) { toast('附件过大（演示界面限制 512KB 内联）'); e.target.value = ''; return; }
    const rd = new FileReader();
    rd.onload = () => {
      const md = $('docSource').value.replace(/\s*$/, '\n\n[附件:' + f.name + '](' + rd.result + ')\n');
      $('docSource').value = md; setPreviewHtml(md); S.renderedDoc = md; scheduleDocSave(md);
      e.target.value = ''; toast('已插入附件引用');
    };
    rd.readAsDataURL(f);
  });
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
  $('mapStatusFilter').addEventListener('change', e => { S.mapStatusFilter = e.target.value; renderMap(); });
  $('btnAddNode').addEventListener('click', async () => {
    if (!S.ws) return;
    const type = $('newNodeType').value || 'keypoint';
    const meta = nodeTypeMeta(type);
    const title = prompt('新节点标题（' + meta.icon + ' ' + meta.label + '）', '新' + meta.label);
    if (title === null) return;
    const nodes = S.ws.mindmap.nodes || [];
    const parent = nodes.find(x => x.id === S.selectedNode) || nodes.find(x => x.id === 'n1') || nodes[0];
    const layer = parent ? Math.min(8, (Number(parent.layer) || 0) + 1) : 0;
    const body = { type, title: title.trim() || ('新' + meta.label), parentId: parent ? parent.id : '', layer, x: parent ? (Number(parent.x) || 0) + 240 : 0, y: parent ? (Number(parent.y) || 0) + 110 : 0 };
    try {
      const r = await api('/api/projects/' + S.pid + '/nodes', 'POST', body);
      S.selectedNode = r.node.id; S.inspectorDirty = false; S.mapFilter = 'all'; S.mapStatusFilter = ''; $('mapStatusFilter').value = '';
      await reloadNow();
      await upsertNodeLine(r.node); renderDoc();
      fitMapView(); renderMap();
      toast('已新增' + meta.label + '节点 ' + r.node.id + '，可在右侧配置');
    } catch (e) { toast('新增节点失败：' + e.message); }
  });
  // v0.5.0 导图测试 / 自动优化 / 快照回滚
  if ($('btnMapTest')) $('btnMapTest').addEventListener('click', showMapTest);
  if ($('btnMapOptimize')) $('btnMapOptimize').addEventListener('click', showMapOptimize);
  if ($('btnMapSnapshots')) $('btnMapSnapshots').addEventListener('click', showSnapshots);
  if ($('btnMapDrawerClose')) $('btnMapDrawerClose').addEventListener('click', closeMapDrawer);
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

/* ============ v0.5.0 导图测试 / 智能体自动优化 / 快照回滚 ============ */
const MAP_OPT_DEFAULT_INSTRUCTION = '修复测试报告中的错误与警告，结合项目定位优化节点类型、提示词与参考上下文，补全引用来源、智能体/工具绑定，并调整坐标避免节点重叠；完成后运行导图测试自检，如仍有无法修复的错误则回滚。';

function openMapDrawer(mode, title) {
  S.mapDrawerMode = mode;
  const dr = $('mapDrawer'); if (!dr) return;
  dr.classList.remove('hidden');
  $('mapDrawerTitle').textContent = title;
  $('mapDrawerSub').textContent = '';
  clear($('mapDrawerBody'));
}
function closeMapDrawer() {
  S.mapDrawerMode = '';
  if ($('mapDrawer')) $('mapDrawer').classList.add('hidden');
}
function mapScoreTone(rep) {
  if (!rep) return 'ok';
  if (!rep.ok) return 'bad';
  return rep.warnings > 0 ? 'warn' : 'ok';
}
function fmtStamp(at) { return String(at || '').replace('T', ' ').slice(0, 19); }

async function showMapTest() {
  if (!S.ws) return;
  openMapDrawer('test', '导图测试');
  $('mapDrawerSub').textContent = '结构 · 父子环 · 层级/布局 · 智能体与模型绑定 · 工具白名单 · 抓取 URL · 引用来源';
  const body = $('mapDrawerBody');
  body.appendChild(ce('div', 'opt-loading', '正在检查导图…'));
  try {
    const r = await api('/api/projects/' + S.pid + '/map/test', 'POST', {});
    S.mapLastReport = r.report || null;
    if (S.mapDrawerMode === 'test') renderMapTestReport(r.report);
  } catch (e) {
    if (S.mapDrawerMode === 'test') { clear(body); body.appendChild(ce('div', 'opt-error-box', '测试失败：' + e.message)); }
  }
}
function renderMapTestReport(rep) {
  if (!rep) return;
  const body = $('mapDrawerBody'); clear(body);
  const tone = mapScoreTone(rep);
  const head = ce('div', 'opt-result-head ' + tone);
  const ring = ce('div', 'map-score-ring ' + tone);
  ring.appendChild(ce('b', '', String(rep.score)));
  ring.appendChild(ce('small', '', '/100'));
  head.appendChild(ring);
  const htxt = ce('div', 'opt-result-txt');
  const verdict = rep.ok ? (rep.warnings > 0 ? '测试通过 · 有警告' : '测试通过') : '测试未通过';
  htxt.appendChild(ce('div', 'opt-result-title', verdict));
  htxt.appendChild(ce('div', 'opt-result-line', (rep.nodes || 0) + ' 节点 · ' + (rep.edges || 0) + ' 连线 · ' + (rep.errors || 0) + ' 错误 · ' + (rep.warnings || 0) + ' 警告'));
  htxt.appendChild(ce('div', 'opt-result-sub', fmtStamp(rep.testedAt)));
  head.appendChild(htxt); body.appendChild(head);
  const acts = ce('div', 'opt-actions');
  const b1 = ce('button', 'btn btn-sm', '↻ 重新测试'); b1.addEventListener('click', showMapTest);
  const b2 = ce('button', 'btn btn-sm btn-primary', '✨ 自动优化'); b2.addEventListener('click', showMapOptimize);
  acts.appendChild(b1); acts.appendChild(b2); body.appendChild(acts);
  const issues = rep.issues || [];
  if (!issues.length) { body.appendChild(ce('div', 'opt-empty', '没有发现问题，导图结构与绑定都很干净。')); return; }
  const title = ce('div', 'drawer-section-title', '问题清单（' + issues.length + '）');
  body.appendChild(title);
  const SEV = { error: ['错误', 'bad'], warning: ['警告', 'warn'], info: ['提示', 'info'] };
  issues.forEach(it => {
    const meta = SEV[it.severity] || [it.severity || '提示', 'info'];
    const row = ce('div', 'map-issue ' + meta[1]);
    const top = ce('div', 'map-issue-top');
    top.appendChild(ce('span', 'issue-sev ' + meta[1], meta[0]));
    if (it.nodeId) {
      const nj = ce('button', 'issue-node', '#' + it.nodeId);
      nj.type = 'button'; nj.title = '点击选中该节点';
      nj.addEventListener('click', () => {
        if (!(S.ws.mindmap.nodes || []).some(n => n.id === it.nodeId)) return;
        S.selectedNode = it.nodeId; S.inspectorDirty = false; renderMap(); renderInspector(); toast('已选中节点 ' + it.nodeId);
      });
      top.appendChild(nj);
    }
    top.appendChild(ce('code', 'issue-code', it.code || ''));
    row.appendChild(top);
    row.appendChild(ce('div', 'map-issue-msg', it.message || ''));
    body.appendChild(row);
  });
}

function showMapOptimize() {
  if (!S.ws) return;
  if (S.mapOptimizing) { toast('自动优化正在进行中，请等待完成'); return; }
  openMapDrawer('optimize', '智能体自动优化');
  $('mapDrawerSub').textContent = '优化前测试 → 自动快照 → 智能体改图 → 自检 → 失败回滚';
  const body = $('mapDrawerBody');
  body.appendChild(ce('div', 'opt-loading', '加载平台智能体…'));
  loadMapMeta().then(() => { if (S.mapDrawerMode === 'optimize') renderOptimizeForm(); });
}
function renderOptimizeForm() {
  if (S.mapDrawerMode !== 'optimize') return;
  const body = $('mapDrawerBody'); clear(body);
  const agents = S.platformAgents || [];
  if (!agents.length) {
    const empty = ce('div', 'opt-empty');
    empty.appendChild(ce('div', 'opt-empty-t', '平台还没有可用的智能体'));
    empty.appendChild(ce('div', 'opt-empty-sub', '自动优化由真实模型驱动：需要先在智能体工作台配置模型 API Key 并创建智能体；不会用模拟结果冒充。'));
    const go = ce('a', 'btn btn-sm btn-primary', '去智能体工作台配置 →'); go.href = '/agent.html'; go.target = '_blank'; go.rel = 'noopener';
    empty.appendChild(go);
    const refresh = ce('button', 'btn btn-sm', '刷新智能体列表');
    refresh.addEventListener('click', () => { loadMapMeta().then(renderOptimizeForm); });
    empty.appendChild(refresh);
    body.appendChild(empty);
    body.appendChild(ce('div', 'snap-note', '也可以在命令行执行：tarsmind optimize --project ' + S.pid + ' --agent <id>'));
    return;
  }
  let selected = S.optAgentId && agents.some(a => a.id === S.optAgentId) ? S.optAgentId : ((agents.find(a => a.providerId) || agents[0]).id);
  const f1 = ce('label', 'opt-field');
  f1.appendChild(ce('span', 'opt-label', '优化智能体'));
  const sel = ce('select', 'inp'); sel.id = 'optAgentSel';
  agents.forEach(a => { const o = ce('option', '', a.name + ' · ' + (a.role || 'agent') + ' · ' + (a.providerId ? '已绑定模型' : '未配置模型')); o.value = a.id; if (a.id === selected) o.selected = true; sel.appendChild(o); });
  sel.addEventListener('change', () => { S.optAgentId = sel.value; });
  f1.appendChild(sel); body.appendChild(f1);
  const f2 = ce('label', 'opt-field');
  f2.appendChild(ce('span', 'opt-label', '优化要求（可选）'));
  const ta = ce('textarea', 'inp'); ta.id = 'optInstruction'; ta.value = MAP_OPT_DEFAULT_INSTRUCTION; ta.rows = 5; ta.style.minHeight = '104px';
  f2.appendChild(ta); body.appendChild(f2);
  const chk = ce('label', 'opt-check');
  const cb = ce('input'); cb.type = 'checkbox'; cb.id = 'optAutoRollback'; cb.checked = true;
  chk.appendChild(cb); chk.appendChild(ce('span', '', '优化后测试不通过时自动回滚到优化前快照'));
  body.appendChild(chk);
  const note = ce('div', 'snap-note', '流程：① 优化前测试并创建「自动优化前备份」快照；② 智能体通过 tm.map_test / tm.map_apply 等工具修改导图，每次改图前自动快照并完整校验；③ 优化后自动测试，若仍有错误则回滚到优化前快照；④ 时间轴与群消息记录结果。');
  body.appendChild(note);
  const btn = ce('button', 'btn btn-primary opt-run-btn', '✨ 开始自动优化'); btn.id = 'btnRunOptimize';
  btn.addEventListener('click', runMapOptimize);
  body.appendChild(btn);
  if (S.mapLastOptimize) {
    const last = ce('div', 'snap-note');
    last.textContent = '上次结果：' + (S.mapLastOptimize.summary || (S.mapLastOptimize.ok ? '成功' : '未通过'));
    body.appendChild(last);
  }
}
async function runMapOptimize() {
  if (S.mapOptimizing) return;
  const agentId = $('optAgentSel') ? $('optAgentSel').value : '';
  if (!agentId) { toast('请选择优化智能体'); return; }
  S.optAgentId = agentId;
  const instruction = $('optInstruction') ? $('optInstruction').value.trim() : '';
  const autoRollback = $('optAutoRollback') ? $('optAutoRollback').checked : true;
  S.mapOptimizing = true;
  const body = $('mapDrawerBody'); clear(body);
  const run = ce('div', 'opt-running');
  run.appendChild(ce('div', 'opt-spinner'));
  run.appendChild(ce('div', 'opt-running-t', '智能体正在分析并优化导图…'));
  run.appendChild(ce('div', 'opt-running-sub', '每次改图都会自动生成快照并校验；完成后自动测试，不通过将回滚。你可以先在画布上看到实时变更。'));
  body.appendChild(run);
  if ($('btnMapOptimize')) $('btnMapOptimize').disabled = true;
  try {
    const r = await api('/api/projects/' + S.pid + '/map/optimize', 'POST', { agentId, instruction, autoRollback });
    const res = r.result || {};
    S.mapLastOptimize = res; S.mapLastReport = res.final || res.after || null;
    S.mapOptimizing = false; if ($('btnMapOptimize')) $('btnMapOptimize').disabled = false;
    await reloadNow();
    const nodes = (S.ws && S.ws.mindmap && S.ws.mindmap.nodes) || [];
    if (S.selectedNode && !nodes.some(n => n.id === S.selectedNode)) S.selectedNode = '';
    fitMapView(); applyMapTransform(); renderMap();
    if (S.mapDrawerMode === 'optimize') {
      $('mapDrawerTitle').textContent = '自动优化结果';
      const dur = res.durationMs || 0;
      $('mapDrawerSub').textContent = (res.agentName || '智能体') + ' · ' + (dur < 1000 ? dur + 'ms' : (dur / 1000).toFixed(1) + 's');
      renderOptimizeResult(res);
    }
    toast(res.summary || (res.ok ? '自动优化完成' : '自动优化未通过'));
  } catch (e) {
    S.mapOptimizing = false; if ($('btnMapOptimize')) $('btnMapOptimize').disabled = false;
    if (S.mapDrawerMode === 'optimize') {
      clear(body);
      body.appendChild(ce('div', 'opt-error-box', '自动优化请求失败：' + e.message));
      const back = ce('button', 'btn btn-sm', '返回优化配置'); back.addEventListener('click', showMapOptimize); body.appendChild(back);
    }
    toast('自动优化失败：' + e.message);
  }
}
function renderOptimizeResult(res) {
  const body = $('mapDrawerBody'); clear(body);
  const finalRep = res.final || res.after || null;
  const state = res.rolledBack ? 'warn' : (res.ok ? 'ok' : 'bad');
  const title = res.rolledBack ? '测试未通过 · 已自动回滚' : (res.ok ? (res.changed ? '自动优化完成' : '分析完成 · 无变更') : '优化未通过');
  const ico = res.rolledBack ? '↩' : (res.ok ? '✓' : '✕');
  const head = ce('div', 'opt-result-head ' + state);
  head.appendChild(ce('div', 'opt-result-ico ' + state, ico));
  const htxt = ce('div', 'opt-result-txt');
  htxt.appendChild(ce('div', 'opt-result-title', title));
  htxt.appendChild(ce('div', 'opt-result-line', res.summary || ''));
  head.appendChild(htxt); body.appendChild(head);
  if (res.error) body.appendChild(ce('div', 'opt-error-box', res.error));
  if (res.before || res.after || res.final) {
    const strip = ce('div', 'opt-scores');
    const addScore = (label, rep, tone) => {
      if (!rep) return;
      const box = ce('div', 'opt-score ' + tone);
      box.appendChild(ce('span', 'opt-score-lbl', label));
      const val = ce('div', 'opt-score-val'); val.appendChild(ce('b', '', String(rep.score))); val.appendChild(ce('small', '', '/100')); box.appendChild(val);
      box.appendChild(ce('span', 'opt-score-sub', (rep.errors || 0) + ' 错 · ' + (rep.warnings || 0) + ' 警'));
      strip.appendChild(box);
    };
    if (res.before) addScore('优化前', res.before, res.before.ok ? (res.before.warnings ? 'warn' : 'ok') : 'bad');
    if (res.after) addScore(res.rolledBack ? '优化后（未通过）' : '优化后', res.after, res.after.ok ? 'ok' : 'bad');
    if (res.rolledBack && res.final) addScore('回滚后', res.final, res.final.ok ? 'ok' : 'warn');
    body.appendChild(strip);
  }
  const chips = ce('div', 'opt-chips');
  if (res.agentName) chips.appendChild(ce('span', 'opt-chip', '✦ ' + res.agentName));
  if (res.changed) chips.appendChild(ce('span', 'opt-chip', '已改图'));
  if (res.rolledBack) chips.appendChild(ce('span', 'opt-chip warn', '↩ 已回滚'));
  if (res.nodeCount != null) chips.appendChild(ce('span', 'opt-chip', '最终 ' + res.nodeCount + ' 节点'));
  if (res.preSnapshotId) chips.appendChild(ce('span', 'opt-chip', '优化前快照 ' + res.preSnapshotId));
  if (res.backupSnapshotId) chips.appendChild(ce('span', 'opt-chip', '回滚备份 ' + res.backupSnapshotId));
  body.appendChild(chips);
  if (res.reply) {
    const rb = ce('div', 'opt-reply');
    rb.appendChild(ce('div', 'drawer-section-title', '智能体总结'));
    const txt = ce('div', 'opt-reply-text', res.reply); rb.appendChild(txt); body.appendChild(rb);
  }
  const steps = res.steps || [];
  if (steps.length) {
    const det = ce('details', 'opt-steps');
    const sum = ce('summary', '', '执行步骤（' + steps.length + '）'); det.appendChild(sum);
    steps.forEach((st, idx) => {
      const row = ce('div', 'opt-step');
      const isTool = st.type === 'tool';
      const name = isTool ? (st.name || 'tool') : ('模型第 ' + (st.round || (idx + 1)) + ' 轮');
      let detail = '';
      if (isTool) detail = (st.ok ? '✓ ' : '✗ ') + snippet(st.output || '', 320);
      else {
        const calls = (st.toolCalls || []).map(c => (c.function && c.function.name) || '').filter(Boolean);
        detail = (snippet(st.content || '', 160) + (calls.length ? (st.content ? ' → ' : '') + '调用 ' + calls.join(', ') : '')) || '（无文本）';
      }
      row.appendChild(ce('span', 'opt-step-ico', isTool ? (st.ok ? '⚒' : '✗') : '✦'));
      const main = ce('div', 'opt-step-main');
      main.appendChild(ce('div', 'opt-step-name', name));
      main.appendChild(ce('div', 'opt-step-out', detail));
      row.appendChild(main); det.appendChild(row);
    });
    body.appendChild(det);
  }
  const acts = ce('div', 'opt-actions');
  const b1 = ce('button', 'btn btn-sm btn-primary', '↻ 再次优化'); b1.addEventListener('click', showMapOptimize);
  const b2 = ce('button', 'btn btn-sm', '🕘 查看快照'); b2.addEventListener('click', showSnapshots);
  const b3 = ce('button', 'btn btn-sm', '🧪 测试导图'); b3.addEventListener('click', showMapTest);
  acts.appendChild(b1); acts.appendChild(b2); acts.appendChild(b3); body.appendChild(acts);
}

async function showSnapshots() {
  if (!S.ws) return;
  openMapDrawer('snapshots', '快照与回滚');
  $('mapDrawerSub').textContent = '回滚前自动备份当前状态，回滚本身也可撤销';
  await renderSnapshotDrawer();
}
async function renderSnapshotDrawer() {
  if (S.mapDrawerMode !== 'snapshots') return;
  const body = $('mapDrawerBody'); clear(body);
  body.appendChild(ce('div', 'opt-loading', '读取快照中…'));
  let snaps = [];
  try {
    const r = await api('/api/projects/' + S.pid + '/snapshots');
    snaps = r.snapshots || [];
    if (S.ws) S.ws.mapSnapshots = snaps;
    if ($('mapSnapCount')) $('mapSnapCount').textContent = String(snaps.length);
  } catch (e) {
    clear(body); body.appendChild(ce('div', 'opt-error-box', '读取快照失败：' + e.message)); return;
  }
  if (S.mapDrawerMode !== 'snapshots') return;
  clear(body);
  const createRow = ce('div', 'snap-create');
  const nameInp = ce('input', 'inp'); nameInp.id = 'newSnapName'; nameInp.placeholder = '快照名称（可选）';
  const createBtn = ce('button', 'btn btn-sm btn-primary', '＋ 创建快照');
  createBtn.addEventListener('click', async () => {
    createBtn.disabled = true;
    try {
      const nm = nameInp.value.trim() || ('手动快照 · ' + new Date().toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' }));
      const r = await api('/api/projects/' + S.pid + '/snapshots', 'POST', { name: nm, reason: '手动创建' });
      toast('已创建快照「' + r.snapshot.name + '」');
      await renderSnapshotDrawer();
    } catch (e) { toast('创建快照失败：' + e.message); createBtn.disabled = false; }
  });
  createRow.appendChild(nameInp); createRow.appendChild(createBtn); body.appendChild(createRow);
  body.appendChild(ce('div', 'snap-note', '共 ' + snaps.length + ' 个快照（最多保留 30 个，最新在前）。回滚会恢复导图与该快照时的文档节点行；带「含协作组织」标记的快照还会一并恢复部门、OKR、任务与产物登记。回滚前会自动生成「回滚前自动备份」。'));
  if (!snaps.length) { body.appendChild(ce('div', 'opt-empty', '还没有快照。可手动创建，或点击「自动优化」自动生成优化前备份。')); return; }
  snaps.forEach(s => {
    const card = ce('div', 'snap-card' + (s.auto ? ' auto' : ''));
    const top = ce('div', 'snap-top');
    top.appendChild(ce('b', 'snap-name', s.name || '快照'));
    if (s.auto) top.appendChild(ce('span', 'snap-tag', '自动'));
    if (s.hasOrg) top.appendChild(ce('span', 'snap-tag', '含协作组织'));
    top.appendChild(ce('span', 'snap-time', fmtStamp(s.at)));
    card.appendChild(top);
    if (s.reason) card.appendChild(ce('div', 'snap-reason', s.reason));
    const bottom = ce('div', 'snap-bottom');
    bottom.appendChild(ce('span', 'snap-meta', (s.nodeCount || 0) + ' 节点 · rev ' + (s.rev || '?') + (s.id ? ' · ' + s.id : '')));
    const rb = ce('button', 'btn btn-sm btn-danger-soft', '回滚到此快照');
    rb.addEventListener('click', async () => {
      if (!confirm('回滚到「' + (s.name || '快照') + '」？\n将恢复该快照的导图与文档节点行，回滚前会自动保存当前状态为「回滚前自动备份」。')) return;
      rb.disabled = true; rb.textContent = '回滚中…';
      try {
        const r = await api('/api/projects/' + S.pid + '/snapshots/' + s.id + '/rollback', 'POST', { restoreDoc: true });
        S.inspectorDirty = false; S.selectedNode = '';
        await reloadNow();
        fitMapView(); applyMapTransform(); renderMap();
        toast('已回滚到「' + r.rolledBackTo.name + '」，并自动备份了回滚前状态');
        await renderSnapshotDrawer();
      } catch (e) { toast('回滚失败：' + e.message); rb.disabled = false; rb.textContent = '回滚到此快照'; }
    });
    bottom.appendChild(rb); card.appendChild(bottom); body.appendChild(card);
  });
}

function touchNone(res) { if (!res) return res; return res; }

document.addEventListener('DOMContentLoaded', () => { wire(); boot(); });
