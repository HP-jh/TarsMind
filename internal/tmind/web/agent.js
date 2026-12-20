'use strict';
/* TarsMind 智能体工作台前端：无第三方依赖，DOM API 构建全部动态内容。 */
const S = { token: '', models: [], servers: [], agents: [], chains: [], runs: [], agentId: '', sessionId: '', messages: [], chainId: '', busy: false };
const $ = id => document.getElementById(id);
function ce(tag, cls, text) { const e = document.createElement(tag); if (cls) e.className = cls; if (text !== undefined && text !== null) e.textContent = String(text); return e; }
function clear(n) { while (n && n.firstChild) n.removeChild(n.firstChild); }
let toastTimer = null;
function toast(msg, kind) {
  const t = $('toast'); t.textContent = msg; t.className = 'toast ' + (kind || '');
  clearTimeout(toastTimer); toastTimer = setTimeout(() => t.classList.add('hidden'), 3200);
}
async function api(path, method, body) {
  const headers = { 'X-TarsMind-Token': S.token };
  let payload;
  if (body !== undefined) { headers['Content-Type'] = 'application/json'; payload = JSON.stringify(body); }
  const res = await fetch(path, { method: method || 'GET', headers, body: payload });
  let data = null; try { data = await res.json(); } catch (_) {}
  if (!res.ok) throw new Error((data && data.error) || ('HTTP ' + res.status));
  return data || {};
}
function newSession() { return 'web-' + Date.now().toString(36) + '-' + Math.random().toString(36).slice(2, 6); }
function badge(text, ok) { return ce('span', 'badge ' + (ok === true ? 'ok' : ok === false ? 'err' : ''), text); }
function fmtArgs(s) {
  const t = (s || '').trim(); if (!t) return [];
  try { const a = JSON.parse(t); if (Array.isArray(a)) return a.map(String); } catch (_) {}
  return t.split(/\s+/);
}

/* ---------- tabs ---------- */
function switchTab(name) {
  document.querySelectorAll('.tab').forEach(b => b.classList.toggle('active', b.dataset.tab === name));
  document.querySelectorAll('.panel').forEach(p => p.classList.toggle('active', p.id === 'panel-' + name));
  if (name === 'chains' && !$('cSteps').value.trim()) fillChainExample();
}

/* ---------- models ---------- */
function renderModels() {
  const box = $('modelList'); clear(box);
  if (!S.models.length) { box.appendChild(ce('div', 'empty', '还没有模型提供商。填好上方表单即可接入任意 OpenAI 兼容服务或本地 Ollama / vLLM。')); }
  S.models.forEach(m => {
    const it = ce('div', 'item');
    const main = ce('div', 'item-main');
    main.appendChild(ce('div', 'item-title', m.name + ' · ' + m.model));
    main.appendChild(ce('div', 'item-sub', m.kind + ' · ' + m.baseUrl + (m.keyMasked ? ' · 密钥 ' + m.keyMasked : ' · 无密钥') + (m.priceInPerM || m.priceOutPerM ? ' · 单价 $' + (m.priceInPerM || 0) + '/$' + (m.priceOutPerM || 0) + ' 每百万 token' : ' · 未配置单价（VPTD 不计算美元）')));
    const line = ce('div', 'item-sub');
    line.appendChild(badge(m.status || 'configured', m.status === 'reachable' ? true : m.status === 'unreachable' ? false : null));
    if (m.lastError) line.appendChild(document.createTextNode(' ' + m.lastError));
    main.appendChild(line); it.appendChild(main);
    const ops = ce('div', 'row');
    const pb = ce('button', 'btn btn-sm', '探活'); pb.onclick = async () => {
      pb.disabled = true; try { const r = await api('/api/models/' + m.id + '/probe', 'POST', {}); toast(r.ok ? '探活成功' : ('探活失败：' + (r.error || '')), r.ok ? 'ok' : 'err'); await refreshAll(); } catch (e) { toast(e.message, 'err'); } pb.disabled = false;
    };
    const del = ce('button', 'btn btn-sm btn-danger', '删除'); del.onclick = async () => {
      if (!confirm('删除模型提供商 ' + m.name + '？')) return;
      try { await api('/api/models/' + m.id, 'DELETE'); toast('已删除', 'ok'); await refreshAll(); } catch (e) { toast(e.message, 'err'); }
    };
    ops.append(pb, del); it.appendChild(ops); box.appendChild(it);
  });
  const sel = $('agentProvider'); clear(sel);
  S.models.forEach(m => { const o = ce('option', '', m.name + ' (' + m.model + ')'); o.value = m.id; sel.appendChild(o); });
}
async function saveModel() {
  const body = { name: $('mName').value.trim(), kind: $('mKind').value, baseUrl: $('mBase').value.trim(), model: $('mModel').value.trim(), apiKey: $('mKey').value, priceInPerM: Number($('mPriceIn').value || 0), priceOutPerM: Number($('mPriceOut').value || 0) };
  if (!(body.priceInPerM >= 0) || !(body.priceOutPerM >= 0)) { toast('模型单价不能为负数', 'err'); return; }
  if (!body.name || !body.baseUrl || !body.model) { toast('请填写名称、Base URL 与模型', 'err'); return; }
  try { const r = await api('/api/models', 'POST', body); toast('已保存模型（密钥 ' + (r.model.keyMasked || '未设置') + '）', 'ok'); $('mKey').value = ''; await refreshAll(); } catch (e) { toast(e.message, 'err'); }
}

