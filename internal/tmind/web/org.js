'use strict';
/* TarsMind 协作组织驾驶舱前端：无第三方依赖，DOM API 构建全部动态内容。 */
const S = {
  token: '', projects: [], agents: [], overview: null, identity: null,
  pid: '', org: null, tab: 'overview', busy: false, wizardReplan: false, wizardMode: 'co_ceo',
  filter: { status: 'all', dept: 'all' }, sse: null, poll: null, elapsedTimer: null,
  runStart: 0, runText: '', pendingRender: false, modalOpen: false, lastTick: 0,
  modes: [], kb: null, kbLoading: false, kbSearch: { query: '', hits: null, busy: false },
  integrations: null, integrationsLoading: false, lastIntegrationResult: null
};

const MODE_FALLBACK = [
  { id: 'co_ceo', name: '人机联合 CEO', icon: '🤝', color: 'blue', tagline: '你与 AI 联合定战略，人类拍板', description: 'AI CEO 提出 2–3 条战略路径与推荐，人类审批计划、在人工关口共同决策；默认人工审批、自动复盘。', ceoRole: '联合 CEO（AI）', humanRole: '联合 CEO（人类）· 最终拍板', strategyOwner: '人类 + AI 共创', decisionOwner: '人类拍板 / 人工关口', approvalHint: '默认停在待审批', defaultAutoApprove: false, defaultAutoReplan: true, autoRunAllowed: false },
  { id: 'human_ceo', name: '人类 CEO 主持', icon: '👑', color: 'amber', tagline: '你来掌舵，AI 幕僚团队拆解并执行', description: '人类是最终 CEO，AI 转为幕僚长 / COO：按你给出的目标拆解执行与取证，不自行改变战略方向。默认人工审批、不自动复盘。', ceoRole: '幕僚长 / COO（AI）', humanRole: 'CEO（人类）· 最终决策者', strategyOwner: '人类', decisionOwner: '人类', approvalHint: '默认人工审批、不自动复盘', defaultAutoApprove: false, defaultAutoReplan: false, autoRunAllowed: false },
  { id: 'ai_ceo', name: 'AI CEO 自主经营', icon: '🚀', color: 'purple', tagline: 'AI 主导战略、执行与复盘，你看证据和关口', description: 'AI CEO 自主制定战略、组队、推进周期与复盘；默认跳过计划审批、自动复盘，可一键自动连续推进最多 3 轮（遇人工关口 / 失败 / 暂停即停）。', ceoRole: 'CEO（AI 自主经营）', humanRole: '董事长 / 观察者（人类）', strategyOwner: 'AI', decisionOwner: 'AI（不可逆/超预算留人类关口）', approvalHint: '默认自动批准计划并自动复盘', defaultAutoApprove: true, defaultAutoReplan: true, autoRunAllowed: true, maxAutoCycles: 3 },
  { id: 'advisor', name: 'AI 幕僚 / 顾问', icon: '🧭', color: 'teal', tagline: 'AI 只出诊断、方案对比和建议，不替你拍板', description: 'AI 只做现状诊断、知识库研判、方案对比与决策备忘，不替人类决策，也不主动设计对外执行动作。默认人工审批、不自动复盘。', ceoRole: '幕僚长 / 顾问（AI）', humanRole: '决策者（人类）', strategyOwner: 'AI 提供建议，人类决定', decisionOwner: '人类', approvalHint: '默认人工审批、不自动复盘', defaultAutoApprove: false, defaultAutoReplan: false, autoRunAllowed: false }
];
const VALID_TABS = ['overview', 'okr', 'tasks', 'human', 'artifacts', 'score', 'cycles', 'kb', 'integrations'];
function modeSpec(id) { return (S.modes || []).find(m => m.id === id) || MODE_FALLBACK.find(m => m.id === id) || MODE_FALLBACK[0]; }
function currentMode() { return modeSpec(S.org && S.org.mode ? S.org.mode : 'co_ceo'); }
function modeColorClass(spec) { return 'mode-' + (spec.color || 'blue'); }

const PHASE = {
  awaiting_approval: { label: '待人类审批', cls: 'awaiting', hint: 'CEO 已给出计划，等你确认后开工' },
  active: { label: '执行中', cls: 'active', hint: '协作组织正在推进任务链' },
  paused: { label: '已暂停', cls: 'paused', hint: '周期执行已暂停，可随时恢复' },
  completed: { label: '已完成', cls: 'completed', hint: '全部任务已收尾；可让 CEO 复盘继续追加任务' }
};
const TASK_ST = {
  pending: { label: '等待依赖', cls: 'st-pending', badge: '' },
  ready: { label: '就绪', cls: 'st-ready', badge: 'info' },
  running: { label: '执行中', cls: 'st-running', badge: 'purple' },
  needs_human: { label: '待人类决策', cls: 'st-needs-human', badge: 'warn' },
  done: { label: '已完成', cls: 'st-done', badge: 'ok' },
  failed: { label: '失败', cls: 'st-failed', badge: 'err' },
  blocked: { label: '已阻塞', cls: 'st-blocked', badge: '' },
  skipped: { label: '已跳过', cls: 'st-blocked', badge: '' }
};
const PROOF_KIND = { output: '输出', artifact: '产物', review: '复核', check: '校验', human: '人类证据' };
const STATUS_ORDER = { running: 0, needs_human: 1, ready: 2, failed: 3, pending: 4, blocked: 5, done: 6, skipped: 7 };