/* ---------- mcp ---------- */
function renderServers() {
  const box = $('serverList'); clear(box);
  if (!S.servers.length) { box.appendChild(ce('div', 'empty', '还没有 MCP 服务器。可连接任意 MCP 服务（HTTP 或 stdio），发现后的工具可按白名单授权给智能体。')); }
  S.servers.forEach(s => {
    const it = ce('div', 'item');
    const main = ce('div', 'item-main');
    main.appendChild(ce('div', 'item-title', s.name + ' · ' + s.transport));
    main.appendChild(ce('div', 'item-sub', s.transport === 'http' ? s.url : (s.command + ' ' + (s.args || []).join(' '))));
    const line = ce('div', 'item-sub'); line.appendChild(badge(s.status || 'configured', s.status === 'connected' ? true : s.status === 'error' ? false : null));
    if (s.lastError) line.appendChild(document.createTextNode(' ' + s.lastError));
    main.appendChild(line);
    if (s.tools && s.tools.length) {
      const tl = ce('div', 'item-sub');
      s.tools.forEach(t => { const tag = ce('span', 'tool-tag', t.name); tag.title = t.description || ''; tl.appendChild(tag); });
      main.appendChild(tl);
    }
    it.appendChild(main);
    const ops = ce('div', 'row');
    const db = ce('button', 'btn btn-sm', '发现工具'); db.onclick = async () => {
      db.disabled = true; try { const r = await api('/api/mcp/servers/' + s.id + '/discover', 'POST', {}); toast(r.ok ? ('已连接，发现 ' + r.server.tools.length + ' 个工具') : ('连接失败：' + (r.error || '')), r.ok ? 'ok' : 'err'); await refreshAll(); } catch (e) { toast(e.message, 'err'); } db.disabled = false;
    };
    const del = ce('button', 'btn btn-sm btn-danger', '删除'); del.onclick = async () => {
      if (!confirm('删除 MCP 服务器 ' + s.name + '？')) return;
      try { await api('/api/mcp/servers/' + s.id, 'DELETE'); toast('已删除', 'ok'); await refreshAll(); } catch (e) { toast(e.message, 'err'); }
    };
    ops.append(db, del); it.appendChild(ops); box.appendChild(it);
  });
}
async function saveServer() {
  const body = { name: $('sName').value.trim(), transport: $('sTransport').value, url: $('sUrl').value.trim(), command: $('sCmd').value.trim(), args: fmtArgs($('sArgs').value) };
  if (!body.name) { toast('请填写服务器名称', 'err'); return; }
  try { await api('/api/mcp/servers', 'POST', body); toast('已保存，请点击「发现工具」完成握手', 'ok'); await refreshAll(); } catch (e) { toast(e.message, 'err'); }
}

/* ---------- agents & chat ---------- */
function renderAgents() {
  const box = $('agentList'); clear(box);
  if (!S.agents.length) box.appendChild(ce('div', 'empty', '还没有智能体。先配置模型提供商，再在左侧创建智能体。'));
  S.agents.forEach(a => {
    const it = ce('div', 'item' + (a.id === S.agentId ? ' sel' : ''));
    const main = ce('div', 'item-main');
    main.appendChild(ce('div', 'item-title', a.name));
    const p = S.models.find(m => m.id === a.providerId);
    main.appendChild(ce('div', 'item-sub', (p ? p.name : a.providerId) + (a.model ? ' / ' + a.model : '') + (a.canDelegate ? ' · 可委托' : '') + ((a.allowedTools && a.allowedTools.length) ? ' · 工具 ' + a.allowedTools.join(',') : '')));
    const open = ce('button', 'btn btn-sm btn-primary', a.id === S.agentId ? '当前对话' : '对话');
    open.onclick = () => selectAgent(a.id);
    const ops = ce('div', 'row');
    const del = ce('button', 'btn btn-sm btn-danger', '删除'); del.onclick = async () => {
      if (!confirm('删除智能体 ' + a.name + '？')) return;
      try { await api('/api/agents/' + a.id, 'DELETE'); if (S.agentId === a.id) { S.agentId = ''; S.messages = []; } toast('已删除', 'ok'); await refreshAll(); } catch (e) { toast(e.message, 'err'); }
    };
    ops.append(open, del); it.append(main, ops); box.appendChild(it);
  });
  if (S.agentId) {
    const a = S.agents.find(x => x.id === S.agentId);
    $('chatTitle').textContent = a ? ('对话 · ' + a.name) : '选择左侧智能体开始对话';
    $('chatSession').textContent = '会话 ' + S.sessionId;
  } else { $('chatTitle').textContent = '选择左侧智能体开始对话'; $('chatSession').textContent = ''; }
}
function appendMessage(role, content, steps) {
  const log = $('chatLog');
  const empty = log.querySelector('.empty'); if (empty) empty.remove();
  const m = ce('div', 'msg ' + role);
  const meta = ce('div', 'meta', role === 'user' ? '你' : '智能体'); m.appendChild(meta);
  m.appendChild(ce('div', '', content));
  if (steps && steps.length) {
    const st = ce('div', 'steps');
    const tools = steps.filter(x => x.type === 'tool');
    if (tools.length) st.textContent = '工具调用：' + tools.map(t => t.name + (t.ok ? ' ✓' : ' ✗')).join('，');
    else st.textContent = '模型轮次：' + steps.length;
    m.appendChild(st);
  }
  log.appendChild(m); log.scrollTop = log.scrollHeight;
}
function renderChat() {
  const log = $('chatLog'); clear(log);
  if (!S.messages.length) {
    log.appendChild(ce('div', 'empty', S.agentId ? '发一条消息开始对话。智能体会在多轮内自动调用 MCP 工具并给出最终答复。' : '先在「模型接入」配置模型并创建智能体，再用自然语言对话。'));
  }
  S.messages.forEach(m => appendMessage(m.role, m.content, m.steps));
}
async function selectAgent(id) {
  S.agentId = id; S.sessionId = newSession(); S.messages = []; renderAgents(); renderChat();
}
async function loadChatHistory() {
  if (!S.agentId) return;
  try {
    const r = await api('/api/agents/' + S.agentId + '/messages?sessionId=' + encodeURIComponent(S.sessionId));
    S.messages = (r.messages || []).map(m => ({ role: m.role, content: m.content }));
    renderChat();
  } catch (_) {}
}
async function saveAgent() {
  const body = { name: $('agentName').value.trim(), providerId: $('agentProvider').value, model: $('agentModel').value.trim(), systemPrompt: $('agentPrompt').value.trim(), canDelegate: $('agentDelegate').checked, allowedTools: $('agentTools').value.split(/[,\n]/).map(x => x.trim()).filter(Boolean) };
  if (!body.name || !body.providerId) { toast('请填写名称并选择模型提供商', 'err'); return; }
  try { const r = await api('/api/agents', 'POST', body); toast('已保存智能体 ' + r.agent.name, 'ok'); $('agentName').value = ''; await refreshAll(); if (!S.agentId) await selectAgent(r.agent.id); } catch (e) { toast(e.message, 'err'); }
}
async function sendChat() {
  if (S.busy) return;
  const prompt = $('chatInput').value.trim(); if (!prompt) return;
  if (!S.agentId) { toast('请先选择或创建智能体', 'err'); return; }
  S.busy = true; $('btnSend').disabled = true;
  $('chatInput').value = '';
  S.messages.push({ role: 'user', content: prompt }); renderChat();
  try {
    const r = await api('/api/agents/' + S.agentId + '/chat', 'POST', { prompt, sessionId: S.sessionId });
    const res = r.result;
    S.messages.push({ role: 'assistant', content: res.reply, steps: res.steps || [] }); renderChat();
  } catch (e) { toast('对话失败：' + e.message, 'err'); S.messages.push({ role: 'assistant', content: '调用失败：' + e.message }); renderChat(); }
  S.busy = false; $('btnSend').disabled = false; $('chatInput').focus();
}