const $ = id => document.getElementById(id);
function ce(tag, cls, text) { const e = document.createElement(tag); if (cls) e.className = cls; if (text !== undefined && text !== null) e.textContent = String(text); return e; }
function clear(n) { while (n && n.firstChild) n.removeChild(n.firstChild); }
function btn(label, cls, onClick) { const b = ce('button', 'btn ' + (cls || ''), label); b.type = 'button'; if (onClick) b.onclick = onClick; return b; }
function append(parent, ...kids) { kids.forEach(k => { if (k !== null && k !== undefined) parent.appendChild(k); }); return parent; }
let toastTimer = null;
function toast(msg, kind) {
  const t = $('toast'); t.textContent = msg; t.className = 'toast ' + (kind || '');
  clearTimeout(toastTimer); toastTimer = setTimeout(() => t.classList.add('hidden'), 4200);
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

function fmtTime(s) {
  if (!s) return '—';
  const d = new Date(s);
  if (isNaN(d.getTime())) return String(s);
  const p = n => String(n).padStart(2, '0');
  return (d.getMonth() + 1) + '-' + p(d.getDate()) + ' ' + p(d.getHours()) + ':' + p(d.getMinutes());
}
function fmtNum(n) {
  if (n === undefined || n === null || isNaN(Number(n))) return '0';
  const v = Number(n);
  if (Math.abs(v) >= 1e6) return (v / 1e6).toFixed(2) + 'M';
  if (Math.abs(v) >= 1e4) return (v / 1e3).toFixed(1) + 'k';
  return String(Math.round(v * 100) / 100);
}
function fmtBytes(n) {
  n = Number(n || 0);
  if (n < 1024) return n + ' B';
  if (n < 1024 * 1024) return (n / 1024).toFixed(1) + ' KB';
  return (n / 1024 / 1024).toFixed(2) + ' MB';
}
function initials(name) {
  const s = String(name || '?').trim();
  if (!s) return '?';
  if (/[\u4e00-\u9fff]/.test(s)) return s.slice(-1);
  return s.slice(0, 2).toUpperCase();
}
function agentName(id) {
  if (!id) return '未指定';
  const a = S.agents.find(x => x.id === id);
  return a ? a.name : id;
}
function agentRole(id) {
  const a = S.agents.find(x => x.id === id);
  return a && a.role ? a.role : '';
}
function deptById(id) { return (S.org && S.org.departments || []).find(d => d.id === id) || null; }
function deptName(id) { const d = deptById(id); return d ? d.name : (id || '—'); }
function taskById(id) { return (S.org && S.org.tasks || []).find(t => t.id === id) || null; }
function artifactById(id) { return (S.org && S.org.artifacts || []).find(a => a.id === id) || null; }
function decisionById(id) { return (S.org && S.org.decisions || []).find(d => d.id === id) || null; }

/* ---------- SSE / polling ---------- */
function connectSSE(pid) {
  if (S.sse) { try { S.sse.close(); } catch (_) {} S.sse = null; }
  if (!pid) return;
  const es = new EventSource('/api/projects/' + encodeURIComponent(pid) + '/events');
  S.sse = es;
  let timer = null;
  const refresh = () => { clearTimeout(timer); timer = setTimeout(() => { refreshOrgSilent(); }, 260); };
  ['org', 'snapshot', 'timeline', 'mindmap'].forEach(t => es.addEventListener(t, refresh));
}
function managePolling() {
  if (S.poll) { clearInterval(S.poll); S.poll = null; }
  if (S.org && S.org.running) {
    S.poll = setInterval(() => refreshOrgSilent(), 3500);
  }
}
async function refreshOrgSilent() {
  if (!S.pid) return;
  try {
    const r = await api('/api/projects/' + S.pid + '/org');
    if (!S.pid) return;
    S.org = r.org || null;
    if (S.busy && S.org && S.org.running) {
      // 周期进行中：实时刷新任务看板，但避免重绘正在输入的弹窗。
      if (!S.modalOpen && !isTypingInPanels()) renderAll();
    } else if (!S.busy) {
      if (S.org) { showApp(); if (!S.modalOpen && !isTypingInPanels()) renderAll(); }
      else { showWizard(false); }
    }
    managePolling();
  } catch (_) {}
}
function isTypingInPanels() {
  const ae = document.activeElement;
  if (!ae) return false;
  return /^(TEXTAREA|INPUT|SELECT)$/.test(ae.tagName) && !!(ae.closest && ae.closest('.tab-panel'));
}

/* ---------- boot & project ---------- */
async function boot() {
  try {
    const b = await fetch('/api/client/bootstrap').then(r => r.json());
    if (!b.ok) throw new Error('bootstrap failed');
    S.token = b.token;
    document.cookie = 'tmind_token=' + encodeURIComponent(S.token) + '; path=/; SameSite=Strict';
    const [pr, ov, ag, me, md, ig] = await Promise.all([
      api('/api/projects'), api('/api/platform/overview'), api('/api/agents'), api('/api/identity/me'),
      api('/api/org/modes').catch(() => ({ modes: [] })), api('/api/integrations/overview').catch(() => null)
    ]);
    S.projects = pr.projects || [];
    S.overview = ov || {};
    S.agents = ag.agents || [];
    S.identity = me.identity || {};
    S.modes = (md && md.modes && md.modes.length) ? md.modes : MODE_FALLBACK.slice();
    S.integrations = (ig && ig.ok) ? ig : null;
    $('verBadge').textContent = 'v' + (ov.version || '—');
    $('identityChip').textContent = (S.identity.displayName || S.identity.name || '本地管理员');
    fillProjectSelect();
    bindEvents();
    const params = new URLSearchParams(location.search);
    const q = params.get('project');
    const urlTab = params.get('tab');
    if (urlTab && VALID_TABS.includes(urlTab)) S.tab = urlTab;
    let pid = q || '';
    try { if (!pid) pid = localStorage.getItem('tm-org-project') || ''; } catch (_) {}
    if (!S.projects.find(p => p.id === pid)) pid = S.projects.length ? S.projects[0].id : '';
    if (!pid) { showNoProject(); renderWizardIntegration(); return; }
    $('projSelect').value = pid;
    await selectProject(pid);
    if (urlTab && VALID_TABS.includes(urlTab)) { S.tab = urlTab; applyTab(); ensureTabData(S.tab); }
  } catch (e) {
    const box = $('loadingState'); clear(box);
    box.appendChild(ce('div', 'notice err', '初始化失败：' + (e.message || e) + '。请确认服务已启动并刷新页面。'));
  }
}
function fillProjectSelect() {
  const sel = $('projSelect'); clear(sel);
  S.projects.forEach(p => { const o = ce('option', '', p.name + ' · ' + p.nodes + ' 节点'); o.value = p.id; sel.appendChild(o); });
}
async function selectProject(pid) {
  S.pid = pid;
  S.org = null; S.filter = { status: 'all', dept: 'all' };
  try { localStorage.setItem('tm-org-project', pid); } catch (_) {}
  $('openMindmapLink').href = '/?project=' + encodeURIComponent(pid);
  connectSSE(pid);
  S.kb = null; S.kbSearch = { query: '', hits: null, busy: false };
  await loadOrg(true);
  await loadKB(true);
  if (!S.org) { syncWizardKbFromKb(); renderWizardKbStats(); }
  renderAll();
  ensureTabData(S.tab);
}
async function loadOrg(first) {
  if (first) { $('loadingState').classList.remove('hidden'); $('wizardSection').classList.add('hidden'); $('orgApp').classList.add('hidden'); }
  try {
    const r = await api('/api/projects/' + S.pid + '/org');
    S.org = r.org || null;
  } catch (e) { toast('载入组织失败：' + e.message, 'err'); S.org = null; }
  $('loadingState').classList.add('hidden');
  if (S.org) { showApp(); renderAll(); }
  else { showWizard(false); }
  managePolling();
}
function showNoProject() {
  $('loadingState').classList.add('hidden');
  $('orgApp').classList.add('hidden');
  $('wizardSection').classList.remove('hidden');
  $('wizardTitle').textContent = '还没有项目';
  const n = $('wizardNoAgents'); n.classList.remove('hidden');
  clear(n); append(n, document.createTextNode('还没有任何项目。请先到 '), (() => { const a = ce('a', 'inline-link', '写作工作台'); a.href = '/'; return a; })(), document.createTextNode(' 新建一个项目，再回来为它组建协作组织。'));
  $('btnWizardPlan').disabled = true;
}
function showApp() {
  $('wizardSection').classList.add('hidden');
  $('orgApp').classList.remove('hidden');
  $('loadingState').classList.add('hidden');
}
function showWizard(replan) {
  S.wizardReplan = !!replan && !!S.org;
  $('orgApp').classList.add('hidden');
  $('loadingState').classList.add('hidden');
  $('wizardSection').classList.remove('hidden');
  $('wizardTitle').textContent = S.wizardReplan ? '重新规划协作组织' : '给你的目标组建一个 AI 协作组织';
  $('btnWizardCancel').classList.toggle('hidden', !S.wizardReplan);
  populateWizard();
  if (S.wizardReplan && S.org) {
    $('wGoal').value = S.org.goal || '';
    $('wCharter').value = S.org.charter || '';
    $('wInstruction').value = '';
    $('wAutoApprove').checked = !!S.org.autoApprove;
    $('wAutoReplan').checked = !!S.org.autoReplan;
    S.wizardMode = modeSpec(S.org.mode || 'co_ceo').id;
    syncWizardKbFromKb();
    renderWizardModes();
    updateWizardModeUi(false);
  } else {
    restoreDraft();
    syncWizardKbFromKb();
    renderWizardModes();
    setWizardMode(S.wizardMode, true);
  }
  renderWizardKbStats();
  renderWizardIntegration();
  window.scrollTo({ top: 0, behavior: 'smooth' });
}
function populateWizard() {
  const noAgents = !S.agents.length;
  const notice = $('wizardNoAgents');
  if (noAgents) {
    notice.classList.remove('hidden');
    clear(notice); append(notice, document.createTextNode('当前还没有配置任何智能体。请先到 '), (() => { const a = ce('a', 'inline-link', '智能体工作台'); a.href = '/agent.html'; return a; })(), document.createTextNode(' 接入模型提供商并创建至少 1 个智能体（建议 2–3 个，分别担任 CEO、研究员、工程/审校）。'));
  } else if (S.wizardReplan) {
    notice.classList.remove('hidden'); notice.className = 'notice warn';
    clear(notice); notice.appendChild(document.createTextNode('重新规划会替换当前协作组织，并清理旧的组织导图投影（历史快照仍保留，可回滚）。'));
  } else {
    notice.classList.add('hidden'); notice.className = 'notice warn hidden';
  }
  const ceo = $('wCeo'); clear(ceo);
  S.agents.forEach(a => { const o = ce('option', '', a.name + (a.role ? ' · ' + a.role : '')); o.value = a.id; ceo.appendChild(o); });
  if (!S.agents.length) { const o = ce('option', '', '暂无智能体'); o.value = ''; ceo.appendChild(o); }
  else {
    let wantCeo = '';
    if (S.wizardReplan && S.org) wantCeo = S.org.ceoAgentId;
    else try { wantCeo = localStorage.getItem('tm-org-draft-ceo') || ''; } catch (_) {}
    if (!S.agents.find(a => a.id === wantCeo)) {
      const hit = S.agents.find(a => /ceo|首席|总管|协调|总控/i.test((a.name || '') + ' ' + (a.role || '')));
      wantCeo = hit ? hit.id : S.agents[0].id;
    }
    ceo.value = wantCeo;
  }
  const box = $('wAgents'); clear(box);
  let selected = [];
  if (S.wizardReplan && S.org && Array.isArray(S.org.agentPool)) selected = S.org.agentPool.slice();
  else { try { const raw = localStorage.getItem('tm-org-draft-agents'); if (raw) selected = JSON.parse(raw); } catch (_) {} }
  if (!selected || !selected.length || !selected.some(id => S.agents.find(a => a.id === id))) selected = S.agents.map(a => a.id);
  S.agents.forEach(a => {
    const lab = ce('label', 'agent-chip' + (selected.includes(a.id) ? ' sel' : ''));
    const cb = ce('input'); cb.type = 'checkbox'; cb.value = a.id; cb.checked = selected.includes(a.id);
    cb.addEventListener('change', () => { lab.classList.toggle('sel', cb.checked); saveDraft(); });
    const av = ce('span', 'ac-avatar', initials(a.name));
    const nm = ce('span', '', a.name);
    const rl = ce('span', 'ac-role', a.role || (a.allowedTools && a.allowedTools.length ? a.allowedTools.length + ' 项工具' : '通用'));
    append(lab, cb, av, nm, rl); box.appendChild(lab);
  });
  $('btnWizardPlan').disabled = noAgents;
  renderWizardModes();
  updateWizardModeUi(false);
  renderWizardKbStats();
  renderWizardIntegration();
}

/* ---------- wizard mode picker & KB fusion ---------- */
function renderWizardModes() {
  const box = $('wModes'); if (!box) return; clear(box);
  const cur = modeSpec(S.wizardMode).id;
  (S.modes && S.modes.length ? S.modes : MODE_FALLBACK).forEach(sp => {
    const card = ce('button', 'mode-card ' + modeColorClass(sp) + (sp.id === cur ? ' sel' : ''));
    card.type = 'button'; card.setAttribute('role', 'radio'); card.setAttribute('aria-checked', sp.id === cur ? 'true' : 'false');
    const top = ce('div', 'mode-card-top');
    top.appendChild(ce('span', 'mode-ico', sp.icon || '✦'));
    top.appendChild(ce('span', 'mode-name', sp.name));
    if (sp.id === cur) top.appendChild(ce('span', 'mode-check', '✓'));
    card.appendChild(top);
    card.appendChild(ce('div', 'mode-tagline', sp.tagline || ''));
    const chips = ce('div', 'mode-chips');
    chips.appendChild(ce('span', 'mode-mini', '战略：' + (sp.strategyOwner || '—')));
    chips.appendChild(ce('span', 'mode-mini', sp.defaultAutoApprove ? '计划自动批准' : '人工审批'));
    chips.appendChild(ce('span', 'mode-mini', sp.defaultAutoReplan ? '自动复盘' : '手动复盘'));
    card.appendChild(chips);
    card.onclick = () => setWizardMode(sp.id, true);
    box.appendChild(card);
  });
}
function updateWizardModeUi(applyDefaults) {
  const sp = modeSpec(S.wizardMode);
  const hint = $('wModeHint'); if (hint) hint.textContent = sp.tagline + '。' + (sp.description || '');
  const btnPlan = $('btnWizardPlan');
  if (btnPlan && !btnPlan.disabled) {
    btnPlan.textContent = sp.id === 'ai_ceo' ? '🚀 让 AI CEO 规划并开工' : sp.id === 'advisor' ? '🧭 让 AI 幕僚输出战略建议' : sp.id === 'human_ceo' ? '👑 让幕僚团队拆解执行计划' : '🤝 让联合 CEO 提交战略草案';
  }
  const row = $('wModes'); if (row) row.querySelectorAll('.mode-card').forEach(c => { const on = c.classList.contains('sel'); c.setAttribute('aria-checked', on ? 'true' : 'false'); });
}
function setWizardMode(mode, applyDefaults) {
  S.wizardMode = modeSpec(mode).id;
  try { localStorage.setItem('tm-org-mode', S.wizardMode); } catch (_) {}
  const sp = modeSpec(S.wizardMode);
  if (applyDefaults) {
    $('wAutoApprove').checked = !!sp.defaultAutoApprove;
    $('wAutoReplan').checked = !!sp.defaultAutoReplan;
  }
  renderWizardModes();
  updateWizardModeUi(applyDefaults);
  saveDraft();
}
function syncWizardKbFromKb() {
  if (!S.kb) return;
  $('wKbEnabled').checked = S.kb.enabled !== false;
  $('wKbDoc').checked = S.kb.autoDoc !== false;
  $('wKbMindmap').checked = S.kb.autoMindmap !== false;
  $('wKbShared').checked = S.kb.autoShared !== false;
  $('wKbAutoRow').classList.toggle('dim', !$('wKbEnabled').checked);
}
function renderWizardKbStats() {
  const el = $('wKbStats'); if (!el) return;
  if (!S.kb) { el.textContent = '规划后自动统计知识库来源'; return; }
  const st = S.kb.stats || {};
  el.textContent = '当前索引：' + (st.sources || 0) + ' 个来源 · ' + (st.docs || 0) + ' 份文档 · ' + (st.chunks || 0) + ' 个分块 · ' + fmtBytes(st.bytes || 0);
}
function saveDraft() {
  if (S.wizardReplan) return;
  try {
    localStorage.setItem('tm-org-goal-draft', $('wGoal').value);
    localStorage.setItem('tm-org-charter-draft', $('wCharter').value);
    localStorage.setItem('tm-org-instr-draft', $('wInstruction').value);
    localStorage.setItem('tm-org-draft-ceo', $('wCeo').value);
    const ids = Array.from(document.querySelectorAll('#wAgents input:checked')).map(x => x.value);
    localStorage.setItem('tm-org-draft-agents', JSON.stringify(ids));
    localStorage.setItem('tm-org-mode', S.wizardMode);
  } catch (_) {}
}
function restoreDraft() {
  try {
    $('wGoal').value = localStorage.getItem('tm-org-goal-draft') || '';
    $('wCharter').value = localStorage.getItem('tm-org-charter-draft') || '';
    $('wInstruction').value = localStorage.getItem('tm-org-instr-draft') || '';
    $('wAutoApprove').checked = false;
    $('wAutoReplan').checked = true;
    const m = localStorage.getItem('tm-org-mode') || 'co_ceo';
    S.wizardMode = modeSpec(m).id;
  } catch (_) { S.wizardMode = 'co_ceo'; }
}
async function submitWizard() {
  const goal = $('wGoal').value.trim();
  if (!goal) { toast('请先写清目标', 'warn'); $('wGoal').focus(); return; }
  const ceo = $('wCeo').value;
  const agentIds = Array.from(document.querySelectorAll('#wAgents input:checked')).map(x => x.value);
  if (!S.agents.length) { toast('请先配置智能体', 'warn'); return; }
  if (!agentIds.length) { toast('至少选择一个参与智能体', 'warn'); return; }
  const payload = {
    goal, mode: S.wizardMode, ceoAgentId: ceo, agentIds,
    instruction: $('wInstruction').value.trim(), charter: $('wCharter').value.trim(),
    autoApprove: $('wAutoApprove').checked, autoReplan: $('wAutoReplan').checked
  };
  const b = $('btnWizardPlan'); b.disabled = true; b.textContent = '正在融合知识库并让 CEO 规划…';
  S.busy = true; startRunUi('正在保存知识库融合设置，CEO 智能体正在拆解目标、组建部门、生成 OKR 与任务链…');
  try {
    const kbPayload = { enabled: $('wKbEnabled').checked, autoDoc: $('wKbDoc').checked, autoMindmap: $('wKbMindmap').checked, autoShared: $('wKbShared').checked };
    try { const kr = await api('/api/projects/' + S.pid + '/kb/settings', 'PUT', kbPayload); S.kb = kr.kb || S.kb; } catch (ke) { toast('知识库设置保存失败，将继续规划：' + ke.message, 'warn'); }
    const r = await api('/api/projects/' + S.pid + '/org/plan', 'POST', payload);
    S.org = r.org || null;
    try {
      if (!S.wizardReplan) { localStorage.removeItem('tm-org-goal-draft'); }
      localStorage.removeItem('tm-org-charter-draft'); localStorage.removeItem('tm-org-instruction-draft');
    } catch (_) {}
    const verb = S.wizardReplan ? '已重新规划' : '规划完成';
    toast(verb + '：' + (S.org ? (S.org.departments || []).length + ' 个部门 · ' + (S.org.tasks || []).length + ' 个任务' : ''), 'ok');
    S.tab = 'overview';
    S.wizardReplan = false;
    showApp(); renderAll(); managePolling();
  } catch (e) {
    toast('规划失败：' + e.message, 'err');
    b.disabled = false; updateWizardModeUi(false);
  } finally {
    S.busy = false; stopRunUi();
  }
}

/* ---------- run banner / elapsed ---------- */
function startRunUi(text) {
  S.runStart = Date.now(); S.runText = text;
  const bn = $('runBanner'); bn.classList.remove('hidden');
  $('runBannerText').textContent = text;
  $('runElapsed').textContent = '0s';
  if (S.elapsedTimer) clearInterval(S.elapsedTimer);
  S.elapsedTimer = setInterval(() => {
    const sec = Math.floor((Date.now() - S.runStart) / 1000);
    $('runElapsed').textContent = sec < 60 ? sec + 's' : Math.floor(sec / 60) + 'm ' + (sec % 60) + 's';
  }, 500);
}
function stopRunUi() {
  if (S.elapsedTimer) { clearInterval(S.elapsedTimer); S.elapsedTimer = null; }
  $('runBanner').classList.add('hidden');
  if (S.busy && S.org && S.org.running) {
    S.runStart = Date.now();
    startRunUi('协作周期正在运行，实时同步任务与产物…');
  }
}

/* ---------- actions ---------- */
async function orgAction(text, fn) {
  if (S.busy) return;
  S.busy = true; startRunUi(text);
  try {
    const res = await fn();
    if (res && res.toast) toast(res.toast, res.kind || 'ok');
  } catch (e) { toast(e.message || String(e), 'err'); }
  finally {
    try { const r = await api('/api/projects/' + S.pid + '/org'); S.org = r.org || null; } catch (_) {}
    S.busy = false; stopRunUi();
    if (S.org) { showApp(); renderAll(); } else { showWizard(false); }
    managePolling();
  }
}
function doApprove() {
  orgAction('正在审批计划并进入执行阶段…', async () => {
    await api('/api/projects/' + S.pid + '/org/approve', 'POST', {});
    return { toast: '已审批通过，协作组织正式开工。运行一轮周期即可开始执行。' };
  });
}
function doCycle() {
  const parallel = Number(($('parallelSel') && $('parallelSel').value) || 3);
  orgAction('正在运行协作周期：并行执行就绪任务 → 写共享产物 → 复核 → 计分…', async () => {
    const r = await api('/api/projects/' + S.pid + '/org/cycle', 'POST', { parallel });
    const c = r.cycle || {};
    let msg = '第 ' + (c.number || '?') + ' 轮结束：' + (c.note || '周期完成');
    if (c.replanNote) msg += ' · ' + String(c.replanNote).slice(0, 80);
    return { toast: msg, kind: c.failed ? 'warn' : 'ok' };
  });
}
function doAutoCycle() {
  const sp = currentMode();
  if (!sp.autoRunAllowed) { toast('当前协作模式不支持自动连续推进', 'warn'); return; }
  const maxCycles = sp.maxAutoCycles || 3;
  const parallel = Number(($('parallelSel') && $('parallelSel').value) || 3);
  orgAction('AI CEO 正在自动连续推进（最多 ' + maxCycles + ' 轮，遇人工关口 / 失败 / 暂停即停）…', async () => {
    const r = await api('/api/projects/' + S.pid + '/org/cycle', 'POST', { parallel, autoContinue: true, maxCycles });
    const n = (r.cycles || []).length;
    const last = r.cycle || {};
    return { toast: 'AI CEO 自动推进结束：共运行 ' + n + ' 轮 · 第 ' + (last.number || '?') + ' 轮：' + (last.note || '完成'), kind: last.failed ? 'warn' : 'ok' };
  });
}
function doPause() {
  orgAction('正在暂停…', async () => { await api('/api/projects/' + S.pid + '/org/pause', 'POST', {}); return { toast: '已暂停协作组织。' }; });
}
function doResume() {
  orgAction('正在恢复…', async () => { await api('/api/projects/' + S.pid + '/org/resume', 'POST', {}); return { toast: '已恢复执行。' }; });
}
function doDirective(text, clearFn) {
  text = (text || '').trim();
  if (!text) { toast('请填写指令内容', 'warn'); return; }
  orgAction('正在发送人类指令…', async () => {
    await api('/api/projects/' + S.pid + '/org/directives', 'POST', { text });
    if (clearFn) clearFn();
    return { toast: '指令已写入协作群，下一轮 Worker 与 CEO 复盘会遵守。' };
  });
}
function doDecide(decId, choice, note) {
  if (!choice) { toast('请选择一个决策选项', 'warn'); return; }
  orgAction('正在提交人类决策…', async () => {
    await api('/api/projects/' + S.pid + '/org/decisions/' + encodeURIComponent(decId), 'POST', { choice, note: note || '' });
    return { toast: '人类决策已提交：' + choice + '。运行下一轮周期即可按决策执行。' };
  });
}

/* ---------- render orchestration ---------- */
function renderAll() {
  if (!S.org) return;
  renderSide();
  renderHero();
  renderOverview();
  renderOKR();
  renderTasks();
  renderHuman();
  renderArtifacts();
  renderScore();
  renderCycles();
  renderKB();
  renderIntegrations();
  applyTab();
}
function switchTab(tab) {
  S.tab = tab || 'overview';
  try { localStorage.setItem('tm-org-tab', S.tab); } catch (_) {}
  applyTab();
  ensureTabData(S.tab);
  const bar = $('tabsBar'); if (bar) bar.scrollIntoView({ block: 'nearest' });
}
function ensureTabData(tab) {
  if (tab === 'kb') {
    if (!S.kb && !S.kbLoading) loadKB(false).then(() => { if (S.tab === 'kb') renderAll(); });
  } else if (tab === 'integrations') {
    if (!S.integrations && !S.integrationsLoading) loadIntegrations().then(() => { if (S.tab === 'integrations') renderIntegrations(); renderWizardIntegration(); });
  }
}
function applyTab() {
  document.querySelectorAll('#sideTabs .side-tab').forEach(b => b.classList.toggle('active', b.dataset.tab === S.tab));
  document.querySelectorAll('#tabsBar .tab-btn').forEach(b => b.classList.toggle('active', b.dataset.tab === S.tab));
  document.querySelectorAll('.tab-panel').forEach(p => p.classList.toggle('active', p.id === 'panel-' + S.tab));
}

function taskCounts() {
  const o = S.org || {}; const tasks = o.tasks || [];
  const c = { total: tasks.length, done: 0, ready: 0, pending: 0, running: 0, needs_human: 0, failed: 0, blocked: 0, skipped: 0 };
  tasks.forEach(t => { c[t.status] = (c[t.status] || 0) + 1; });
  return c;
}
function pendingDecisions() { return ((S.org && S.org.decisions) || []).filter(d => d.status === 'pending'); }
function avgOKRProgress() {
  const objs = (S.org && S.org.objectives) || [];
  if (!objs.length) return 0;
  return Math.round(objs.reduce((a, x) => a + (x.progress || 0), 0) / objs.length);
}
function totalValuePoints() { return ((S.org && S.org.scorecards) || []).reduce((a, s) => a + (s.valuePoints || 0), 0); }

function renderSide() {
  const o = S.org; if (!o) return;
  const c = taskCounts();
  $('badgeOkr').textContent = (o.objectives || []).length ? avgOKRProgress() + '%' : '';
  $('badgeTasks').textContent = c.done + '/' + c.total;
  const pd = pendingDecisions().length;
  $('badgeHuman').textContent = pd ? String(pd) : '';
  $('badgeHuman').classList.toggle('warn', pd > 0);
  $('badgeArtifacts').textContent = (o.artifacts || []).length || '';
  $('tabDotHuman').classList.toggle('hidden', pd === 0);
  const mini = $('sideMiniBody'); clear(mini);
  const ph = PHASE[o.phase] || { label: o.phase, cls: '' };
  const row1 = ce('div', 'mini-row'); append(row1, ce('b', '', ph.label), ce('span', 'small', '第 ' + ((o.cycleCount || 0)) + ' 轮'));
  mini.appendChild(row1);
  const bar = ce('div', 'dept-progress'); const fill = ce('i'); fill.style.width = (c.total ? Math.round(c.done * 100 / c.total) : 0) + '%'; bar.appendChild(fill); mini.appendChild(bar);
  mini.appendChild(ce('div', 'small', '任务 ' + c.done + '/' + c.total + ' 完成 · 产物 ' + (o.artifacts || []).length));
  const lastSc = (o.scorecards || []).slice(-1)[0];
  if (lastSc) mini.appendChild(ce('div', 'small', '上轮价值点 ' + (lastSc.valuePoints || 0) + ' · 每千 Token ' + (lastSc.valuePer1kTokens || 0)));
  if (pd) { const hint = ce('div', 'small', '⚠ 有 ' + pd + ' 项人工决策等你拍板'); hint.style.color = 'var(--warn)'; mini.appendChild(hint); }
}

function renderHero() {
  const o = S.org; const hero = $('goalHero'); clear(hero);
  const sp = currentMode();
  const ph = PHASE[o.phase] || { label: o.phase, cls: '', hint: '' };
  const dis = S.busy || !!o.running;
  const top = ce('div', 'goal-top');
  const left = ce('div', 'goal-title-wrap');
  const kicker = ce('div', 'goal-kicker');
  kicker.appendChild(ce('span', 'phase-badge ' + ph.cls, ph.label));
  const modeBadge = ce('button', 'mode-badge ' + modeColorClass(sp), (sp.icon || '✦') + ' ' + sp.name + ' ⇄');
  modeBadge.type = 'button'; modeBadge.title = '切换协作模式'; modeBadge.disabled = dis; modeBadge.onclick = openModeModal;
  kicker.appendChild(modeBadge);
  kicker.appendChild(ce('span', 'badge', sp.ceoRole + ' · ' + agentName(o.ceoAgentId)));
  if (o.autoReplan) kicker.appendChild(ce('span', 'badge purple', '自动复盘开'));
  if (o.autoApprove) kicker.appendChild(ce('span', 'badge info', '计划自动审批'));
  if (o.phase === 'awaiting_approval') kicker.appendChild(ce('span', 'badge warn', '待你确认'));
  left.appendChild(kicker);
  left.appendChild(ce('h1', 'goal-title', o.goal || '未命名目标'));
  if (o.planSummary) left.appendChild(ce('p', 'goal-summary', o.planSummary));
  if (o.charter) left.appendChild(ce('div', 'goal-charter', '组织章程：' + o.charter));
  const meta = ce('div', 'goal-meta');
  meta.appendChild(ce('span', 'meta-chip', '◷ ' + ph.hint));
  meta.appendChild(ce('span', 'meta-chip', '部门 ' + (o.departments || []).length + ' · OKR ' + (o.objectives || []).length + ' · 任务 ' + (o.tasks || []).length));
  meta.appendChild(ce('span', 'meta-chip', 'Token 输入 ' + fmtNum(o.tokensIn) + ' / 输出 ' + fmtNum(o.tokensOut)));
  meta.appendChild(ce('span', 'meta-chip', '最近更新 ' + fmtTime(o.updatedAt)));
  if (o.syncError) { const e = ce('span', 'meta-chip', '⚠ 导图同步：' + o.syncError); e.style.color = 'var(--warn)'; meta.appendChild(e); }
  left.appendChild(meta);
  top.appendChild(left);

  const actions = ce('div', 'goal-actions');
  const mk = (label, cls, fn) => { const b = btn(label, cls, fn); b.disabled = dis; return b; };
  if (o.phase === 'awaiting_approval') {
    actions.appendChild(mk('✓ 审批通过并开工', 'btn-primary', doApprove));
  } else if (o.phase === 'active') {
    const pw = ce('span', 'parallel-wrap'); pw.appendChild(document.createTextNode('并行'));
    const sel = ce('select'); sel.id = 'parallelSel';
    [2, 3, 4, 6].forEach(n => { const op = ce('option', '', String(n)); op.value = String(n); if (n === 3) op.selected = true; sel.appendChild(op); });
    sel.disabled = dis; pw.appendChild(sel); actions.appendChild(pw);
    actions.appendChild(mk(o.running ? '⏳ 周期运行中…' : '▶ 运行一轮周期', 'btn-primary', doCycle));
    if (sp.autoRunAllowed) { const ab = mk(o.running ? '⏳ 自动推进中…' : '⚡ 自动连续推进', 'btn-soft', doAutoCycle); ab.title = 'AI CEO 自动连续推进最多 ' + (sp.maxAutoCycles || 3) + ' 轮；遇人工关口、失败、暂停或完成即停'; actions.appendChild(ab); }
    actions.appendChild(mk('🧠 CEO 复盘', 'btn-soft', openReplanModal));
    actions.appendChild(mk('⏸ 暂停', 'btn', doPause));
  } else if (o.phase === 'paused') {
    actions.appendChild(mk('▶ 恢复执行', 'btn-primary', doResume));
  } else if (o.phase === 'completed') {
    actions.appendChild(mk('🧠 CEO 复盘追加任务', 'btn-primary', openReplanModal));
  }
  if (o.phase !== 'awaiting_approval') actions.appendChild(mk('↻ 重新规划', 'btn-ghost', () => showWizard(true)));
  actions.appendChild(mk('重置组织', 'btn-danger', openResetModal));
  top.appendChild(actions);
  hero.appendChild(top);

  const banner = ce('div', 'mode-banner ' + modeColorClass(sp));
  banner.appendChild(ce('div', 'mode-banner-ico', sp.icon || '✦'));
  const bm = ce('div', 'mode-banner-main');
  bm.appendChild(ce('div', 'mode-banner-title', sp.name + ' · ' + (sp.tagline || '')));
  bm.appendChild(ce('div', 'mode-banner-desc', sp.description || ''));
  const roles = ce('div', 'mode-banner-roles');
  [['战略', sp.strategyOwner], ['拍板', sp.decisionOwner], ['AI 角色', sp.ceoRole], ['人类席位', sp.humanRole]].forEach(([k, v]) => { if (v) roles.appendChild(ce('span', 'role-pill', k + '：' + v)); });
  if (sp.autoRunAllowed) roles.appendChild(ce('span', 'role-pill strong', '⚡ 可自动连续推进最多 ' + (sp.maxAutoCycles || 3) + ' 轮'));
  bm.appendChild(roles);
  banner.appendChild(bm);
  const sw = mk('⇄ 切换模式', 'btn-sm btn-soft', openModeModal);
  banner.appendChild(sw);
  hero.appendChild(banner);

  const c = taskCounts();
  const stats = ce('div', 'stats-grid');
  const addStat = (val, label, cls) => { const s = ce('div', 'stat'); s.appendChild(ce('div', 'stat-val ' + (cls || ''), val)); s.appendChild(ce('div', 'stat-label', label)); stats.appendChild(s); };
  addStat(String((o.departments || []).length), '动态部门 · 池内 ' + (o.agentPool || []).length + ' 个智能体');
  addStat(avgOKRProgress() + '%', 'Agential OKR 平均进度', 'accent');
  addStat(c.done + '/' + c.total, '任务完成 · 待人工 ' + c.needs_human, c.done === c.total && c.total ? 'ok' : '');
  addStat(String(pendingDecisions().length), '待你拍板的人类决策', pendingDecisions().length ? 'warn' : '');
  addStat(String((o.artifacts || []).length), '共享产物 · 证据可下载');
  const scs = o.scorecards || []; const last = scs[scs.length - 1];
  addStat(String(totalValuePoints()), '累计价值点 · 每千 Token ' + (last ? (last.valuePer1kTokens || 0) : 0), 'ok');
  hero.appendChild(stats);
}

/* ---------- overview ---------- */
function renderOverview() {
  const o = S.org; const p = $('panel-overview'); clear(p);
  const head = ce('div', 'section-head');
  const hd = ce('div'); hd.appendChild(ce('h2', '', '组织架构')); hd.appendChild(ce('p', '', 'CEO 智能体按需动态组建部门；每个部门是上下文隔离边界，跨部门只通过共享文件系统交接产物。'));
  head.appendChild(hd);
  const mapA = ce('a', 'btn btn-sm btn-soft', '⌘ 在思维导图中查看'); mapA.href = '/?project=' + encodeURIComponent(S.pid); head.appendChild(mapA);
  p.appendChild(head);

  const chart = ce('div', 'orgchart');
  const sp = currentMode();
  const humanSeat = ce('div', 'human-ceo-node ' + modeColorClass(sp));
  humanSeat.appendChild(ce('div', 'ceo-avatar human', '你'));
  const hsi = ce('div', 'ceo-info');
  const hsn = ce('div', 'ceo-name'); append(hsn, document.createTextNode(sp.humanRole || '人类决策者'), ce('span', 'ceo-tag human-tag', '人类指挥席'));
  hsi.appendChild(hsn);
  hsi.appendChild(ce('div', 'ceo-sub', '审批计划 · 人工关口拍板 · 注入指令 · 改派 / 接管任务' + (sp.id === 'ai_ceo' ? ' · 日常经营由 AI CEO 自主推进' : '')));
  append(humanSeat, hsi); chart.appendChild(humanSeat);
  chart.appendChild(ce('div', 'connector-v'));
  const ceo = ce('div', 'ceo-card');
  ceo.appendChild(ce('div', 'ceo-avatar', initials(agentName(o.ceoAgentId))));
  const ci = ce('div', 'ceo-info');
  const cn = ce('div', 'ceo-name'); append(cn, document.createTextNode(agentName(o.ceoAgentId)), ce('span', 'ceo-tag', sp.ceoRole || 'CEO 智能体'));
  ci.appendChild(cn);
  ci.appendChild(ce('div', 'ceo-sub', sp.tagline + ' · ' + ((o.cycles || []).length) + ' 轮周期 · 全局上下文'));
  ceo.appendChild(ci); chart.appendChild(ceo);
  chart.appendChild(ce('div', 'connector-v'));
  const grid = ce('div', 'dept-grid');
  (o.departments || []).forEach(d => {
    const tasks = (o.tasks || []).filter(t => t.departmentId === d.id);
    const done = tasks.filter(t => t.status === 'done' || t.status === 'skipped').length;
    const pct = tasks.length ? Math.round(done * 100 / tasks.length) : 0;
    const card = ce('div', 'dept-card'); card.title = '点击查看该部门任务';
    card.onclick = () => { S.filter.dept = d.id; S.filter.status = 'all'; switchTab('tasks'); renderTasks(); };
    const dh = ce('div', 'dept-head'); dh.appendChild(ce('div', 'dept-name', '▣ ' + d.name));
    const stBadge = d.status === 'done' ? 'ok' : d.status === 'active' ? 'info' : d.status === 'paused' ? '' : 'warn';
    dh.appendChild(ce('span', 'badge ' + stBadge, { done: '已完成', active: '推进中', paused: '已暂停', pending: '待启动' }[d.status] || d.status || '待启动'));
    card.appendChild(dh);
    card.appendChild(ce('div', 'dept-mission', d.mission || '（未填写部门使命）'));
    const pr = ce('div', 'dept-progress'); const fill = ce('i'); fill.style.width = pct + '%'; pr.appendChild(fill); card.appendChild(pr);
    const ppl = ce('div', 'dept-people');
    const leadRow = ce('div', 'person-row');
    append(leadRow, ce('span', 'avatar lead', initials(agentName(d.leadAgentId))), ce('span', 'person-name', agentName(d.leadAgentId)), ce('span', 'person-role', 'Lead · 负责人'));
    ppl.appendChild(leadRow);
    (d.workerAgentIds || []).filter(id => id !== d.leadAgentId).forEach(id => {
      const wr = ce('div', 'person-row');
      append(wr, ce('span', 'avatar worker', initials(agentName(id))), ce('span', 'person-name', agentName(id)), ce('span', 'person-role', 'Worker · 成员'));
      ppl.appendChild(wr);
    });
    card.appendChild(ppl);
    const tags = ce('div', 'dept-tags');
    tags.appendChild(ce('span', 'tag ctx', '◈ 上下文隔离'));
    (d.tools || []).slice(0, 4).forEach(t => tags.appendChild(ce('span', 'tag tool', t)));
    if ((d.tools || []).length > 4) tags.appendChild(ce('span', 'tag', '+' + ((d.tools || []).length - 4)));
    card.appendChild(tags);
    const foot = ce('div', 'dept-foot');
    append(foot, ce('span', '', '任务 ' + done + '/' + tasks.length + ' 完成 · 进度 ' + pct + '%'), ce('span', '', '查看任务 →'));
    card.appendChild(foot);
    grid.appendChild(card);
  });
  chart.appendChild(grid);
  p.appendChild(chart);

  const og = ce('div', 'overview-grid');
  // 左：最近周期
  const leftCol = ce('div', 'panel-stack');
  const cyCard = ce('div', 'card');
  const ch = ce('div', 'card-head'); ch.appendChild(ce('h2', '', '最近周期与复盘')); ch.appendChild(btn('查看全部周期', 'btn-sm btn-ghost', () => switchTab('cycles'))); cyCard.appendChild(ch);
  const cycles = (o.cycles || []).slice(-3).reverse();
  if (!cycles.length) cyCard.appendChild(ce('div', 'empty-card', '还没有运行过周期。审批通过后点击「运行一轮周期」，Worker 会在隔离上下文里并行执行并提交证据。'));
  else {
    const list = ce('div', 'timeline-mini');
    cycles.forEach(c => {
      const it = ce('div', 'tl-mini-item');
      const dot = ce('span', 'tl-dot ' + (c.status === 'failed' ? 'human' : 'cycle'));
      const main = ce('div', 'tl-mini-main');
      const t = ce('div', 'tl-mini-text'); t.appendChild(ce('b', '', '第 ' + c.number + ' 轮 · ')); t.appendChild(document.createTextNode(c.note || '周期结束'));
      main.appendChild(t);
      if (c.replanNote) { const r = ce('div', 'cycle-replan', c.replanNote); main.appendChild(r); }
      main.appendChild(ce('div', 'tl-mini-time', fmtTime(c.finishedAt || c.startedAt) + ' · 完成 ' + (c.done || 0) + ' · 失败 ' + (c.failed || 0) + ' · 价值点 ' + (c.valuePoints || 0)));
      append(it, dot, main); list.appendChild(it);
    });
    cyCard.appendChild(list);
  }
  leftCol.appendChild(cyCard);

  // 左：人类指令速发 + 最近指令
  const dirCard = ce('div', 'card');
  const dh = ce('div', 'card-head'); dh.appendChild(ce('h2', '', '向协作组织下达人类指令')); dh.appendChild(ce('span', 'muted small', '最高优先级，下一轮 Worker 与 CEO 复盘都会遵守')); dirCard.appendChild(dh);
  const qd = ce('div', 'quick-directive');
  const ta = ce('textarea'); ta.rows = 2; ta.placeholder = '例如：优先验证跨客户端方案，结论必须附来源；预算敏感，最多追加 2 个任务。';
  const send = btn('发送指令', 'btn-primary', () => doDirective(ta.value, () => { ta.value = ''; }));
  if (S.org.phase === 'awaiting_approval') send.disabled = true;
  append(qd, ta, send); dirCard.appendChild(qd);
  const dirs = (o.directives || []).slice(-3).reverse();
  if (dirs.length) {
    const dl = ce('div', 'directive-list');
    dirs.forEach(d => {
      const it = ce('div', 'directive-item' + (!d.consumed ? ' unconsumed' : ''));
      it.appendChild(ce('div', 'directive-text', d.text));
      const m = ce('div', 'dir-meta'); m.appendChild(ce('span', 'badge ' + (d.consumed ? '' : 'info'), d.consumed ? '已纳入第 ' + (d.consumedCycle || '?') + ' 轮复盘' : '待下一轮执行')); m.appendChild(ce('span', '', (d.by || '人类') + ' · ' + fmtTime(d.at)));
      it.appendChild(m); dl.appendChild(it);
    });
    dirCard.appendChild(dl);
  }
  leftCol.appendChild(dirCard);
  og.appendChild(leftCol);

  // 右列：人类提醒 / 共享产物 / 章程
  const rightCol = ce('div', 'panel-stack');
  const pd = pendingDecisions();
  if (pd.length) {
    const wc = ce('div', 'card');
    const wh = ce('div', 'card-head'); wh.appendChild(ce('h2', '', '✋ 需要你拍板')); wh.appendChild(ce('span', 'badge warn', pd.length + ' 项待决策')); wc.appendChild(wh);
    wc.appendChild(ce('p', 'muted small', '人工关口任务会停在这里，等待你的选择与备注。决策提交后，下一轮周期会带着你的决定继续执行。'));
    const go = btn('前往人类协同', 'btn-soft', () => switchTab('human')); wc.appendChild(go);
    rightCol.appendChild(wc);
  }
  const artCard = ce('div', 'card');
  const ah = ce('div', 'card-head'); ah.appendChild(ce('h2', '', '最新共享产物')); ah.appendChild(btn('全部产物', 'btn-sm btn-ghost', () => switchTab('artifacts'))); artCard.appendChild(ah);
  const arts = (o.artifacts || []).slice(-3).reverse();
  if (!arts.length) artCard.appendChild(ce('div', 'empty-card', 'Worker 会通过 tm.shared_write 把交付物写入共享文件系统，并在这里登记为可下载产物。'));
  else {
    const al = ce('div', 'directive-list');
    arts.forEach(a => {
      const it = ce('div', 'directive-item');
      const tt = ce('div', 'directive-text'); tt.appendChild(ce('b', '', a.name)); it.appendChild(tt);
      const meta = ce('div', 'dir-meta'); meta.appendChild(ce('span', '', fmtBytes(a.size) + ' · ' + fmtTime(a.at))); meta.appendChild(btn('下载', 'btn-sm btn-soft', (ev) => { ev.stopPropagation(); downloadArtifact(a); }));
      it.appendChild(meta); al.appendChild(it);
    });
    artCard.appendChild(al);
  }
  rightCol.appendChild(artCard);
  if (o.charter) {
    const cc = ce('div', 'card');
    cc.appendChild(ce('div', 'card-head')).appendChild(ce('h2', '', '组织章程'));
    cc.appendChild(ce('p', 'muted small', o.charter)).style.whiteSpace = 'pre-wrap';
    rightCol.appendChild(cc);
  }
  og.appendChild(rightCol);
  p.appendChild(og);
}

/* ---------- OKR ---------- */
function renderOKR() {
  const o = S.org; const p = $('panel-okr'); clear(p);
  const head = ce('div', 'section-head');
  const hd = ce('div'); hd.appendChild(ce('h2', '', 'Agential OKR')); hd.appendChild(ce('p', '', '目标与关键结果由可验证任务完成度实时推导；任务完成且证据通过，KR 与 Objective 自动推进。'));
  head.appendChild(hd); p.appendChild(head);
  const objs = o.objectives || [];
  if (!objs.length) { p.appendChild(ce('div', 'empty-card', '暂无 OKR。')); return; }
  const depts = o.departments || [];
  depts.forEach(d => {
    const list = objs.filter(x => x.departmentId === d.id);
    if (!list.length) return;
    const block = ce('div', 'okr-dept-block');
    block.appendChild(ce('div', 'okr-dept-title', d.name + ' · ' + list.length + ' 个 Objective'));
    const cards = ce('div', 'okr-cards');
    list.forEach(ob => {
      const prog = ob.progress || 0;
      const card = ce('div', 'okr-card');
      const oh = ce('div', 'okr-head');
      const tl = ce('div'); tl.appendChild(ce('div', 'okr-title', ob.title)); if (ob.why) tl.appendChild(ce('div', 'okr-why', ob.why));
      oh.appendChild(tl);
      oh.appendChild(ce('span', 'badge ' + (ob.status === 'done' ? 'ok' : ob.status === 'active' ? 'info' : ''), { done: '已达成', active: '推进中', pending: '未开始' }[ob.status] || ob.status || '未开始'));
      card.appendChild(oh);
      const pw = ce('div', 'okr-progress-wrap');
      const ring = ce('div', 'ring' + (prog >= 100 ? ' done' : '')); ring.style.setProperty('--p', String(prog)); ring.appendChild(ce('span', '', prog + '%')); pw.appendChild(ring);
      const bar = ce('div', 'progress-bar' + (prog >= 100 ? ' done' : '')); const fill = ce('i'); fill.style.width = prog + '%'; bar.appendChild(fill); pw.appendChild(bar);
      card.appendChild(pw);
      const kl = ce('div', 'kr-list');
      (ob.keyResults || []).forEach(kr => {
        const row = ce('div', 'kr-row');
        row.appendChild(ce('span', 'kr-dot ' + (kr.status || 'pending')));
        const km = ce('div', 'kr-main');
        km.appendChild(ce('div', 'kr-title', kr.title));
        km.appendChild(ce('div', 'kr-meta', '指标：' + (kr.metric || '—') + ' · 当前 ' + (kr.current !== undefined ? kr.current : 0) + ' / 目标 ' + (kr.target || '—') + (kr.numeric ? ' · 数值由任务完成度推导' : '')));
        row.appendChild(km);
        row.appendChild(ce('span', 'kr-target', { done: '✓ 达成', on_track: '进行中', pending: '待推进' }[kr.status] || kr.status || ''));
        kl.appendChild(row);
      });
      card.appendChild(kl);
      card.appendChild(ce('div', 'kr-foot', '进度由该 Objective 下属任务的实际完成情况推导（含人工接管与人工决策）。'));
      cards.appendChild(card);
    });
    block.appendChild(cards); p.appendChild(block);
  });
  const orphan = objs.filter(x => !depts.find(d => d.id === x.departmentId));
  if (orphan.length) p.appendChild(ce('div', 'empty-card', '另有 ' + orphan.length + ' 个 Objective 未关联到有效部门。'));
}

/* ---------- tasks ---------- */
function sortTasks(tasks) {
  return tasks.slice().sort((a, b) => {
    const sa = STATUS_ORDER[a.status] === undefined ? 9 : STATUS_ORDER[a.status];
    const sb = STATUS_ORDER[b.status] === undefined ? 9 : STATUS_ORDER[b.status];
    if (sa !== sb) return sa - sb;
    const pa = a.priority || 2, pb = b.priority || 2;
    if (pa !== pb) return pa - pb;
    return String(a.createdAt || '').localeCompare(String(b.createdAt || ''));
  });
}
function renderTasks() {
  const o = S.org; const p = $('panel-tasks'); clear(p);
  const head = ce('div', 'section-head');
  const hd = ce('div'); hd.appendChild(ce('h2', '', '任务链与证据')); hd.appendChild(ce('p', '', '就绪任务并行执行；失败按最大尝试次数重试；每条任务必须有输出、共享产物与复核/校验证据。'));
  head.appendChild(hd); p.appendChild(head);

  const bar = ce('div', 'tasks-toolbar');
  const fs = ce('select'); fs.setAttribute('aria-label', '按状态筛选');
  [['all', '全部状态'], ['ready', '就绪'], ['running', '执行中'], ['needs_human', '待人类决策'], ['done', '已完成'], ['failed', '失败'], ['pending', '等待依赖'], ['blocked', '已阻塞']].forEach(([v, l]) => { const op = ce('option', '', l); op.value = v; if (S.filter.status === v) op.selected = true; fs.appendChild(op); });
  fs.onchange = () => { S.filter.status = fs.value; renderTasks(); };
  const fd = ce('select'); fd.setAttribute('aria-label', '按部门筛选');
  { const op = ce('option', '', '全部部门'); op.value = 'all'; fd.appendChild(op); }
  (o.departments || []).forEach(d => { const op = ce('option', '', d.name); op.value = d.id; if (S.filter.dept === d.id) op.selected = true; fd.appendChild(op); });
  fd.onchange = () => { S.filter.dept = fd.value; renderTasks(); };
  append(bar, fs, fd);
  if (S.filter.dept !== 'all' || S.filter.status !== 'all') bar.appendChild(btn('清除筛选', 'btn-sm btn-ghost', () => { S.filter = { status: 'all', dept: 'all' }; renderTasks(); }));
  bar.appendChild(ce('span', 'spacer'));
  const tasksAll = o.tasks || [];
  const filtered = sortTasks(tasksAll.filter(t => (S.filter.status === 'all' || t.status === S.filter.status) && (S.filter.dept === 'all' || t.departmentId === S.filter.dept)));
  bar.appendChild(ce('span', 'muted small', '显示 ' + filtered.length + ' / ' + tasksAll.length + ' 个任务'));
  bar.appendChild(btn('↻ 刷新', 'btn-sm btn-ghost', () => refreshOrgSilent()));
  if (o.phase === 'active' && !o.running) bar.appendChild(btn('▶ 运行一轮', 'btn-sm btn-primary', doCycle));
  p.appendChild(bar);

  if (!filtered.length) { p.appendChild(ce('div', 'empty-card', tasksAll.length ? '当前筛选条件下没有任务。' : '还没有任务。')); return; }
  const list = ce('div', 'task-list');
  filtered.forEach(t => list.appendChild(buildTaskCard(t)));
  p.appendChild(list);
}
function priorityTag(pr) { return pr === 1 ? ['P1 最高', 'err'] : pr === 3 ? ['P3 普通', ''] : ['P2 较高', 'warn']; }
function buildProof(pf) {
  const row = ce('div', 'proof ' + (pf.passed ? 'pass' : 'fail'));
  row.appendChild(ce('span', 'proof-ico', pf.passed ? '✓' : '✕'));
  const main = ce('div', 'proof-main');
  const lab = ce('div', 'proof-label'); lab.appendChild(ce('b', '', (PROOF_KIND[pf.kind] || pf.kind || '证据') + ' · ' + (pf.label || '')));
  main.appendChild(lab);
  if (pf.note) main.appendChild(ce('div', 'proof-note', pf.note));
  if (pf.path) main.appendChild(ce('div', 'proof-note', '路径：' + pf.path));
  row.appendChild(main);
  return row;
}
function buildDecisionForm(dec, inline) {
  const wrap = ce('div', inline ? 'decision-inline' : 'decision-form');
  if (inline) wrap.appendChild(ce('div', 'decision-q', '✋ ' + (dec.question || '需要你的决策')));
  else if (dec.recommendation) wrap.appendChild(ce('div', 'decision-rec', 'CEO 建议：' + dec.recommendation));
  let choice = '';
  const opts = ce('div', 'option-row');
  (dec.options || ['批准执行', '暂缓']).forEach(op => {
    const b = ce('button', 'option-btn', op); b.type = 'button';
    b.onclick = () => { choice = op; opts.querySelectorAll('.option-btn').forEach(x => x.classList.toggle('sel', x === b)); };
    opts.appendChild(b);
  });
  wrap.appendChild(opts);
  const ta = ce('textarea'); ta.rows = inline ? 2 : 2; ta.placeholder = '补充你的备注 / 边界 / 要求（会注入任务上下文与复核要求）';
  wrap.appendChild(ta);
  const go = btn('提交人类决策', 'btn-primary btn-sm', () => doDecide(dec.id, choice, ta.value));
  if (S.busy) go.disabled = true;
  wrap.appendChild(go);
  return wrap;
}
function buildTaskCard(t) {
  const st = TASK_ST[t.status] || { label: t.status, cls: '', badge: '' };
  const card = ce('div', 'task-card ' + st.cls);
  const head = ce('div', 'task-head');
  const tw = ce('div', 'task-title-wrap');
  tw.appendChild(ce('div', 'task-title', t.title));
  const tags = ce('div', 'task-tags');
  tags.appendChild(ce('span', 'badge ' + st.badge, st.label));
  const [pl, pb] = priorityTag(t.priority); tags.appendChild(ce('span', 'badge ' + pb, pl));
  if (t.humanGate) tags.appendChild(ce('span', 'badge warn', '✋ 人工关口'));
  if (t.createdBy) tags.appendChild(ce('span', 'badge', t.createdBy));
  tags.appendChild(ce('span', 'badge', '尝试 ' + (t.attempts || 0) + '/' + (t.maxAttempts || 2)));
  if (t.reviewStatus === 'passed') tags.appendChild(ce('span', 'badge ok', '复核通过 ' + (t.reviewScore || '') + '分'));
  else if (t.reviewStatus === 'human') tags.appendChild(ce('span', 'badge purple', '人类接管交付'));
  else if (t.reviewStatus === 'auto_pass') tags.appendChild(ce('span', 'badge teal', '自动校验通过'));
  else if (t.reviewStatus === 'failed') tags.appendChild(ce('span', 'badge err', '复核未通过'));
  else if (t.reviewStatus === 'error') tags.appendChild(ce('span', 'badge err', '执行/复核异常'));
  tw.appendChild(tags);
  head.appendChild(tw);
  card.appendChild(head);
  if (t.description) card.appendChild(ce('div', 'task-desc', t.description));

  const meta = ce('div', 'task-meta');
  meta.appendChild(ce('span', '', '▣ ' + deptName(t.departmentId)));
  meta.appendChild(ce('span', '', '执行：' + agentName(t.assigneeAgentId)));
  meta.appendChild(ce('span', '', t.reviewerAgentId ? '复核：' + agentName(t.reviewerAgentId) : '复核：自动校验'));
  if ((t.dependsOn || []).length) meta.appendChild(ce('span', '', '依赖：' + t.dependsOn.map(id => { const d = taskById(id); return d ? d.title : id; }).join('、')));
  if ((t.artifactIds || []).length) meta.appendChild(ce('span', '', '产物：' + t.artifactIds.length + ' 个'));
  if (t.durationMs) meta.appendChild(ce('span', '', '耗时：' + (t.durationMs < 1000 ? t.durationMs + 'ms' : (t.durationMs / 1000).toFixed(1) + 's')));
  card.appendChild(meta);

  if ((t.expectedProof || []).length) {
    const ev = ce('div', 'task-evidence'); ev.appendChild(ce('span', 'ev-label', '预期证据：'));
    t.expectedProof.forEach(x => ev.appendChild(ce('span', 'tag', x)));
    card.appendChild(ev);
  }
  if (t.error) card.appendChild(ce('div', 'task-error', '⚠ ' + t.error));

  // 人工关口：待决策表单
  const dec = t.decisionId ? decisionById(t.decisionId) : null;
  if (t.status === 'needs_human' && dec && dec.status === 'pending') {
    card.appendChild(buildDecisionForm(dec, true));
  } else if (t.humanGate && t.decisionNote) {
    const done = ce('div', 'done-banner', '✓ 人类决策：' + t.decisionNote);
    card.appendChild(done);
  }

  // 结果与证据
  const hasDetail = !!(t.result || (t.proofs || []).length || t.reviewNote || (t.artifactIds || []).length);
  if (hasDetail) {
    const det = ce('details', 'task-details'); det.open = (t.status === 'needs_human' || t.status === 'failed');
    det.appendChild(ce('summary', '', '结果与证据（' + (t.proofs || []).filter(p => p.passed).length + ' 条通过' + ((t.proofs || []).length ? ' / 共 ' + t.proofs.length : '') + '）'));
    if (t.result) det.appendChild(ce('div', 'result-text', t.result));
    if (t.reviewNote) {
      const rb = ce('div', 'review-box ' + (t.reviewStatus === 'human' ? 'human' : (t.reviewStatus === 'passed' || t.reviewStatus === 'auto_pass' ? '' : 'fail')), (t.reviewStatus === 'human' ? '👤 人工复核：' : '🧭 复核结论：') + t.reviewNote);
      det.appendChild(rb);
    }
    if ((t.proofs || []).length) {
      const plist = ce('div', 'proof-list');
      t.proofs.forEach(pf => plist.appendChild(buildProof(pf)));
      det.appendChild(plist);
    }
    if ((t.artifactIds || []).length) {
      const al = ce('div', 'art-links');
      t.artifactIds.forEach(id => {
        const a = artifactById(id); if (!a) return;
        const pill = ce('span', 'art-pill', '▤ ' + a.name + ' · ' + fmtBytes(a.size));
        pill.title = a.path;
        pill.onclick = (ev) => { ev.preventDefault(); downloadArtifact(a); };
        al.appendChild(pill);
      });
      if (al.childNodes.length) det.appendChild(al);
    }
    if (t.tokensIn || t.tokensOut) det.appendChild(ce('div', 'kr-foot', '本轮尝试 Token：输入 ' + (t.tokensIn || 0) + ' / 输出 ' + (t.tokensOut || 0) + ' · 周期 ' + (t.lastCycleId || '—')));
    card.appendChild(det);
  }

  // 操作
  const acts = ce('div', 'task-actions');
  if (t.status !== 'running') {
    if (t.status !== 'done') {
      acts.appendChild(btn('编辑任务', 'btn-sm btn-ghost', () => openTaskEditModal(t)));
      const tk = btn('人工接管', 'btn-sm btn-soft', () => openTakeoverModal(t));
      if (S.busy) tk.disabled = true;
      acts.appendChild(tk);
    }
    if (t.status === 'failed' || t.status === 'blocked' || t.status === 'pending') {
      const rq = btn('重新排队', 'btn-sm', () => quickPatchTask(t, { status: 'ready' }, '已重新排队'));
      if (S.busy) rq.disabled = true;
      acts.appendChild(rq);
    }
  }
  if ((t.artifactIds || []).length) {
    acts.appendChild(ce('span', 'spacer'));
    acts.appendChild(ce('span', 'muted small', '共 ' + t.artifactIds.length + ' 个共享产物'));
  }
  if (acts.childNodes.length) card.appendChild(acts);
  return card;
}
function quickPatchTask(t, patch, msg) {
  orgAction('正在更新任务…', async () => {
    await api('/api/projects/' + S.pid + '/org/tasks/' + encodeURIComponent(t.id), 'POST', patch);
    return { toast: msg || '已更新任务' };
  });
}

/* ---------- human ---------- */
function renderHuman() {
  const o = S.org; const p = $('panel-human'); clear(p);
  const head = ce('div', 'section-head');
  const hd = ce('div'); hd.appendChild(ce('h2', '', '人类协同')); hd.appendChild(ce('p', '', '不是在替 AI 写计划：你在关键节点审批、拍板、下指令、改派任务，甚至直接接管交付。所有人类动作都会进入组织证据链。'));
  head.appendChild(hd); p.appendChild(head);
  const grid = ce('div', 'human-grid');
  const left = ce('div', 'human-col');
  const right = ce('div', 'human-col');

  // 待处理决策
  const pd = pendingDecisions();
  const dc = ce('div', 'card');
  const dch = ce('div', 'card-head'); dch.appendChild(ce('h2', '', '✋ 待你拍板的人工决策')); dch.appendChild(ce('span', 'badge ' + (pd.length ? 'warn' : ''), pd.length ? pd.length + ' 项' : '暂无')); dc.appendChild(dch);
  if (!pd.length) dc.appendChild(ce('div', 'empty-card', '当前没有等待你拍板的决策。人类关口任务会在运行周期时自动停下，并把问题送到这里。'));
  pd.forEach(dec => {
    const card = ce('div', 'decision-card');
    const top = ce('div', 'decision-top');
    const t = taskById(dec.taskId);
    top.appendChild(ce('span', 'badge warn', '人工关口 · ' + (t ? t.title : dec.taskId)));
    top.appendChild(ce('span', 'muted small', '创建 ' + fmtTime(dec.createdAt)));
    card.appendChild(top);
    card.appendChild(ce('div', 'decision-question', dec.question || '需要你的决策'));
    card.appendChild(buildDecisionForm(dec, false));
    dc.appendChild(card);
  });
  const resolved = (o.decisions || []).filter(d => d.status === 'resolved').slice().reverse().slice(0, 6);
  if (resolved.length) {
    dc.appendChild(ce('div', 'section-head')).appendChild(ce('h3', '', '已处理决策'));
    resolved.forEach(dec => {
      const card = ce('div', 'decision-card resolved');
      const top = ce('div', 'decision-top'); top.appendChild(ce('span', 'badge ok', '已决策：' + (dec.choice || ''))); top.appendChild(ce('span', 'muted small', (dec.decidedBy || '人类') + ' · ' + fmtTime(dec.decidedAt)));
      card.appendChild(top);
      const t = taskById(dec.taskId);
      card.appendChild(ce('div', 'decision-question', (t ? t.title : dec.taskId) + ' — ' + (dec.question || '')));
      card.appendChild(ce('div', 'decision-resolved-note', (dec.note ? '备注：' + dec.note : '未填写额外备注') + '（' + dec.decidedBy + '）'));
      dc.appendChild(card);
    });
  }
  left.appendChild(dc);

  // 指令
  const dirCard = ce('div', 'card');
  dirCard.appendChild(ce('div', 'card-head')).appendChild(ce('h2', '', '人类指令通道'));
  const comp = ce('div', 'directive-composer');
  comp.appendChild(ce('p', 'muted small', '随时向组织注入方向、边界与偏好。指令会注入下一轮 Worker 的上下文，并在 CEO 复盘时被消费标记；不会打断正在跑的周期。'));
  const ta = ce('textarea'); ta.rows = 3; ta.placeholder = '例如：所有结论必须附来源；先做跨客户端方案对比；跳过付费推广。';
  const sendBtn = btn('发送指令', 'btn-primary', () => doDirective(ta.value, () => { ta.value = ''; }));
  if (S.busy) sendBtn.disabled = true;
  append(comp, ta, sendBtn); dirCard.appendChild(comp);
  const dl = ce('div', 'directive-list');
  const dirs = (o.directives || []).slice().reverse();
  if (!dirs.length) dl.appendChild(ce('div', 'empty-card', '还没有人类指令。'));
  dirs.forEach(d => {
    const it = ce('div', 'directive-item' + (!d.consumed ? ' unconsumed' : ''));
    it.appendChild(ce('div', 'directive-text', d.text));
    const m = ce('div', 'dir-meta');
    m.appendChild(ce('span', 'badge ' + (d.consumed ? '' : 'info'), d.consumed ? '已纳入第 ' + (d.consumedCycle || '?') + ' 轮复盘/执行' : '待下一轮执行'));
    m.appendChild(ce('span', '', (d.by || '人类') + ' · ' + fmtTime(d.at)));
    it.appendChild(m); dl.appendChild(it);
  });
  dirCard.appendChild(dl);
  left.appendChild(dirCard);
  grid.appendChild(left);

  // 右侧：人类权力说明 + 人工接管入口
  const guide = ce('div', 'card');
  guide.appendChild(ce('div', 'card-head')).appendChild(ce('h2', '', '你在这个组织里能做什么'));
  const ul = ce('ul', 'hint-list');
  ['审批计划：CEO 规划后先停在待审批，你确认才开工；', '人工关口：涉及方向/预算/发布的任务自动暂停，交给你选方案并写备注；', '随时下指令：方向、边界、偏好注入下一轮 Worker 与 CEO 复盘；', '直接改派：在任务卡片里编辑负责人、复核者、优先级、预期证据或重新排队；', '人工接管：亲自完成并交付，必须填写交付说明，记为人工证据（不伪造 AI 输出）；', '回滚测试：每轮周期前自动快照，可在主编辑器「快照」中连同组织与导图一起回滚。'].forEach(x => ul.appendChild(ce('li', '', x)));
  guide.appendChild(ul); right.appendChild(guide);

  const takeoverList = (o.tasks || []).filter(t => t.status !== 'running' && t.status !== 'done' && t.status !== 'skipped');
  const tc = ce('div', 'card');
  const th = ce('div', 'card-head'); th.appendChild(ce('h2', '', '可人工接管的任务')); th.appendChild(ce('span', 'muted small', takeoverList.length + ' 个未完成')); tc.appendChild(th);
  if (!takeoverList.length) tc.appendChild(ce('div', 'empty-card', '没有可接管的任务。'));
  else takeoverList.slice(0, 8).forEach(t => {
    const row = ce('div', 'directive-item');
    const tt = ce('div', 'directive-text'); tt.appendChild(ce('b', '', t.title));
    row.appendChild(tt);
    const m = ce('div', 'dir-meta');
    m.appendChild(ce('span', 'badge ' + (TASK_ST[t.status] ? TASK_ST[t.status].badge : ''), (TASK_ST[t.status] || {}).label || t.status));
    m.appendChild(ce('span', '', deptName(t.departmentId)));
    m.appendChild(btn('接管交付', 'btn-sm btn-soft', () => openTakeoverModal(t)));
    row.appendChild(m); tc.appendChild(row);
  });
  right.appendChild(tc);
  grid.appendChild(right);
  p.appendChild(grid);
}

/* ---------- artifacts ---------- */
async function downloadArtifact(a) {
  try {
    const res = await fetch('/api/projects/' + encodeURIComponent(S.pid) + '/org/artifacts/' + encodeURIComponent(a.id), { headers: { 'X-TarsMind-Token': S.token } });
    if (!res.ok) throw new Error('下载失败 HTTP ' + res.status);
    const blob = await res.blob();
    const url = URL.createObjectURL(blob);
    let name = a.name || 'artifact';
    const pathExt = a.path && a.path.includes('.') ? a.path.slice(a.path.lastIndexOf('.')) : '';
    if (pathExt && pathExt.length <= 8 && !name.endsWith(pathExt)) name += pathExt;
    const link = ce('a'); link.href = url; link.download = name; document.body.appendChild(link); link.click(); link.remove();
    setTimeout(() => URL.revokeObjectURL(url), 5000);
    toast('已开始下载：' + name, 'ok');
  } catch (e) { toast(e.message, 'err'); }
}
function renderArtifacts() {
  const o = S.org; const p = $('panel-artifacts'); clear(p);
  const arts = (o.artifacts || []).slice().reverse();
  const totalSize = arts.reduce((a, x) => a + (x.size || 0), 0);
  const head = ce('div', 'section-head');
  const hd = ce('div'); hd.appendChild(ce('h2', '', '共享文件系统产物')); hd.appendChild(ce('p', '', 'Worker 通过 tm.shared_write 写入的交付物 + 引擎自动归档的执行报告；跨部门只通过这里交接上下文。'));
  head.appendChild(hd); head.appendChild(ce('span', 'badge info', arts.length + ' 个产物 · ' + fmtBytes(totalSize))); p.appendChild(head);
  if (!arts.length) { p.appendChild(ce('div', 'empty-card', '还没有共享产物。运行一轮周期后，Worker 写入的文件（含执行报告、代码、报告等）会登记在这里，并关联到对应任务。')); return; }
  const grid = ce('div', 'art-grid');
  arts.forEach(a => {
    const card = ce('div', 'art-card');
    const top = ce('div', 'art-top');
    const icon = ce('div', 'art-icon', /\.(go|js|ts|py|sh)$/i.test(a.path || '') ? '</>' : /\.(json|csv)$/i.test(a.path || '') ? '{ }' : /\.(png|jpg|svg)$/i.test(a.path || '') ? '▧' : '▤');
    const main = ce('div'); main.style.minWidth = '0'; main.style.flex = '1';
    main.appendChild(ce('div', 'art-name', a.name || '未命名产物'));
    main.appendChild(ce('div', 'art-path', a.path || ''));
    append(top, icon, main); card.appendChild(top);
    if (a.summary) card.appendChild(ce('div', 'art-summary', a.summary));
    const tags = ce('div', 'task-tags');
    if (a.kind) tags.appendChild(ce('span', 'tag tool', a.kind));
    if (a.taskId) { const t = taskById(a.taskId); tags.appendChild(ce('span', 'tag', '任务：' + (t ? t.title : a.taskId))); }
    if (a.departmentId) tags.appendChild(ce('span', 'tag ctx', deptName(a.departmentId)));
    card.appendChild(tags);
    const foot = ce('div', 'art-foot');
    foot.appendChild(ce('span', '', fmtBytes(a.size) + ' · ' + fmtTime(a.at) + (a.createdBy ? ' · ' + a.createdBy : '')));
    foot.appendChild(btn('下载 / 查看', 'btn-sm btn-soft', () => downloadArtifact(a)));
    card.appendChild(foot);
    grid.appendChild(card);
  });
  p.appendChild(grid);
}

/* ---------- scorecards ---------- */
function renderScore() {
  const o = S.org; const p = $('panel-score'); clear(p);
  const head = ce('div', 'section-head');
  const hd = ce('div'); hd.appendChild(ce('h2', '', 'VPTD 记分卡')); hd.appendChild(ce('p', '', '不只数 Token：衡量每单位 Token 花费带来的可验证交付价值。没有证据的任务不计分。'));
  head.appendChild(hd); p.appendChild(head);
  const fc = ce('div', 'formula-card');
  fc.appendChild(ce('div', 'formula-title', '▥ 记分口径'));
  fc.appendChild(ce('div', 'formula', 'V = 完成价值点   ·   Ct = Token 花费   ·   VPTD = V / Ct(USD)   ·   每千 Token 价值 = V / (Tokens / 1000)'));
  fc.appendChild(ce('div', 'formula-note', '价值点：任务完成基础 10 分；每条通过证据 +2（加成上限 18）；有共享产物 +5；复核通过 +3；人工关口任务 +5。Token 采用模型返回的 prompt/completion tokens（或 total_tokens 兜底）。'));
  if (!(o.costUsd > 0)) {
    const warn = ce('div', 'formula-note'); warn.style.color = '#8a4a00'; warn.style.marginTop = '6px';
    warn.textContent = '当前模型提供商未配置输入/输出单价：只统计 Token 与每千 Token 价值点，不虚构美元成本；配置单价后 VPTD（价值/美元）才有意义。';
    fc.appendChild(warn);
  }
  p.appendChild(fc);
  const scs = o.scorecards || [];
  if (!scs.length) { p.appendChild(ce('div', 'empty-card', '运行第一轮周期后，这里会生成首张记分卡。')); return; }
  const last = scs[scs.length - 1];
  const hero = ce('div', 'score-hero');
  const hh = ce('div', 'card-head'); hh.appendChild(ce('h2', '', '最新记分卡 · 第 ' + last.cycle + ' 轮')); hh.appendChild(ce('span', 'muted small', fmtTime(last.at))); hero.appendChild(hh);
  const grid = ce('div', 'score-hero-grid');
  const sm = (val, lab, cls) => { const m = ce('div', 'sc-metric'); append(m, ce('div', 'sc-val ' + (cls || ''), val), ce('div', 'sc-lab', lab)); grid.appendChild(m); };
  sm(String(last.valuePoints || 0), '交付价值点 V', 'ok');
  sm(String(last.deliveredTasks || 0), '本轮完成任务');
  sm(String(last.proofCount || 0), '通过的证据数');
  sm(String(last.tokensIn || 0) + ' / ' + String(last.tokensOut || 0), 'Token 输入 / 输出');
  sm(last.valuePer1kTokens !== undefined ? String(last.valuePer1kTokens) : '—', '每千 Token 价值点', 'purple');
  hero.appendChild(grid);
  const note = ce('div', 'formula-note'); note.style.marginTop = '10px';
  note.textContent = '本轮花费：' + (last.costUsd > 0 ? '$' + Number(last.costUsd).toFixed(4) + ' · VPTD ' + (last.vptd || 0) : '未配置单价（无法换算美元）') + ' · 人类决策 ' + (last.humanDecisions || 0) + ' 次 · ' + (last.note || '');
  hero.appendChild(note); p.appendChild(hero);

  const list = ce('div', 'score-list');
  const maxV = Math.max.apply(null, scs.map(s => s.valuePoints || 0).concat([1]));
  scs.slice().reverse().forEach(s => {
    const row = ce('div', 'score-row');
    const main = ce('div', 'score-row-main');
    main.appendChild(ce('div', 'score-row-title', '第 ' + s.cycle + ' 轮 · 价值点 ' + (s.valuePoints || 0)));
    main.appendChild(ce('div', 'score-row-sub', fmtTime(s.at) + ' · ' + (s.note || '—')));
    const bar = ce('div', 'score-bar'); const fill = ce('i'); fill.style.width = Math.max(4, Math.round((s.valuePoints || 0) * 100 / maxV)) + '%'; bar.appendChild(fill); main.appendChild(bar);
    row.appendChild(main);
    const chips = ce('div', 'score-chips');
    chips.appendChild(ce('span', 'badge ok', '完成 ' + (s.deliveredTasks || 0)));
    chips.appendChild(ce('span', 'badge', '证据 ' + (s.proofCount || 0)));
    chips.appendChild(ce('span', 'badge', 'Token ' + fmtNum((s.tokensIn || 0) + (s.tokensOut || 0))));
    chips.appendChild(ce('span', 'badge purple', '每千 Token ' + (s.valuePer1kTokens || 0)));
    chips.appendChild(ce('span', 'badge info', s.costUsd > 0 ? 'VPTD ' + (s.vptd || 0) : 'VPTD 未计价'));
    row.appendChild(chips); list.appendChild(row);
  });
  p.appendChild(list);
}

/* ---------- cycles ---------- */
function renderCycles() {
  const o = S.org; const p = $('panel-cycles'); clear(p);
  const head = ce('div', 'section-head');
  const hd = ce('div'); hd.appendChild(ce('h2', '', '协作周期历史')); hd.appendChild(ce('p', '', '每一轮周期的执行结果、人工决策、复盘追加与记分都会落盘；周期前会自动创建含协作组织的导图快照。'));
  head.appendChild(hd);
  const mapA = ce('a', 'btn btn-sm btn-soft', '⌘ 查看导图投影'); mapA.href = '/?project=' + encodeURIComponent(S.pid); head.appendChild(mapA); p.appendChild(head);
  const cycles = (o.cycles || []).slice().reverse();
  if (!cycles.length) { p.appendChild(ce('div', 'empty-card', '还没有运行过协作周期。')); return; }
  const list = ce('div', 'cycle-list');
  cycles.forEach(c => {
    const card = ce('div', 'cycle-card ' + (c.status || ''));
    const ch = ce('div', 'cycle-head');
    const title = ce('div', 'cycle-title'); title.appendChild(ce('span', '', '第 ' + c.number + ' 轮')); title.appendChild(ce('span', 'badge ' + (c.status === 'completed' ? 'ok' : c.status === 'failed' ? 'err' : 'info'), c.status === 'completed' ? '已完成' : c.status === 'failed' ? '异常中断' : '运行中'));
    ch.appendChild(title);
    ch.appendChild(ce('span', 'cycle-time', fmtTime(c.startedAt) + ' → ' + (c.finishedAt ? fmtTime(c.finishedAt) : '进行中')));
    card.appendChild(ch);
    const chips = ce('div', 'cycle-chips');
    chips.appendChild(ce('span', 'badge ok', '完成 ' + (c.done || 0)));
    if (c.failed) chips.appendChild(ce('span', 'badge err', '失败 ' + c.failed));
    if (c.needsHuman) chips.appendChild(ce('span', 'badge warn', '待人工 ' + c.needsHuman));
    if (c.retry) chips.appendChild(ce('span', 'badge info', '下轮重试 ' + c.retry));
    chips.appendChild(ce('span', 'badge purple', '价值点 ' + (c.valuePoints || 0)));
    chips.appendChild(ce('span', 'badge', 'Token ' + fmtNum((c.tokensIn || 0) + (c.tokensOut || 0))));
    chips.appendChild(ce('span', 'badge', (c.taskIds || []).length + ' 个任务参与'));
    card.appendChild(chips);
    if (c.note) card.appendChild(ce('div', 'cycle-note', c.note));
    if (c.replanNote) card.appendChild(ce('div', 'cycle-replan', '↺ ' + c.replanNote));
    if (c.error) card.appendChild(ce('div', 'cycle-error', '⚠ ' + c.error));
    list.appendChild(card);
  });
  p.appendChild(list);
}

/* ---------- knowledge base ---------- */
async function copyText(text, okMsg) {
  if (!text) return;
  let ok = false;
  try { await navigator.clipboard.writeText(text); ok = true; } catch (_) {}
  if (!ok) {
    try {
      const ta = document.createElement('textarea'); ta.value = text; ta.setAttribute('readonly', ''); ta.style.position = 'fixed'; ta.style.opacity = '0';
      document.body.appendChild(ta); ta.select(); ok = document.execCommand('copy'); document.body.removeChild(ta);
    } catch (_) {}
  }
  toast(ok ? (okMsg || '已复制到剪贴板') : '复制失败，请手动选择文本复制', ok ? 'ok' : 'warn');
}
function kbKindLabel(k) { return { doc: '项目文档', mindmap: '思维导图', shared: '共享产物', note: '知识笔记', file: '本地文件', folder: '本地目录' }[k] || k; }
function updateKbBadge() {
  const el = $('badgeKb'); if (!el) return;
  const st = (S.kb && S.kb.stats) || null;
  el.textContent = st ? String(st.chunks || '') : '';
  el.title = st ? (st.sources + ' 个来源 · ' + st.docs + ' 份文档 · ' + st.chunks + ' 个分块') : '';
}
async function loadKB(silent) {
  if (!S.pid) return;
  S.kbLoading = true;
  try {
    const r = await api('/api/projects/' + S.pid + '/kb');
    S.kb = r.kb || null;
    updateKbBadge();
    if (!silent && !S.modalOpen && !isTypingInPanels()) { renderKB(); renderWizardKbStats(); }
  } catch (e) {
    if (!silent) toast('载入知识库失败：' + e.message, 'err');
  } finally { S.kbLoading = false; }
}
async function kbAction(text, fn) {
  if (S.busy) return;
  S.busy = true; startRunUi(text);
  try {
    const res = await fn();
    if (res && res.toast) toast(res.toast, res.kind || 'ok');
  } catch (e) { toast(e.message || String(e), 'err'); }
  finally {
    S.busy = false; stopRunUi();
    try { const r = await api('/api/projects/' + S.pid + '/kb'); S.kb = r.kb || null; } catch (_) {}
    updateKbBadge();
    if (S.org) { renderAll(); } else { renderKB(); renderWizardKbStats(); }
  }
}
function kbSettingToggle(labelText, key, checked, hint) {
  const lab = ce('label', 'kb-toggle');
  const cb = ce('input'); cb.type = 'checkbox'; cb.checked = !!checked;
  cb.addEventListener('change', async () => {
    if (key === 'enabled') $('kbAutoRow') && $('kbAutoRow').classList.toggle('dim', !cb.checked);
    try {
      const payload = {};
      payload[key] = cb.checked;
      const r = await api('/api/projects/' + S.pid + '/kb/settings', 'PUT', payload);
      S.kb = r.kb || S.kb; updateKbBadge(); toast('知识库融合设置已更新', 'ok');
      if (S.tab === 'kb' && !isTypingInPanels()) renderKB();
    } catch (e) { cb.checked = !cb.checked; toast('保存失败：' + e.message, 'err'); }
  });
  const wrap = ce('div', 'kb-toggle-wrap');
  const top = ce('div', 'kb-toggle-top'); append(top, cb, ce('span', 'kb-toggle-label', labelText));
  wrap.appendChild(top);
  if (hint) wrap.appendChild(ce('div', 'kb-toggle-hint', hint));
  return wrap;
}
function renderKB() {
  const p = $('panel-kb'); if (!p) return; clear(p);
  const head = ce('div', 'section-head');
  const hd = ce('div'); hd.appendChild(ce('h2', '', '项目知识库融合'));
  hd.appendChild(ce('p', '', '把项目文档、思维导图、共享产物与本地笔记/文件/目录汇成可检索知识库；CEO 规划、Worker 任务上下文与 CEO 复盘都会自动检索并注入命中片段，Worker 还可调用 tm.kb_search，结论中用 [KB:来源#序号] 标注引用。'));
  head.appendChild(hd); p.appendChild(head);
  const topbtn = ce('div', 'kb-head-actions');
  topbtn.appendChild(btn('↻ 刷新', 'btn-sm btn-ghost', () => loadKB(false).then(() => { if (S.tab === 'kb') renderAll(); })));
  topbtn.appendChild(btn('⇅ 重建索引', 'btn-sm btn-soft', () => kbAction('正在重建知识库索引（重新读取本地文件/目录）…', async () => {
    const r = await api('/api/projects/' + S.pid + '/kb/reindex', 'POST', {});
    return { toast: '知识库索引已重建：' + (r.kb.stats.chunks || 0) + ' 个分块 / ' + (r.kb.stats.docs || 0) + ' 份文档' };
  })));
  head.appendChild(topbtn); p.appendChild(head);

  if (!S.kb) {
    const c = ce('div', 'card empty-card'); c.appendChild(ce('div', '', S.kbLoading ? '正在载入知识库…' : '知识库概览尚未载入'));
    if (!S.kbLoading) c.appendChild(btn('载入知识库', 'btn-sm btn-soft', () => loadKB(false)));
    p.appendChild(c); return;
  }
  const kb = S.kb; const st = kb.stats || {};

  const stats = ce('div', 'kb-stats');
  [['来源', st.sources || 0, ''], ['文档 / 文件', st.docs || 0, ''], ['可检索分块', st.chunks || 0, 'accent'], ['索引文本', fmtBytes(st.bytes || 0), '']].forEach(([lab, val, cls]) => {
    const c = ce('div', 'kb-stat card'); c.appendChild(ce('div', 'kb-stat-val ' + cls, String(val))); c.appendChild(ce('div', 'kb-stat-label', lab)); stats.appendChild(c);
  });
  p.appendChild(stats);

  const grid = ce('div', 'kb-grid');
  // 左列：设置 + 搜索 + 添加来源
  const left = ce('div', 'panel-stack');
  const setCard = ce('div', 'card');
  const sh = ce('div', 'card-head'); sh.appendChild(ce('h2', '', '融合设置')); sh.appendChild(ce('span', 'badge ' + (kb.enabled ? 'ok' : 'warn'), kb.enabled ? '自动注入已开启' : '自动注入已关闭')); setCard.appendChild(sh);
  if (!kb.enabled) setCard.appendChild(ce('div', 'notice warn', '已关闭组织自动注入：CEO 规划、Worker 与复盘不会自动带知识库片段；仍可手动搜索，Worker 也可主动调用 tm.kb_search。'));
  const toggles = ce('div', 'kb-toggles');
  toggles.appendChild(kbSettingToggle('协作组织自动融合知识库', 'enabled', kb.enabled, '总开关：控制是否自动把检索命中注入规划 / Worker / 复盘提示词'));
  const autoRow = ce('div', 'kb-auto-toggles' + (kb.enabled ? '' : ' dim')); autoRow.id = 'kbAutoRow';
  autoRow.appendChild(kbSettingToggle('内置：项目文档', 'autoDoc', kb.autoDoc, 'ws.Doc 全文切块检索'));
  autoRow.appendChild(kbSettingToggle('内置：思维导图', 'autoMindmap', kb.autoMindmap, '节点标题 / 提示词 / 上下文 / 输出'));
  autoRow.appendChild(kbSettingToggle('内置：共享产物', 'autoShared', kb.autoShared, 'shared/<项目> 下的文本产物'));
  toggles.appendChild(autoRow);
  setCard.appendChild(toggles);
  setCard.appendChild(ce('div', 'muted small', '更新于 ' + fmtTime(kb.updatedAt) + ' · 内置来源自动跟随项目变化，无需手动重建索引。'));
  left.appendChild(setCard);

  // 搜索
  const searchCard = ce('div', 'card');
  const sch = ce('div', 'card-head'); sch.appendChild(ce('h2', '', '知识库检索')); sch.appendChild(ce('span', 'muted small', '中英文词项 + 中文二元组匹配 · 标题加权'));
  searchCard.appendChild(sch);
  const sb = ce('div', 'kb-search-row');
  const qi = ce('input'); qi.type = 'search'; qi.placeholder = '例如：跨客户端方案、预算约束、已有调研结论…'; qi.value = (S.kbSearch && S.kbSearch.query) || '';
  const sbBtn = btn('检索', 'btn-primary', () => doKBSearch(qi.value));
  qi.addEventListener('keydown', e => { if (e.key === 'Enter') { e.preventDefault(); doKBSearch(qi.value); } });
  append(sb, qi, sbBtn); searchCard.appendChild(sb);
  const resBox = ce('div', 'kb-search-results');
  if (S.kbSearch.busy) resBox.appendChild(ce('div', 'empty-card', '正在检索知识库…'));
  else if (S.kbSearch.hits) {
    const hits = S.kbSearch.hits;
    if (!hits.length) resBox.appendChild(ce('div', 'empty-card', '没有命中「' + S.kbSearch.query + '」的片段。可尝试更短的关键词，或在下方添加更多知识来源。'));
    else {
      resBox.appendChild(ce('div', 'kb-hit-count', '命中 ' + hits.length + ' 个片段 · 按相关度排序'));
      hits.forEach(h => {
        const hit = ce('div', 'kb-hit');
        const hh = ce('div', 'kb-hit-head');
        hh.appendChild(ce('div', 'kb-hit-title', h.title || h.source));
        hh.appendChild(ce('span', 'badge', kbKindLabel(h.kind)));
        hh.appendChild(ce('span', 'kb-cite', '[KB:' + h.source + '#' + (h.ordinal || 1) + ']'));
        hh.appendChild(ce('span', 'muted small', 'score ' + h.score));
        hit.appendChild(hh);
        hit.appendChild(ce('div', 'kb-hit-snippet', h.snippet || ''));
        const hf = ce('div', 'kb-hit-foot');
        hf.appendChild(ce('span', 'muted small', h.source + (h.path ? ' · ' + h.path : '')));
        hf.appendChild(btn('复制引用', 'btn-sm btn-ghost', () => copyText('[KB:' + h.source + '#' + (h.ordinal || 1) + ']', '已复制引用标签')));
        hit.appendChild(hf);
        resBox.appendChild(hit);
      });
    }
  } else {
    resBox.appendChild(ce('div', 'empty-card', '输入问题检索知识库；这里的命中结果与注入给协作组织的片段来自同一套索引。'));
  }
  searchCard.appendChild(resBox);
  left.appendChild(searchCard);

  // 添加来源
  const addCard = ce('div', 'card');
  const ah = ce('div', 'card-head'); ah.appendChild(ce('h2', '', '添加知识来源')); ah.appendChild(ce('span', 'muted small', '笔记 / 本机文件 / 本机目录（支持 Obsidian Vault 等 Markdown 目录）'));
  addCard.appendChild(ah);
  const form = ce('div', 'form kb-add-form');
  let addKind = S.kbAddKind || 'note';
  const kindSel = ce('select'); [['note', '知识笔记（直接粘贴文本）'], ['file', '本地文件（路径）'], ['folder', '本地目录（递归索引）']].forEach(([v, l]) => { const op = ce('option', '', l); op.value = v; if (v === addKind) op.selected = true; kindSel.appendChild(op); });
  form.appendChild(field('来源类型', kindSel, true));
  const nameIn = ce('input'); nameIn.placeholder = '可选：给这个来源起个名字（默认取文件名/目录名/笔记摘要）';
  form.appendChild(field('名称（可选）', nameIn, true));
  const noteWrap = ce('div', 'kb-kind-fields'); const contentIn = ce('textarea'); contentIn.rows = 4; contentIn.placeholder = '粘贴知识、会议纪要、决策记录、产品约束…'; noteWrap.appendChild(field('笔记内容', contentIn, true));
  const pathWrap = ce('div', 'kb-kind-fields'); const pathIn = ce('input'); pathIn.placeholder = '例如：~/Documents/notes 或 D:\\Knowledge\\spec.md（TarsMind 本机路径，支持 ~）'; pathWrap.appendChild(field('本机路径', pathIn, true));
  const hint = ce('div', 'field-hint', '');
  const syncKind = () => { noteWrap.classList.toggle('hidden', addKind !== 'note'); pathWrap.classList.toggle('hidden', addKind === 'note'); hint.textContent = addKind === 'note' ? '笔记会直接切块进入知识库，适合放入决策背景、术语表、约束与事实清单。' : '仅索引常见文本/代码/Markdown 文件（单个 ≤ 512 KiB，目录最多 150 个文件）；自动跳过 .git、node_modules、隐藏目录、密钥/证书/二进制文件；读取的是 TarsMind 所在机器的路径。'; S.kbAddKind = addKind; };
  kindSel.onchange = () => { addKind = kindSel.value; syncKind(); };
  append(form, noteWrap, pathWrap, hint); syncKind();
  const addBtn = btn('＋ 添加到知识库', 'btn-primary', () => {
    const payload = { kind: addKind, name: nameIn.value.trim() };
    if (addKind === 'note') { payload.content = contentIn.value; if (!payload.content.trim()) { toast('请填写笔记内容', 'warn'); return; } }
    else { payload.path = pathIn.value.trim(); if (!payload.path) { toast('请填写本机路径', 'warn'); pathIn.focus(); return; } }
    addBtn.disabled = true;
    kbAction('正在读取并索引知识来源…', async () => {
      const r = await api('/api/projects/' + S.pid + '/kb/sources', 'POST', payload);
      const src = r.source || {};
      return { toast: '已加入知识库「' + (src.name || payload.name || kbKindLabel(addKind)) + '」：' + (src.docCount || 0) + ' 份文档 / ' + (src.chunkCount || 0) + ' 个分块' };
    }).finally(() => { addBtn.disabled = false; });
  });
  form.appendChild(addBtn);
  addCard.appendChild(form);
  left.appendChild(addCard);
  grid.appendChild(left);

  // 右列：来源列表
  const right = ce('div', 'panel-stack');
  const srcCard = ce('div', 'card');
  const rh = ce('div', 'card-head'); rh.appendChild(ce('h2', '', '知识来源（' + (kb.sources || []).length + '）')); rh.appendChild(ce('span', 'muted small', '内置来源自动索引，不可删除'));
  srcCard.appendChild(rh);
  const slist = ce('div', 'kb-source-list');
  (kb.sources || []).forEach(src => {
    const row = ce('div', 'kb-source-item' + (src.error ? ' has-error' : ''));
    const si = ce('span', 'kb-source-ico', { doc: '▤', mindmap: '⌘', shared: '⇄', note: '✎', file: '▢', folder: '▣' }[src.kind] || '▥');
    row.appendChild(si);
    const main = ce('div', 'kb-source-main');
    const top = ce('div', 'kb-source-top');
    top.appendChild(ce('div', 'kb-source-name', src.name || kbKindLabel(src.kind)));
    top.appendChild(ce('span', 'badge ' + (src.builtin ? 'info' : 'purple'), src.builtin ? '内置' : kbKindLabel(src.kind)));
    main.appendChild(top);
    if (src.path) main.appendChild(ce('div', 'kb-source-path', src.path));
    const meta = ce('div', 'kb-source-meta');
    meta.appendChild(ce('span', '', (src.docCount || 0) + ' 份文档 · ' + (src.chunkCount || 0) + ' 个分块 · ' + fmtBytes(src.bytes || 0)));
    if (src.addedAt) meta.appendChild(ce('span', '', '加入于 ' + fmtTime(src.addedAt)));
    main.appendChild(meta);
    if (src.error) main.appendChild(ce('div', 'kb-source-error', '⚠ ' + src.error));
    row.appendChild(main);
    if (!src.builtin) row.appendChild(btn('删除', 'btn-sm btn-ghost kb-del-btn', () => openKBDeleteModal(src)));
    slist.appendChild(row);
  });
  if (!slist.childNodes.length) slist.appendChild(ce('div', 'empty-card', '还没有任何来源'));
  srcCard.appendChild(slist);
  srcCard.appendChild(ce('div', 'muted small kb-source-tip', '提示：目录来源在重建索引时才会重新读取文件；新增或修改本地文件后点顶部「重建索引」。失败时保留旧索引并标记错误。'));
  right.appendChild(srcCard);
  grid.appendChild(right);
  p.appendChild(grid);
}
async function doKBSearch(raw) {
  const q = String(raw || '').trim();
  if (!q) { toast('请输入检索问题或关键词', 'warn'); return; }
  S.kbSearch = { query: q, hits: null, busy: true };
  if (S.tab === 'kb') renderKB();
  try {
    const r = await api('/api/projects/' + S.pid + '/kb/search', 'POST', { query: q, topK: 8 });
    S.kbSearch = { query: q, hits: r.hits || [], busy: false };
  } catch (e) { S.kbSearch = { query: q, hits: [], busy: false }; toast('检索失败：' + e.message, 'err'); }
  if (S.tab === 'kb') renderKB();
}
function openKBDeleteModal(src) {
  const body = ce('div', 'form');
  body.appendChild(ce('div', 'notice warn', '删除知识来源只移除 TarsMind 知识库索引，不会删除磁盘上的原文件。'));
  body.appendChild(ce('div', 'kb-del-desc', (src.name || '') + (src.path ? ' · ' + src.path : '')));
  const ok = btn('确认删除', 'btn-danger', () => {
    ok.disabled = true; closeModal();
    kbAction('正在移除知识来源…', async () => {
      await api('/api/projects/' + S.pid + '/kb/sources/' + encodeURIComponent(src.id), 'DELETE');
      return { toast: '已移除知识来源「' + (src.name || src.id) + '」' };
    });
  });
  openModal('删除知识来源？', [body], [btn('取消', '', closeModal), ok]);
}

/* ---------- integrations: OpenClaw & assistant ---------- */
function integrationBadgeUpdate() {
  const el = $('badgeIntegrations'); if (!el) return;
  const ig = S.integrations || {}; const an = ig.openclaw || {}; const link = (ig.assistant || {}).link || {};
  const n = (an.tarsMindLinked ? 1 : 0) + (link.connected ? 1 : 0);
  el.textContent = n ? String(n) : '';
  el.title = 'OpenClaw ' + (an.tarsMindLinked ? '已连接' : '未连接') + ' · 助手 ' + (link.connected ? '已登记连接' : '未登记');
}
async function loadIntegrations(showToast) {
  if (S.integrationsLoading) return;
  S.integrationsLoading = true;
  if (S.tab === 'integrations' && S.org) renderIntegrations();
  try {
    const r = await api('/api/integrations/overview');
    if (r && r.ok) S.integrations = r;
    if (showToast) toast('已重新发现并分析本机 OpenClaw 与助手连接状态', 'ok');
  } catch (e) { if (showToast) toast('刷新集成状态失败：' + e.message, 'err'); }
  finally {
    S.integrationsLoading = false;
    integrationBadgeUpdate();
    if (S.tab === 'integrations' && S.org) renderIntegrations();
    renderWizardIntegration();
  }
}
async function integrationAction(text, fn) {
  if (S.busy) return;
  S.busy = true; startRunUi(text);
  try {
    const res = await fn();
    if (res && res.toast) toast(res.toast, res.kind || 'ok');
  } catch (e) { toast(e.message || String(e), 'err'); }
  finally {
    S.busy = false; stopRunUi();
    S.integrationsLoading = false;
    const keep = S.integrations && S.integrations.assistant ? S.integrations.assistant : null;
    try {
      const r = await api('/api/integrations/overview');
      if (r && r.ok) { S.integrations = r; if (keep && !r.assistant) S.integrations.assistant = keep; }
    } catch (_) {}
    integrationBadgeUpdate();
    if (S.org) { renderAll(); } else { renderWizardIntegration(); }
  }
}
function igKV(label, value, mono) {
  const row = ce('div', 'ig-kv');
  row.appendChild(ce('div', 'ig-k', label));
  const v = ce('div', 'ig-v' + (mono ? ' mono' : ''), value === undefined || value === null || value === '' ? '—' : String(value));
  row.appendChild(v);
  return row;
}
function igChips(names, emptyText) {
  const wrap = ce('div', 'ig-chips');
  if (!names || !names.length) { wrap.appendChild(ce('span', 'muted small', emptyText || '—')); return wrap; }
  names.forEach(n => wrap.appendChild(ce('span', 'tag', n)));
  return wrap;
}
function openClawInstallModal() {
  const an = (S.integrations && S.integrations.openclaw) || {};
  const body = ce('div', 'form');
  body.appendChild(ce('div', 'notice info', '将执行本机命令（固定参数，无远程脚本）：'));
  const pre = ce('pre', 'code-block', 'npm install -g openclaw@latest'); body.appendChild(pre);
  body.appendChild(ce('div', 'muted small', '当前环境：Node ' + (an.nodeVersion || '未检测到') + ' · npm ' + (an.npmVersion || '未检测到') + '。需要 Node.js 22+ 与网络连接；安装/更新会修改全局 npm 包。'));
  if (!an.npmAvailable) body.appendChild(ce('div', 'notice warn', an.installHint || '未检测到 npm：请先安装 Node.js 22+（含 npm）。'));
  const ok = btn('确认通过 npm 安装 / 更新', 'btn-primary', () => {
    if (!an.npmAvailable) { toast('未检测到 npm，请先安装 Node.js 22+', 'warn'); return; }
    ok.disabled = true; closeModal();
    integrationAction('正在通过 npm 安装 / 更新 OpenClaw（可能需要几分钟）…', async () => {
      const r = await api('/api/integrations/openclaw/install', 'POST', { method: 'npm', confirm: true });
      S.lastIntegrationResult = { notes: ['已通过 npm 完成 OpenClaw 安装/更新' + (r.openclaw && r.openclaw.version ? '：' + r.openclaw.version : '')], backup: '' };
      return { toast: 'OpenClaw 安装/更新完成' + (r.openclaw && r.openclaw.version ? '：' + r.openclaw.version : '') };
    });
  });
  if (!an.npmAvailable) ok.disabled = true;
  openModal('安装 / 更新 OpenClaw（npm）', [body], [btn('取消', '', closeModal), ok]);
}
function openClawConfigureModal() {
  const an = (S.integrations && S.integrations.openclaw) || {};
  const body = ce('div', 'form');
  body.appendChild(ce('div', 'notice info', '双向连接 TarsMind 与本机 OpenClaw（只改 TarsMind / OpenClaw 相关配置项，写入前自动备份）：'));
  const ul = ce('ul', 'ig-steps');
  [
    'OpenClaw → TarsMind：在 ' + (an.configPath || '~/.openclaw/openclaw.json') + ' 的 mcp.servers.tarsmind 写入 TarsMind MCP（Streamable HTTP + 本机访问密钥），先备份为 openclaw.json.bak-时间戳。',
    'TarsMind → OpenClaw：如果发现 openclaw 可执行文件与网关凭据，会在平台 MCP 主机注册「OpenClaw 对话桥」（openclaw mcp serve）；令牌保存为本机 0600 文件，不写进 platform.json 明文。',
    '其他配置、渠道、模型、MCP 服务器保持不变；如当前 openclaw.json 解析失败会中止，不会覆盖原文件。',
    'OpenClaw 网关需处于运行状态（openclaw gateway）才能使用对话桥与 TarsMind MCP 回调。'
  ].forEach(t => ul.appendChild(ce('li', '', t)));
  body.appendChild(ul);
  if (!an.installed && !an.configFound) body.appendChild(ce('div', 'notice warn', '未检测到 OpenClaw 程序或配置，请先安装并初始化后再连接。'));
  const ok = btn('确认连接并备份原配置', 'btn-primary', () => {
    ok.disabled = true; closeModal();
    integrationAction('正在备份 OpenClaw 配置并写入 TarsMind MCP 与对话桥…', async () => {
      const r = await api('/api/integrations/openclaw/configure', 'POST', { confirm: true, linkTarsMind: true, registerBridge: true });
      S.lastIntegrationResult = { notes: r.notes || [], backup: r.backup || '', bridge: r.bridge || null, linked: !!r.linked };
      return { toast: '已连接 TarsMind ↔ OpenClaw' + (r.backup ? '（已备份原配置）' : '') };
    });
  });
  if (!an.installed && !an.configFound) ok.disabled = true;
  openModal('连接 TarsMind ↔ OpenClaw', [body], [btn('取消', '', closeModal), ok]);
}
function openClawUnlinkModal() {
  const body = ce('div', 'form');
  body.appendChild(ce('div', 'notice warn', '解除连接会：1）从 openclaw.json 删除 mcp.servers.tarsmind（先自动备份原配置）；2）从 TarsMind 平台移除「OpenClaw 对话桥」MCP 服务器。其他配置不受影响。'));
  const ok = btn('确认解除连接', 'btn-danger', () => {
    ok.disabled = true; closeModal();
    integrationAction('正在解除 TarsMind ↔ OpenClaw 连接…', async () => {
      const r = await api('/api/integrations/openclaw/unlink', 'POST', { confirm: true });
      S.lastIntegrationResult = { notes: ['已解除 TarsMind ↔ OpenClaw 连接' + (r.backup ? '，原配置备份：' + r.backup : '')], backup: r.backup || '' };
      return { toast: '已解除 TarsMind ↔ OpenClaw 连接' };
    });
  });
  openModal('解除 TarsMind ↔ OpenClaw 连接？', [body], [btn('取消', '', closeModal), ok]);
}
function buildAssistantMcpConfig(asst) {
  const tpl = (asst && asst.mcpConfigTemplate) || { mcpServers: { tarsmind: { type: 'http', url: '/mcp', headers: { Authorization: 'Bearer <TARS_MIND_TOKEN>' } } } };
  return JSON.stringify(tpl, null, 2).split('<TARS_MIND_TOKEN>').join(S.token);
}
function buildAssistantOpenClawEntry(asst) {
  const tpl = (asst && asst.openclawEntryTemplate) || { url: '/mcp', transport: 'streamable-http', enabled: true, headers: { Authorization: 'Bearer <TARS_MIND_TOKEN>' } };
  return JSON.stringify(tpl, null, 2).split('<TARS_MIND_TOKEN>').join(S.token);
}
function assistantCurlExample(asst) {
  const tpl = (asst && asst.connectCurl) || '';
  return tpl.split('<TARS_MIND_TOKEN>').join(S.token);
}
async function registerAssistantConnection(name, client, note) {
  return api('/api/integrations/assistant/connect', 'POST', { name: name || '豆包助手（当前会话）', client: client || 'doubao-work', via: 'mcp+cli', note: note || '' });
}
function renderAssistantCard(p, asst) {
  const link = asst.link || {};
  const card = ce('div', 'card integration-card');
  const h = ce('div', 'card-head');
  h.appendChild(ce('h2', '', '🤖 当前助手直连（豆包 / 通用 MCP）'));
  h.appendChild(ce('span', 'badge ' + (link.connected ? 'ok' : ''), link.connected ? '已登记连接' : '尚未登记连接'));
  card.appendChild(h);
  card.appendChild(ce('p', 'muted small', 'TarsMind 通过本机 MCP 端点向外部助手开放工具（协作组织、知识库、导图、智能体等）。把下面的配置粘贴到当前助手的 MCP 设置，或让助手通过 CLI / curl 调用；连接成功后点击「登记当前助手已连接」，集成中心就会显示当前助手在线登记。'));
  if (link.connected) {
    const grid = ce('div', 'ig-grid');
    grid.appendChild(igKV('助手名称', link.name || '—'));
    grid.appendChild(igKV('客户端', link.client || '—'));
    grid.appendChild(igKV('接入方式', link.via || '—'));
    grid.appendChild(igKV('登记时间', fmtTime(link.connectedAt)));
    grid.appendChild(igKV('最近心跳', fmtTime(link.lastSeen)));
    grid.appendChild(igKV('MCP 工具数', String(asst.mcpToolsCount || 0) + ' 个'));
    if (link.note) grid.appendChild(igKV('备注', link.note));
    card.appendChild(grid);
  }
  const epRow = ce('div', 'ig-endpoint');
  epRow.appendChild(ce('span', 'ig-k', 'MCP 端点'));
  epRow.appendChild(ce('code', '', asst.endpoint || (location.origin + '/mcp')));
  card.appendChild(epRow);
  const pre = ce('pre', 'code-block', JSON.stringify(asst.mcpConfigTemplate || {}, null, 2));
  card.appendChild(pre);
  const btnRow = ce('div', 'ig-actions');
  btnRow.appendChild(btn('复制 MCP 配置（含本机令牌）', 'btn-primary btn-sm', () => copyText(buildAssistantMcpConfig(asst), '已复制 MCP 配置（含本机令牌，请勿公开分享）')));
  btnRow.appendChild(btn('复制 OpenClaw mcp.servers 片段', 'btn-sm btn-soft', () => copyText(buildAssistantOpenClawEntry(asst), '已复制 OpenClaw MCP 条目')));
  if (asst.connectCurl) btnRow.appendChild(btn('复制登记 curl', 'btn-sm btn-ghost', () => copyText(assistantCurlExample(asst), '已复制登记 curl 命令')));
  card.appendChild(btnRow);
  const toolsBox = ce('div', 'ig-tools');
  toolsBox.appendChild(ce('div', 'ig-tools-label', '已开放 MCP 工具（' + (asst.mcpToolsCount || (asst.mcpToolsPreview || []).length) + ' 个）'));
  toolsBox.appendChild(igChips((asst.mcpToolsPreview || []).slice(0, 16), '—'));
  if ((asst.mcpToolsPreview || []).length > 16) toolsBox.appendChild(ce('div', 'muted small', '另有 ' + ((asst.mcpToolsPreview || []).length - 16) + ' 个工具，可用 tarsmind_tools_catalog 或 MCP tools/list 查看'));
  card.appendChild(toolsBox);

  const regBox = ce('div', 'assistant-register');
  const nameIn = ce('input'); nameIn.value = link.name || '豆包助手（当前会话）'; nameIn.placeholder = '助手名称';
  const clientSel = ce('select'); [['doubao-work', '豆包办公 / 当前助手'], ['openclaw', 'OpenClaw'], ['claude', 'Claude / Claude Code'], ['cursor', 'Cursor'], ['custom', '其他 MCP 客户端']].forEach(([v, l]) => { const op = ce('option', '', l); op.value = v; if ((link.client || 'doubao-work') === v) op.selected = true; clientSel.appendChild(op); });
  const regBtn = btn(link.connected ? '更新连接登记' : '我已连接，登记当前助手', 'btn-sm btn-soft', () => {
    regBtn.disabled = true;
    integrationAction('正在登记当前助手连接状态…', async () => {
      const r = await registerAssistantConnection(nameIn.value.trim(), clientSel.value, '当前助手通过 TarsMind MCP 端点接入');
      S.integrations = S.integrations || {}; S.integrations.assistant = r.assistant || asst;
      return { toast: '已登记当前助手连接：' + (nameIn.value.trim() || '豆包助手（当前会话）') };
    }).finally(() => { regBtn.disabled = false; });
  });
  append(regBox, field('助手名称', nameIn), field('客户端类型', clientSel), regBtn);
  if (link.connected) regBox.appendChild(btn('解除登记', 'btn-sm btn-ghost', () => {
    integrationAction('正在解除助手连接登记…', async () => {
      await api('/api/integrations/assistant/disconnect', 'POST', {});
      return { toast: '已解除当前助手连接登记（不影响已复制的配置）' };
    });
  }));
  card.appendChild(regBox);
  card.appendChild(ce('div', 'muted small', '说明：登记用于集成中心展示与协作审计，不会代替 MCP 鉴权；MCP 请求必须携带 TarsMind 访问密钥。令牌只在本机浏览器内存中使用，请勿公开分享。'));
  return card;
}
function renderIntegrations() {
  const p = $('panel-integrations'); if (!p) return; clear(p);
  const head = ce('div', 'section-head');
  const hd = ce('div'); hd.appendChild(ce('h2', '', '集成中心 · OpenClaw 与当前助手'));
  hd.appendChild(ce('p', '', '自动发现本机 OpenClaw（配置文件 ~/.openclaw/openclaw.json、网关 127.0.0.1:18789、MCP servers），分析配置摘要但不展示任何 token / API Key / headers；可一键安装（npm）、备份并双向连接。也可以把当前助手（豆包）或任意 MCP 客户端直接接入 TarsMind。'));
  head.appendChild(hd);
  const topbtn = ce('div', 'kb-head-actions');
  topbtn.appendChild(btn('↻ 重新分析本机环境', 'btn-sm btn-soft', () => loadIntegrations(true)));
  head.appendChild(topbtn); p.appendChild(head);

  if (!S.integrations) {
    const c = ce('div', 'card empty-card');
    c.appendChild(ce('div', '', S.integrationsLoading ? '正在发现本机 OpenClaw 并分析配置（探测网关最长约 2 秒）…' : '尚未加载集成状态'));
    if (!S.integrationsLoading) c.appendChild(btn('开始分析', 'btn-soft btn-sm', () => loadIntegrations(true)));
    p.appendChild(c); return;
  }
  const ig = S.integrations; const an = ig.openclaw || {}; const asst = ig.assistant || {};
  if (S.integrationsLoading) {
    const loadCard = ce('div', 'card notice info', '正在重新分析本机 OpenClaw 配置与网关状态…');
    p.appendChild(loadCard);
  }
  if (S.lastIntegrationResult) {
    const resCard = ce('div', 'card notice ok ig-result');
    const rh = ce('div', 'ig-result-head');
    rh.appendChild(ce('strong', '', '最近一次集成操作结果'));
    rh.appendChild(btn('关闭', 'btn-sm btn-ghost', () => { S.lastIntegrationResult = null; renderIntegrations(); }));
    resCard.appendChild(rh);
    (S.lastIntegrationResult.notes || []).forEach(n => resCard.appendChild(ce('div', 'ig-result-line', '• ' + n)));
    if (S.lastIntegrationResult.backup) resCard.appendChild(ce('div', 'ig-result-line', '备份文件：' + S.lastIntegrationResult.backup));
    if (S.lastIntegrationResult.bridge) resCard.appendChild(ce('div', 'ig-result-line', '对话桥：' + (S.lastIntegrationResult.bridge.registered ? '已注册（' + (S.lastIntegrationResult.bridge.name || 'OpenClaw 对话桥') + ' · ' + (S.lastIntegrationResult.bridge.transport || 'stdio') + '）' : '未注册：' + (S.lastIntegrationResult.bridge.reason || '—'))));
    p.appendChild(resCard);
  }

  // OpenClaw 卡片
  const oc = ce('div', 'card integration-card');
  const oh = ce('div', 'card-head');
  const oht = ce('div', 'ig-title-wrap');
  oht.appendChild(ce('h2', '', '🦞 OpenClaw 本机自动发现与分析'));
  const badges = ce('div', 'ig-status-badges');
  badges.appendChild(ce('span', 'badge ' + (an.installed ? 'ok' : ''), an.installed ? '已安装' : '未安装'));
  badges.appendChild(ce('span', 'badge ' + (an.configFound ? (an.configValid ? 'ok' : 'err') : 'warn'), an.configFound ? (an.configValid ? '配置已解析' : '配置解析失败') : '未发现配置'));
  badges.appendChild(ce('span', 'badge ' + (an.gatewayReachable ? 'ok' : (an.configFound ? 'warn' : '')), an.gatewayReachable ? '网关已连通' : '网关未连通'));
  badges.appendChild(ce('span', 'badge ' + (an.tarsMindLinked ? 'teal' : ''), an.tarsMindLinked ? 'TarsMind MCP 已写入' : 'TarsMind 未连接'));
  oht.appendChild(badges); oh.appendChild(oht);
  const ocBtns = ce('div', 'ig-actions');
  ocBtns.appendChild(btn('重新分析', 'btn-sm', () => loadIntegrations(true)));
  const installBtn = btn(an.installed ? '更新 OpenClaw（npm）' : '安装 OpenClaw（npm）', 'btn-sm btn-soft', openClawInstallModal);
  if (S.integrationsLoading) installBtn.disabled = true;
  ocBtns.appendChild(installBtn);
  const cfgBtn = btn('一键连接 TarsMind ↔ OpenClaw', 'btn-sm btn-primary', openClawConfigureModal);
  if (S.integrationsLoading || (!an.installed && !an.configFound)) cfgBtn.disabled = true;
  ocBtns.appendChild(cfgBtn);
  if (an.tarsMindLinked) { const unBtn = btn('解除连接', 'btn-sm btn-ghost', openClawUnlinkModal); if (S.integrationsLoading) unBtn.disabled = true; ocBtns.appendChild(unBtn); }
  oh.appendChild(ocBtns);
  oc.appendChild(oh);
  if (!an.installed && !an.configFound) {
    oc.appendChild(ce('div', 'notice info', '本机还没有发现 OpenClaw。OpenClaw 是运行在本机的开源 AI 助手（Node.js 22+）；可以点击上方「安装 OpenClaw（npm）」通过 npm 安装，安装后按官方引导运行 openclaw onboard 初始化，再回来「重新分析」并一键连接。我们不会自动执行 curl | bash 之类的远程脚本。'));
  }
  const grid = ce('div', 'ig-grid');
  grid.appendChild(igKV('可执行文件', an.installed ? (an.version ? an.version + ' · ' + an.binaryPath : an.binaryPath) : '未检测到', true));
  grid.appendChild(igKV('MCP 对话桥支持', an.installed ? (an.mcpBridgeSupported ? '支持 openclaw mcp serve' : '不支持（请升级 npm 版 OpenClaw 或检查 PATH 中是否有新版入口）') : '未检测到'));
  grid.appendChild(igKV('配置文件', (an.configPath || '—') + (an.configFound ? '' : '（尚未创建）'), true));
  grid.appendChild(igKV('OpenClaw 网关', (an.gatewayUrl || 'http://127.0.0.1:18789') + (an.gatewayProbe ? ' · ' + an.gatewayProbe : ''), true));
  grid.appendChild(igKV('网关绑定 / 模式', (an.bind || 'loopback') + ' / ' + (an.mode || 'local')));
  grid.appendChild(igKV('网关鉴权', an.authMode ? an.authMode + (an.authConfigured ? '（已配置）' : '（未配置完整）') + (an.authUsesSecretRef ? ' · SecretRef' : '') : (an.authConfigured ? '已配置' : '未检测到')));
  grid.appendChild(igKV('OpenAI 兼容聊天端点', an.chatCompletionsEnabled ? '已开启（gateway.http.endpoints.chatCompletions）' : '默认关闭（可保持关闭；MCP 对接不依赖它）'));
  grid.appendChild(igKV('默认模型', an.modelPrimary || '—', true));
  grid.appendChild(igKV('Node.js / npm', (an.nodeVersion || '未检测到') + ' / ' + (an.npmAvailable ? (an.npmVersion || '可用') : '未检测到')));
  grid.appendChild(igKV('Skills / Plugins', (an.skillCount || 0) + ' / ' + (an.pluginCount || 0)));
  grid.appendChild(igKV('TarsMind MCP 连接', an.tarsMindLinked ? '已写入 mcp.servers.tarsmind' + (an.tarsMindEntry && an.tarsMindEntry.url ? ' · ' + an.tarsMindEntry.url : '') : '未写入'));
  oc.appendChild(grid);
  const subGrid = ce('div', 'ig-subgrid');
  const provBox = ce('div', 'ig-subcard'); provBox.appendChild(ce('div', 'ig-subtitle', '模型提供商' + ((an.providerNames || []).length ? '（' + an.providerNames.length + '）' : ''))); provBox.appendChild(igChips(an.providerNames, '未配置或未命名'));
  const chBox = ce('div', 'ig-subcard'); chBox.appendChild(ce('div', 'ig-subtitle', '渠道' + ((an.channelNames || []).length ? '（' + an.channelNames.length + '）' : ''))); chBox.appendChild(igChips(an.channelNames, '未检测到已启用渠道'));
  const agBox = ce('div', 'ig-subcard'); agBox.appendChild(ce('div', 'ig-subtitle', 'Agent' + ((an.agentIds || []).length ? '（' + an.agentIds.length + '）' : ''))); agBox.appendChild(igChips(an.agentIds, '未解析到 agents.list（可在 openclaw onboard 中确认）'));
  append(subGrid, provBox, chBox, agBox); oc.appendChild(subGrid);
  if ((an.mcpServers || []).length) {
    const mt = ce('div', 'ig-mcp-table');
    mt.appendChild(ce('div', 'ig-subtitle', 'mcp.servers（' + an.mcpServers.length + '）'));
    an.mcpServers.forEach(m => {
      const row = ce('div', 'ig-mcp-row' + (m.name === 'tarsmind' ? ' linked' : ''));
      row.appendChild(ce('span', 'ig-mcp-name', m.name));
      row.appendChild(ce('span', 'badge ' + (m.enabled ? 'ok' : ''), m.enabled ? '启用' : '停用'));
      row.appendChild(ce('span', 'badge', m.transport || '—'));
      row.appendChild(ce('span', 'ig-mcp-target', m.url || m.command || '—'));
      mt.appendChild(row);
    });
    oc.appendChild(mt);
  }
  if ((an.warnings || []).length) {
    const wbox = ce('div', 'ig-warnings');
    an.warnings.forEach(w => wbox.appendChild(ce('div', 'notice warn', '⚠ ' + w)));
    oc.appendChild(wbox);
  }
  oc.appendChild(ce('div', 'muted small', '分析时间：' + fmtTime(an.analyzedAt) + ' · 只展示配置结构与名称，不返回 token / password / headers / env 值；写回配置前自动生成 .bak-时间戳 备份。'));
  p.appendChild(oc);

  p.appendChild(renderAssistantCard(p, asst));
}
function renderWizardIntegration() {
  const body = $('wizardIntegrationBody'); if (!body) return; clear(body);
  if (!S.integrations) {
    body.appendChild(ce('div', 'muted small', S.integrationsLoading ? '正在发现本机 OpenClaw 与助手连接状态…' : '尚未获取集成状态'));
    const btns = ce('div', 'ig-actions');
    btns.appendChild(btn('重新分析', 'btn-sm btn-soft', () => loadIntegrations(true)));
    body.appendChild(btns); return;
  }
  const an = S.integrations.openclaw || {}; const link = (S.integrations.assistant || {}).link || {};
  const lines = ce('div', 'wiz-ig-lines');
  const igStatus = (an.installed ? ('已安装 ' + (an.version || '')) : (an.configFound ? '发现配置' : '未安装')) + ' · ' + (an.tarsMindLinked ? '已连接 TarsMind' : '未连接') + ' · 网关' + (an.gatewayReachable ? '已连通' : '未连通');
  const l1 = ce('div', 'wiz-ig-line'); append(l1, ce('span', 'badge ' + (an.installed || an.configFound ? 'ok' : ''), 'OpenClaw'), ce('span', '', igStatus));
  const l2 = ce('div', 'wiz-ig-line'); append(l2, ce('span', 'badge ' + (link.connected ? 'ok' : ''), '当前助手'), ce('span', '', link.connected ? (link.name + ' · 已登记连接') : '尚未登记连接（可复制 MCP 配置直连）'));
  append(lines, l1, l2); body.appendChild(lines);
  const btns = ce('div', 'ig-actions');
  btns.appendChild(btn('重新分析', 'btn-sm', () => loadIntegrations(true)));
  if (an.installed || an.configFound) btns.appendChild(btn('配置 OpenClaw 连接', 'btn-sm btn-primary', openClawConfigureModal));
  else if (an.npmAvailable) btns.appendChild(btn('安装 OpenClaw', 'btn-sm btn-soft', openClawInstallModal));
  btns.appendChild(btn('复制助手 MCP 配置', 'btn-sm btn-soft', () => copyText(buildAssistantMcpConfig((S.integrations.assistant || {})), '已复制 MCP 配置（含本机令牌）')));
  if (S.org) btns.appendChild(btn('进入集成中心', 'btn-sm btn-ghost', () => { showApp(); switchTab('integrations'); }));
  body.appendChild(btns);
  if (!an.installed && !an.configFound && !an.npmAvailable) body.appendChild(ce('div', 'muted small', an.installHint || '请先安装 Node.js 22+ 与 npm'));
}

/* ---------- modals ---------- */
function openModal(title, bodyNodes, footNodes) {
  S.modalOpen = true;
  $('modalTitle').textContent = title;
  const body = $('modalBody'); clear(body); bodyNodes.forEach(n => n && body.appendChild(n));
  const foot = $('modalFoot'); clear(foot); footNodes.forEach(n => n && foot.appendChild(n));
  $('modal').classList.remove('hidden');
}
function closeModal() {
  S.modalOpen = false; $('modal').classList.add('hidden'); clear($('modalBody')); clear($('modalFoot'));
  if (S.pendingRender) { S.pendingRender = false; refreshOrgSilent(); }
}
function field(labelText, control, full) {
  const f = ce('label', 'field' + (full ? ' full' : ''));
  f.appendChild(ce('span', 'field-label', labelText));
  f.appendChild(control);
  return f;
}
function openModeModal() {
  if (!S.org) return;
  let pick = currentMode().id;
  const body = ce('div', 'form');
  const running = !!S.org.running;
  body.appendChild(ce('div', 'notice info', '切换协作模式会立即更新角色分工、后续规划 / 复盘提示词与可用操作；不会清空已有部门、任务、产物与历史。' + (running ? ' 当前有周期在运行，需等待结束后再切换。' : '')));
  const grid = ce('div', 'mode-picker modal-modes');
  const desc = ce('div', 'mode-desc-box');
  const applyCb = ce('input'); applyCb.type = 'checkbox'; applyCb.checked = true;
  const applyLab = ce('label', 'check'); append(applyLab, applyCb, document.createTextNode('同时应用新模式的默认「自动审批计划 / 自动复盘」开关'));
  const refresh = () => {
    clear(grid);
    (S.modes && S.modes.length ? S.modes : MODE_FALLBACK).forEach(sp => {
      const card = ce('button', 'mode-card ' + modeColorClass(sp) + (sp.id === pick ? ' sel' : ''));
      card.type = 'button';
      const top = ce('div', 'mode-card-top');
      append(top, ce('span', 'mode-ico', sp.icon || '✦'), ce('span', 'mode-name', sp.name));
      if (sp.id === pick) top.appendChild(ce('span', 'mode-check', '✓'));
      card.appendChild(top);
      card.appendChild(ce('div', 'mode-tagline', sp.tagline || ''));
      const chips = ce('div', 'mode-chips');
      chips.appendChild(ce('span', 'mode-mini', sp.defaultAutoApprove ? '默认自动批准' : '默认人工审批'));
      chips.appendChild(ce('span', 'mode-mini', sp.defaultAutoReplan ? '默认自动复盘' : '默认手动复盘'));
      if (sp.autoRunAllowed) chips.appendChild(ce('span', 'mode-mini hot', '可自动连续推进'));
      card.appendChild(chips);
      card.onclick = () => { pick = sp.id; refresh(); };
      grid.appendChild(card);
    });
    const sp = modeSpec(pick); clear(desc);
    desc.appendChild(ce('div', 'mode-desc-title', (sp.icon || '✦') + ' ' + sp.name + ' — ' + (sp.tagline || '')));
    desc.appendChild(ce('div', 'mode-desc-text', sp.description || ''));
    const roles = ce('div', 'mode-desc-roles');
    [['战略归属', sp.strategyOwner], ['最终拍板', sp.decisionOwner], ['AI 角色', sp.ceoRole], ['人类角色', sp.humanRole]].forEach(([k, v]) => { if (v) roles.appendChild(ce('span', 'role-pill', k + '：' + v)); });
    desc.appendChild(roles);
  };
  refresh();
  body.appendChild(grid); body.appendChild(desc); body.appendChild(applyLab);
  const ok = btn('确认切换模式', 'btn-primary', () => {
    ok.disabled = true; closeModal();
    orgAction('正在切换协作模式…', async () => {
      const r = await api('/api/projects/' + S.pid + '/org/mode', 'POST', { mode: pick, applyDefaults: applyCb.checked });
      return { toast: '协作模式已切换为「' + modeSpec(pick).name + '」：' + modeSpec(pick).tagline };
    });
  });
  if (running) ok.disabled = true;
  openModal('切换协作模式', [body], [btn('取消', '', closeModal), ok]);
}
function openTaskEditModal(t) {
  const grid = ce('div', 'modal-form-grid');
  const titleIn = ce('input'); titleIn.value = t.title || '';
  const descIn = ce('textarea'); descIn.rows = 3; descIn.value = t.description || '';
  const assignee = ce('select'); S.agents.forEach(a => { const o = ce('option', '', a.name + (a.role ? ' · ' + a.role : '')); o.value = a.id; if (a.id === t.assigneeAgentId) o.selected = true; assignee.appendChild(o); });
  if (!S.agents.find(a => a.id === t.assigneeAgentId)) { const o = ce('option', '', t.assigneeAgentId); o.value = t.assigneeAgentId; o.selected = true; assignee.appendChild(o); }
  const reviewer = ce('select'); { const o = ce('option', '', '自动校验（不指定复核智能体）'); o.value = ''; reviewer.appendChild(o); }
  S.agents.forEach(a => { const o = ce('option', '', a.name); o.value = a.id; if (a.id === t.reviewerAgentId) o.selected = true; reviewer.appendChild(o); });
  const prio = ce('select'); [[1, 'P1 最高'], [2, 'P2 较高'], [3, 'P3 普通']].forEach(([v, l]) => { const o = ce('option', '', l); o.value = String(v); if ((t.priority || 2) === v) o.selected = true; prio.appendChild(o); });
  const maxA = ce('input'); maxA.type = 'number'; maxA.min = '1'; maxA.max = '5'; maxA.value = String(t.maxAttempts || 2);
  const statusSel = ce('select');
  { const o = ce('option', '', '（保持当前：' + ((TASK_ST[t.status] || {}).label || t.status) + '）'); o.value = ''; statusSel.appendChild(o); }
  [['ready', '重新排队（ready）'], ['pending', '等待依赖（pending）'], ['blocked', '阻塞（blocked）'], ['skipped', '跳过（skipped）'], ['failed', '标记失败（failed）']].forEach(([v, l]) => { const o = ce('option', '', l); o.value = v; statusSel.appendChild(o); });
  const gate = ce('input'); gate.type = 'checkbox'; gate.checked = !!t.humanGate;
  const gateLab = ce('label', 'check'); append(gateLab, gate, document.createTextNode('启用人工关口（执行前必须由人类决策）'));
  const qIn = ce('input'); qIn.value = t.decisionQuestion || ''; qIn.placeholder = '向人类提出的问题';
  const proofIn = ce('textarea'); proofIn.rows = 2; proofIn.value = (t.expectedProof || []).join('\n'); proofIn.placeholder = '每行一条预期证据';
  const noteIn = ce('textarea'); noteIn.rows = 2; noteIn.value = t.decisionNote || ''; noteIn.placeholder = '人类补充备注/决策（会注入 Worker 上下文）';
  append(grid, field('任务标题', titleIn, true), field('任务描述', descIn, true), field('执行智能体（改派）', assignee), field('复核智能体', reviewer), field('优先级', prio), field('最大尝试次数', maxA), field('状态调整', statusSel), field('', gateLab), field('人工关口问题', qIn, true), field('预期证据（每行一条）', proofIn, true), field('人类补充备注 / 决策', noteIn, true));
  const save = btn('保存修改', 'btn-primary', () => {
    if (!titleIn.value.trim()) { toast('标题不能为空', 'warn'); return; }
    const patch = {
      title: titleIn.value.trim(), description: descIn.value, assigneeAgentId: assignee.value, reviewerAgentId: reviewer.value,
      priority: Number(prio.value), maxAttempts: Number(maxA.value), humanGate: gate.checked,
      decisionQuestion: qIn.value, decisionNote: noteIn.value,
      expectedProof: proofIn.value.split('\n').map(x => x.trim()).filter(Boolean)
    };
    if (statusSel.value) patch.status = statusSel.value;
    save.disabled = true;
    closeModal();
    quickPatchTask(t, patch, '任务已更新');
  });
  // 关闭后保存会立即触发 orgAction，需要 modalOpen=false 已生效
  openModal('编辑任务 · ' + t.title, [grid], [btn('取消', '', closeModal), save]);
}
function openTakeoverModal(t) {
  const ta = ce('textarea'); ta.rows = 5; ta.placeholder = '必须填写交付说明与证据（例如：已完成整理并核对来源；附三条结论…）。这会作为人工证据写入任务记录。';
  const body = ce('div', 'form'); append(body, ce('p', 'muted small', '人工接管后任务直接标记为完成，复核状态记为 human，不伪造 AI 输出；如 Worker 后台返回结果会另附保留，以人工交付为准。'), field('交付说明 / 证据（必填）', ta));
  const ok = btn('确认接管并交付', 'btn-primary', () => {
    const note = ta.value.trim();
    if (!note) { toast('请填写交付说明', 'warn'); ta.focus(); return; }
    ok.disabled = true; closeModal();
    orgAction('正在记录人工交付…', async () => { await api('/api/projects/' + S.pid + '/org/tasks/' + encodeURIComponent(t.id) + '/takeover', 'POST', { note }); return { toast: '已由人类接管并交付任务「' + t.title + '」' }; });
  });
  openModal('人工接管任务', [body], [btn('取消', '', closeModal), ok]);
}
function openReplanModal() {
  const ta = ce('textarea'); ta.rows = 4; ta.placeholder = '可选：告诉 CEO 复盘时重点关注什么（例如：把调研结论转成两周实施清单；不要重复已完成任务）。';
  const body = ce('div', 'form'); append(body, ce('p', 'muted small', 'CEO 会读取当前 OKR 进度、任务结果/失败原因、人类决策与未消费指令，然后追加新任务或调整未完成任务；复盘后自动同步导图。'), field('复盘附加要求（可选）', ta));
  const ok = btn('让 CEO 复盘', 'btn-primary', () => {
    ok.disabled = true; closeModal();
    orgAction('CEO 智能体正在复盘目标、证据与 OKR 进度…', async () => {
      const r = await api('/api/projects/' + S.pid + '/org/replan', 'POST', { instruction: ta.value.trim() });
      return { toast: 'CEO 复盘完成：' + String((r && r.summary) || '已更新任务').slice(0, 120) };
    });
  });
  openModal('CEO 复盘（Agential OKR 闭环）', [body], [btn('取消', '', closeModal), ok]);
}
function openResetModal() {
  const body = ce('div', 'form');
  body.appendChild(ce('div', 'notice warn', '重置会清空当前协作组织（部门、OKR、任务、决策、共享产物登记与导图投影分支），但不会删除已生成的快照与共享目录文件。历史快照仍可在主编辑器「快照」里回滚找回。'));
  const ok = btn('确认重置', 'btn-danger', () => {
    ok.disabled = true; closeModal();
    orgAction('正在重置协作组织…', async () => { await api('/api/projects/' + S.pid + '/org/reset', 'POST', {}); return { toast: '协作组织已重置' }; });
  });
  openModal('重置协作组织？', [body], [btn('取消', '', closeModal), ok]);
}

/* ---------- events ---------- */
function bindEvents() {
  $('projSelect').addEventListener('change', async () => {
    const pid = $('projSelect').value; if (!pid || pid === S.pid) return;
    await selectProject(pid);
  });
  $('sideTabs').addEventListener('click', e => { const b = e.target.closest('.side-tab'); if (b) switchTab(b.dataset.tab); });
  $('tabsBar').addEventListener('click', e => { const b = e.target.closest('.tab-btn'); if (b) switchTab(b.dataset.tab); });
  $('btnWizardPlan').addEventListener('click', submitWizard);
  $('btnWizardCancel').addEventListener('click', () => { S.wizardReplan = false; if (S.org) { showApp(); renderAll(); } });
  ['wGoal', 'wCharter', 'wInstruction', 'wCeo'].forEach(id => $(id).addEventListener('input', saveDraft));
  $('wAutoApprove').addEventListener('change', saveDraft); $('wAutoReplan').addEventListener('change', saveDraft);
  ['wKbEnabled', 'wKbDoc', 'wKbMindmap', 'wKbShared'].forEach(id => { const el = $(id); if (el) el.addEventListener('change', () => { if (id === 'wKbEnabled') $('wKbAutoRow').classList.toggle('dim', !el.checked); }); });
  $('modalClose').addEventListener('click', closeModal);
  $('modalMask').addEventListener('click', closeModal);
  document.addEventListener('keydown', e => { if (e.key === 'Escape' && S.modalOpen) closeModal(); });
  document.addEventListener('focusout', () => { setTimeout(() => { if (S.pendingRender && !S.modalOpen && !isTypingInPanels()) { S.pendingRender = false; refreshOrgSilent(); } }, 260); });
  try { const saved = localStorage.getItem('tm-org-tab'); if (saved && VALID_TABS.includes(saved)) S.tab = saved; } catch (_) {}
}

boot();