/* ---------- chains ---------- */
function fillChainExample() {
  const m = S.models[0], a = S.agents[0], srv = S.servers.find(x => x.tools && x.tools.length);
  const steps = [];
  if (m) steps.push({ id: 's1', type: 'prompt', providerId: m.id, prompt: '围绕主题给出三点提纲：{{input}}' });
  if (a) steps.push({ id: 's2', type: 'agent', agentId: a.id, prompt: '根据提纲扩写成一段完整文字：{{steps.s1.output}}' });
  if (srv) steps.push({ id: 's3', type: 'mcp', serverId: srv.id, tool: srv.tools[0].name, args: { text: '{{steps.s2.output}}' } });
  $('cSteps').value = JSON.stringify(steps, null, 2);
}
function renderChains() {
  const box = $('chainList'); clear(box);
  if (!S.chains.length) box.appendChild(ce('div', 'empty', '还没有链路。链路支持 prompt / agent / mcp 三类步骤，可逐级传递输出。'));
  S.chains.forEach(c => {
    const it = ce('div', 'item' + (c.id === S.chainId ? ' sel' : ''));
    const main = ce('div', 'item-main');
    main.appendChild(ce('div', 'item-title', c.name));
    main.appendChild(ce('div', 'item-sub', c.steps.map(s => s.id + ':' + s.type).join(' → ')));
    main.appendChild(ce('div', 'item-sub', 'ID ' + c.id + (c.description ? ' · ' + c.description : '')));
    it.appendChild(main);
    const ops = ce('div', 'row');
    const sel = ce('button', 'btn btn-sm', c.id === S.chainId ? '已选中' : '选中'); sel.onclick = () => { S.chainId = c.id; renderChains(); };
    const del = ce('button', 'btn btn-sm btn-danger', '删除'); del.onclick = async () => {
      if (!confirm('删除链路 ' + c.name + '？')) return;
      try { await api('/api/chains/' + c.id, 'DELETE'); if (S.chainId === c.id) S.chainId = ''; toast('已删除', 'ok'); await refreshAll(); } catch (e) { toast(e.message, 'err'); }
    };
    ops.append(sel, del); it.appendChild(ops); box.appendChild(it);
  });
  const out = $('chainRunOut');
  if (S.runs.length) {
    const last = S.runs[S.runs.length - 1];
    out.textContent = formatRun(last);
  } else if (!out.textContent) out.textContent = '选择一条链路并填写输入，运行结果会显示在这里。';
}
function formatRun(run) {
  let t = '链路：' + run.chainId + ' · ' + (run.ok ? '成功' : '失败') + ' · ' + (run.at || '') + '\n输入：' + run.input + '\n';
  (run.steps || []).forEach(st => { t += '\n[' + st.id + ' / ' + st.type + ']\n' + st.output + '\n'; });
  if (run.error) t += '\n错误：' + run.error + '\n';
  return t;
}
async function saveChain() {
  let steps;
  try { steps = JSON.parse($('cSteps').value); } catch (e) { toast('步骤 JSON 解析失败：' + e.message, 'err'); return; }
  try { const r = await api('/api/chains', 'POST', { name: $('cName').value.trim(), steps }); toast('已保存链路 ' + r.chain.name, 'ok'); S.chainId = r.chain.id; await refreshAll(); } catch (e) { toast(e.message, 'err'); }
}
async function runChain() {
  if (!S.chainId) { toast('请先选中一条链路', 'err'); return; }
  const btn = $('btnChainRun'); btn.disabled = true; $('chainRunOut').textContent = '运行中…';
  try {
    const r = await api('/api/chains/' + S.chainId + '/run', 'POST', { input: $('chainInput').value });
    $('chainRunOut').textContent = formatRun(r.run);
    toast(r.ok ? '链路运行成功' : '链路运行失败', r.ok ? 'ok' : 'err');
    await refreshAll();
  } catch (e) { $('chainRunOut').textContent = '运行失败：' + e.message; toast(e.message, 'err'); }
  btn.disabled = false;
}

/* ---------- gateway ---------- */
async function loadGateway() {
  const b = await api('/api/gateway/binding');
  $('gwUrl').value = b.gatewayUrl || '';
  $('gwStatus').textContent = b.status || '未探测';
  $('gwStatus').className = 'chip';
  $('gwInfo').textContent = '密钥：' + (b.hasKey ? b.keyMasked : '未设置') + (b.lastProbe ? ' · 最近探活 ' + b.lastProbe : '') + (b.lastError ? ' · ' + b.lastError : '');
}
async function saveGateway() {
  try { await api('/api/gateway/binding', 'POST', { gatewayUrl: $('gwUrl').value.trim(), key: $('gwKey').value }); $('gwKey').value = ''; toast('网关绑定已保存', 'ok'); await loadGateway(); } catch (e) { toast(e.message, 'err'); }
}
async function probeGateway() {
  const btn = $('btnGwProbe'); btn.disabled = true;
  try { const r = await api('/api/gateway/binding/probe', 'POST', {}); toast(r.ok ? '网关探活成功' : ('探活失败：' + (r.error || '')), r.ok ? 'ok' : 'err'); await loadGateway(); } catch (e) { toast(e.message, 'err'); }
  btn.disabled = false;
}

/* ---------- boot ---------- */
async function refreshAll() {
  const [models, servers, agents, chains, overview] = await Promise.all([
    api('/api/models'), api('/api/mcp/servers'), api('/api/agents'), api('/api/chains'), api('/api/platform/overview')
  ]);
  S.models = models.models || []; S.servers = servers.servers || []; S.agents = agents.agents || []; S.chains = chains.chains || []; S.runs = chains.runs || [];
  $('ver').textContent = 'v' + (overview.version || '');
  renderModels(); renderServers(); renderAgents(); renderChains(); await loadGateway();
}
async function boot() {
  try {
    const b = await fetch('/api/client/bootstrap').then(r => r.json());
    if (!b.ok) throw new Error('bootstrap failed');
    S.token = b.token;
    document.cookie = 'tmind_token=' + encodeURIComponent(S.token) + '; path=/; SameSite=Strict';
    document.querySelectorAll('.tab[data-tab]').forEach(t => t.addEventListener('click', () => switchTab(t.dataset.tab)));
    $('btnModelSave').onclick = saveModel;
    $('btnAgentSave').onclick = saveAgent;
    $('btnAgentRefresh').onclick = refreshAll;
    $('btnServerSave').onclick = saveServer;
    $('btnChainSave').onclick = saveChain;
    $('btnChainRun').onclick = runChain;
    $('btnGwSave').onclick = saveGateway;
    $('btnGwProbe').onclick = probeGateway;
    $('btnSend').onclick = sendChat;
    $('chatInput').addEventListener('keydown', e => { if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') { e.preventDefault(); sendChat(); } });
    $('btnNewSession').onclick = () => { if (!S.agentId) return; S.sessionId = newSession(); S.messages = []; renderAgents(); renderChat(); };
    await refreshAll();
    if (S.agents.length) await selectAgent(S.agents[0].id); else { S.sessionId = newSession(); renderAgents(); renderChat(); }
    switchTab('chat');
  } catch (e) { toast('初始化失败：' + e.message, 'err'); }
}
boot();