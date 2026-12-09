/* xpanel 控制台前端：无框架，hash 路由 + 模板字符串。 */
'use strict';

const app = document.getElementById('app');

const state = {
  me: null,
  username: '',
  timer: null,
  lastPage: '',
};

/* ---------------- 基础工具 ---------------- */

/* ---------------- 主题 ---------------- */

const THEME_KEY = 'xpanel-theme';
const mqLight = window.matchMedia ? window.matchMedia('(prefers-color-scheme: light)') : null;

function themePref() {
  const v = localStorage.getItem(THEME_KEY);
  return v === 'light' || v === 'dark' ? v : 'system';
}

function resolvedTheme() {
  const p = themePref();
  if (p === 'system') return mqLight && mqLight.matches ? 'light' : 'dark';
  return p;
}

function applyTheme() {
  document.documentElement.dataset.theme = resolvedTheme();
  const meta = document.querySelector('meta[name="theme-color"]');
  if (meta) meta.content = resolvedTheme() === 'light' ? '#f2f5fa' : '#0a0e17';
}

function setThemePref(p) {
  if (p === 'system') localStorage.removeItem(THEME_KEY); else localStorage.setItem(THEME_KEY, p);
  applyTheme();
}

function cssVar(name) {
  return getComputedStyle(document.documentElement).getPropertyValue(name).trim() || '#888';
}

if (mqLight && mqLight.addEventListener) {
  mqLight.addEventListener('change', () => { if (themePref() === 'system') applyTheme(); });
}
applyTheme();


function esc(s) {
  return String(s == null ? '' : s)
    .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;').replace(/'/g, '&#39;');
}

function fmtBytes(v) {
  v = Number(v) || 0;
  if (v < 1024) return v + ' B';
  const units = ['KB', 'MB', 'GB', 'TB', 'PB'];
  let i = -1;
  do { v /= 1024; i++; } while (v >= 1024 && i < units.length - 1);
  return v.toFixed(v >= 100 ? 0 : 1) + ' ' + units[i];
}

function fmtDate(ts) {
  if (!ts) return '—';
  const d = new Date(ts * 1000);
  const p = n => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
}

function fmtDay(ts) {
  if (!ts) return '—';
  const d = new Date(ts * 1000);
  const p = n => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}

function relTime(ts) {
  if (!ts) return '从未';
  const s = Math.max(0, Math.floor(Date.now() / 1000) - ts);
  if (s < 15) return '刚刚';
  if (s < 60) return s + ' 秒前';
  if (s < 3600) return Math.floor(s / 60) + ' 分钟前';
  if (s < 86400) return Math.floor(s / 3600) + ' 小时前';
  return Math.floor(s / 86400) + ' 天前';
}

function fmtUptime(s) {
  s = Number(s) || 0;
  if (s < 60) return s + ' 秒';
  const d = Math.floor(s / 86400), h = Math.floor((s % 86400) / 3600), m = Math.floor((s % 3600) / 60);
  if (d > 0) return `${d} 天 ${h} 小时`;
  if (h > 0) return `${h} 小时 ${m} 分`;
  return m + ' 分';
}

function quotaInfo(u) {
  const used = (u.used_up || 0) + (u.used_down || 0);
  const total = u.quota_bytes || 0;
  const pct = total > 0 ? Math.min(100, used / total * 100) : 0;
  return { used, total, pct };
}

function userStatus(u) {
  if (!u.enabled) return { text: '已禁用', cls: 'bad' };
  const now = Date.now() / 1000;
  if (u.expires_at > 0 && u.expires_at <= now) return { text: '已到期', cls: 'warn' };
  const { used, total } = quotaInfo(u);
  if (total > 0 && used >= total) return { text: '流量用尽', cls: 'warn' };
  return { text: '正常', cls: 'ok' };
}

function nodeStatus(n) {
  if (!n.enabled) return { text: '已停用', cls: 'offline' };
  if (n.status === 'online') return { text: '在线', cls: 'online' };
  if (n.status === 'offline') return { text: '离线', cls: 'offline' };
  return { text: '未接入', cls: 'never' };
}

async function api(method, path, body, opts) {
  opts = opts || {};
  const res = await fetch(path, {
    method,
    credentials: 'same-origin',
    headers: {
      'Content-Type': opts.raw ? 'application/octet-stream' : 'application/json',
      'X-XP-Request': '1',
    },
    body: body === undefined ? undefined : (opts.raw ? body : JSON.stringify(body)),
  });
  const text = await res.text();
  let data = null;
  try { data = text ? JSON.parse(text) : null; } catch (e) { data = { raw: text }; }
  if (res.status === 401 && path !== '/api/login') {
    state.me = null;
    renderLogin();
    throw new Error('未登录');
  }
  if (!res.ok) {
    const msg = (data && (data.error || data.raw)) || ('HTTP ' + res.status);
    throw new Error(msg);
  }
  return data;
}

/* ---------------- UI 基础组件 ---------------- */

const ICONS = {
  overview: '<path d="M3 12h4l3 8 4-16 3 8h4"/>',
  nodes: '<rect x="3" y="4" width="18" height="7" rx="2"/><rect x="3" y="13" width="18" height="7" rx="2"/><path d="M7 7.5h.01M7 16.5h.01"/>',
  users: '<path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M22 21v-2a4 4 0 0 0-3-3.87"/><path d="M16 3.13a4 4 0 0 1 0 7.75"/>',
  settings: '<circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06A1.65 1.65 0 0 0 9 4.6h.09A1.65 1.65 0 0 0 10 3.09V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06A1.65 1.65 0 0 0 19.4 9v.09a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z"/>',
  plus: '<path d="M12 5v14M5 12h14"/>',
  refresh: '<path d="M21 12a9 9 0 1 1-2.64-6.36"/><path d="M21 3v6h-6"/>',
  copy: '<rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/>',
  trash: '<path d="M3 6h18"/><path d="M8 6V4a1 1 0 0 1 1-1h6a1 1 0 0 1 1 1v2"/><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6"/>',
  back: '<path d="M19 12H5"/><path d="M12 19l-7-7 7-7"/>',
  qr: '<rect x="3" y="3" width="7" height="7" rx="1"/><rect x="14" y="3" width="7" height="7" rx="1"/><rect x="3" y="14" width="7" height="7" rx="1"/><path d="M14 14h3v3h-3zM20 14h1M14 20h1M18 18h3v3h-3z"/>',
  download: '<path d="M12 3v12"/><path d="M7 10l5 5 5-5"/><path d="M4 21h16"/>',
  upload: '<path d="M12 21V9"/><path d="M7 14l5-5 5 5"/><path d="M4 3h16"/>',
  logout: '<path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4"/><path d="M16 17l5-5-5-5"/><path d="M21 12H9"/>',
  shield: '<path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z"/>',
};

function icon(name, size = 18) {
  return `<svg viewBox="0 0 24 24" width="${size}" height="${size}" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">${ICONS[name] || ''}</svg>`;
}

function toast(msg, kind) {
  let box = document.querySelector('.toasts');
  if (!box) {
    box = document.createElement('div');
    box.className = 'toasts';
    document.body.appendChild(box);
  }
  const el = document.createElement('div');
  el.className = 'toast ' + (kind || '');
  el.textContent = msg;
  box.appendChild(el);
  setTimeout(() => { el.style.opacity = '0'; el.style.transition = 'opacity .25s'; }, 2600);
  setTimeout(() => el.remove(), 3000);
}

async function copyText(text, label) {
  try {
    await navigator.clipboard.writeText(text);
    toast((label || '已复制') + ' ✓', 'ok');
  } catch (e) {
    const ta = document.createElement('textarea');
    ta.value = text; document.body.appendChild(ta); ta.select();
    try { document.execCommand('copy'); toast((label || '已复制') + ' ✓', 'ok'); }
    catch (err) { toast('复制失败，请手动选择', 'err'); }
    ta.remove();
  }
}

function openModal({ title, body, foot, wide, onMount }) {
  const back = document.createElement('div');
  back.className = 'modal-backdrop';
  back.innerHTML = `<div class="modal${wide ? ' wide' : ''}">
    <div class="modal-head"><h3>${esc(title)}</h3><button class="x" aria-label="关闭">✕</button></div>
    <div class="modal-body">${body}</div>
    ${foot ? `<div class="modal-foot">${foot}</div>` : ''}
  </div>`;
  document.body.appendChild(back);
  const close = () => back.remove();
  back.querySelector('.x').onclick = close;
  back.addEventListener('mousedown', e => { if (e.target === back) close(); });
  document.addEventListener('keydown', function onKey(e) {
    if (e.key === 'Escape') { close(); document.removeEventListener('keydown', onKey); }
  });
  if (onMount) onMount(back.querySelector('.modal'), close);
  return close;
}

function confirmDialog(title, message, danger) {
  return new Promise(resolve => {
    const close = openModal({
      title,
      body: `<p style="color:var(--text-2);margin:0">${esc(message)}</p>`,
      foot: `<button class="btn" data-x="cancel">取消</button>
             <button class="btn ${danger ? 'btn-danger' : 'btn-primary'}" data-x="ok">确认</button>`,
      onMount(m, closeFn) {
        m.querySelector('[data-x=cancel]').onclick = () => { closeFn(); resolve(false); };
        m.querySelector('[data-x=ok]').onclick = () => { closeFn(); resolve(true); };
      },
    });
  });
}

function qrSvg(text, size = 132) {
  if (typeof qrcode !== 'function') return '';
  const q = qrcode(0, 'M');
  q.addData(text);
  q.make();
  return q.createSvgTag({ cellSize: 3, margin: 0, scalable: true })
    .replace('<svg', `<svg style="width:${size}px;height:${size}px;background:#fff;border-radius:8px;padding:6px"`);
}

/* ---------------- 布局 ---------------- */

function shell(active, title, bodyHTML, actionsHTML) {
  const nav = [
    ['overview', '概览', '#/overview'],
    ['nodes', '节点', '#/nodes'],
    ['users', '用户', '#/users'],
    ['settings', '设置', '#/settings'],
  ];
  const navHTML = nav.map(([key, label, href]) =>
    `<a class="nav-item ${active === key ? 'active' : ''}" href="${href}">${icon(key)}<span>${label}</span></a>`).join('');
  const mobileHTML = nav.map(([key, label, href]) =>
    `<a class="${active === key ? 'active' : ''}" href="${href}">${icon(key, 20)}<span>${label}</span></a>`).join('');

  app.innerHTML = `
  <div class="layout">
    <aside class="sidebar">
      <div class="brand">
        <div class="brand-mark">${icon('shield', 18)}</div>
        <div><div class="brand-name">${esc(state.panelName || 'xpanel')}</div>
        <div class="brand-ver">v${esc(state.version || '0.1.0')}</div></div>
      </div>
      <nav class="nav">${navHTML}</nav>
      <div class="sidebar-foot">
        <span class="dot"></span>
        <span>${esc(state.username || 'admin')}</span>
        <button class="btn btn-ghost btn-sm" id="logout" style="margin-left:auto" title="退出登录">${icon('logout', 15)}</button>
      </div>
    </aside>
    <div class="main">
      <div class="topbar">
        <h2>${esc(title)}</h2>
        <div class="spacer"></div>
        ${actionsHTML || ''}
      </div>
      <div class="page" id="page">${bodyHTML}</div>
    </div>
  </div>
  <nav class="mobile-nav">${mobileHTML}</nav>`;

  const lo = document.getElementById('logout');
  if (lo) lo.onclick = async () => {
    try { await api('POST', '/api/logout', {}); } catch (e) {}
    state.me = null;
    renderLogin();
  };
}

function setAutoRefresh(fn, ms) {
  if (state.timer) clearInterval(state.timer);
  state.timer = setInterval(() => {
    if (document.hidden) return;
    const page = document.getElementById('page');
    if (!page) return;
    fn();
  }, ms);
}

function stopAutoRefresh() {
  if (state.timer) { clearInterval(state.timer); state.timer = null; }
}

/* ---------------- 登录 ---------------- */

function renderLogin(err) {
  stopAutoRefresh();
  app.innerHTML = `
  <div class="login-wrap">
    <div class="login-card">
      <div class="login-logo">${icon('shield', 22)}</div>
      <h1>xpanel</h1>
      <p class="sub">控制面 · 节点 agent 架构</p>
      <form id="login-form" autocomplete="on">
        <div class="field"><label>用户名</label>
          <input class="input" name="username" id="login-user" autocomplete="username" autofocus></div>
        <div class="field"><label>密码</label>
          <input class="input" type="password" name="password" id="login-pass" autocomplete="current-password"></div>
        <button class="btn btn-primary" type="submit">登录</button>
        <div class="login-err" id="login-err">${err ? esc(err) : ''}</div>
      </form>
    </div>
  </div>`;
  document.getElementById('login-form').onsubmit = async e => {
    e.preventDefault();
    const errEl = document.getElementById('login-err');
    errEl.textContent = '';
    try {
      await api('POST', '/api/login', {
        username: document.getElementById('login-user').value.trim(),
        password: document.getElementById('login-pass').value,
      });
      await boot();
    } catch (ex) {
      errEl.textContent = ex.message;
    }
  };
}

/* ---------------- 启动与路由 ---------------- */

async function boot() {
  try {
    const me = await api('GET', '/api/me');
    state.me = me;
    state.username = me.username;
    state.version = me.version;
    state.panelName = me.panel;
    route();
  } catch (e) { /* 401 已在 api() 里处理 */ }
}

function route() {
  const hash = location.hash.replace(/^#/, '') || '/overview';
  const parts = hash.split('/').filter(Boolean);
  const page = parts[0] || 'overview';
  const id = parts[1] ? Number(parts[1]) : null;
  if (page === 'nodes' && id) return renderNodeDetail(id);
  if (page === 'users' && id) return renderUserDetail(id);
  if (page === 'nodes') return renderNodes();
  if (page === 'users') return renderUsers();
  if (page === 'settings') return renderSettings();
  return renderOverview();
}

/* ---------------- 概览 ---------------- */

function chartSVG(labels, ups, downs) {
  const n = labels.length;
  const W = 640, H = 132, pad = 6;
  const totals = labels.map((_, i) => (ups[i] || 0) + (downs[i] || 0));
  const max = Math.max(1, ...totals);
  const bw = (W - pad * 2) / n;
  const cDown = cssVar('--accent-2'), cUp = cssVar('--accent'), cAxis = cssVar('--muted');
  let bars = '';
  for (let i = 0; i < n; i++) {
    const upH = (ups[i] || 0) / max * (H - 20);
    const dnH = (downs[i] || 0) / max * (H - 20);
    const x = pad + i * bw + bw * 0.18;
    const w = bw * 0.64;
    const yDown = H - 4 - upH - dnH;
    const yUp = H - 4 - upH;
    bars += `<rect x="${x}" y="${yDown.toFixed(1)}" width="${w.toFixed(1)}" height="${dnH.toFixed(1)}" rx="2" fill="${cDown}" opacity=".85"/>`;
    bars += `<rect x="${x}" y="${yUp.toFixed(1)}" width="${w.toFixed(1)}" height="${upH.toFixed(1)}" rx="2" fill="${cUp}" opacity=".9"/>`;
  }
  const ticks = n > 4 ? [0, Math.floor((n - 1) / 2), n - 1] : [0, n - 1];
  let axis = '';
  for (const i of ticks) {
    const isLast = i === n - 1, isFirst = i === 0;
    const x = isLast ? W - 2 : isFirst ? pad : pad + i * bw + bw / 2;
    const anchor = isFirst ? 'start' : isLast ? 'end' : 'middle';
    axis += `<text x="${x.toFixed(1)}" y="${H + 9}" font-size="9" fill="${cAxis}" text-anchor="${anchor}">${labels[i]}</text>`;
  }
  return `<svg class="chart" viewBox="0 0 ${W} ${H + 14}" preserveAspectRatio="none">${bars}${axis}</svg>`;
}

async function renderOverview() {
  stopAutoRefresh();
  let d;
  try { d = await api('GET', '/api/overview'); } catch (e) { return; }
  const t = d.totals;
  state.panelName = d.panel_name;

  const cards = [
    ['节点在线', `${t.nodes_online}/${t.nodes}`, `已启用 ${t.nodes_active} 台`, 'nodes'],
    ['用户', String(t.users), `启用 ${t.users_active} 人`, 'users'],
    ['今日流量', fmtBytes(t.today_up + t.today_down), `↑ ${fmtBytes(t.today_up)} ↓ ${fmtBytes(t.today_down)}`, 'overview'],
    ['累计流量', fmtBytes(t.up + t.down), `近 14 天 ${fmtBytes(t.series_up + t.series_down)}`, 'overview'],
  ].map(([label, value, sub, href]) => href && href !== 'overview' ? `
    <a class="stat-card" href="#/${href}">
      <div class="stat-label">${esc(label)}</div>
      <div class="stat-value">${esc(value)}</div>
      <div class="stat-sub">${esc(sub)}</div>
    </a>` : `
    <div class="stat-card">
      <div class="stat-label">${esc(label)}</div>
      <div class="stat-value">${esc(value)}</div>
      <div class="stat-sub">${esc(sub)}</div>
    </div>`).join('');

  const nodesHTML = (d.nodes || []).length
    ? d.nodes.map(n => {
      const st = nodeStatus(n);
      return `<div class="list-row" data-node="${n.id}" style="cursor:pointer">
        <span class="status-dot ${st.cls}"></span>
        <div class="grow">
          <div class="title">${esc(n.name)} <span class="chip mono">${esc(n.transport)}/${esc(n.security)}</span></div>
          <div class="meta"><span>${esc(n.address)}:${n.port}</span><span>${esc(st.text)}</span>
          ${n.status === 'online' ? `<span>流量 ↑${fmtBytes(n.net_up)} ↓${fmtBytes(n.net_down)}</span>` : ''}</div>
        </div>
        <div class="meta" style="text-align:right">${n.status === 'online'
          ? `<span>CPU ${n.cpu_pct.toFixed(0)}%</span><span>内存 ${n.mem_pct.toFixed(0)}%</span>` : ''}</div>
      </div>`;
    }).join('')
    : `<div class="empty">还没有节点<br><a class="btn btn-primary" href="#/nodes">去添加第一台节点</a></div>`;

  const topHTML = (d.top_users || []).length
    ? d.top_users.map(u => {
      const { used, total } = quotaInfo(u);
      return `<div class="list-row" data-user="${u.id}" style="cursor:pointer">
        <div class="grow"><div class="title">${esc(u.name)}</div>
        <div class="meta"><span>${fmtBytes(used)}${total ? ' / ' + fmtBytes(total) : '（不限量）'}</span></div></div>
        <a class="btn btn-ghost btn-sm" href="#/users/${u.id}">详情</a>
      </div>`;
    }).join('')
    : `<div class="empty">还没有用户<br><a class="btn btn-primary" href="#/users">去创建用户</a></div>`;

  shell('overview', '概览',
    `<div class="cards">${cards}</div>
     <div class="panel">
       <div class="panel-head"><h3>近 14 天流量</h3><div class="spacer"></div>
         <span class="chip">↑ 上行</span><span class="chip">↓ 下行</span></div>
       <div class="panel-body">${chartSVG(d.series.labels, d.series.up, d.series.down)}</div>
     </div>
     <div class="grid2" style="gap:16px;margin-top:16px">
       <div class="panel" style="margin:0"><div class="panel-head"><h3>节点</h3><div class="spacer"></div>
         <a class="btn btn-ghost btn-sm" href="#/nodes">全部</a></div>
         <div class="list">${nodesHTML}</div></div>
       <div class="panel" style="margin:0"><div class="panel-head"><h3>用量 Top 5</h3><div class="spacer"></div>
         <a class="btn btn-ghost btn-sm" href="#/users">全部</a></div>
         <div class="list">${topHTML}</div></div>
     </div>`,
    `<button class="btn btn-ghost btn-sm" id="refresh">${icon('refresh', 15)} 刷新</button>`);

  document.getElementById('refresh').onclick = () => renderOverview();
  document.querySelectorAll('[data-node]').forEach(el => el.onclick = () => { location.hash = '#/nodes/' + el.dataset.node; });
  document.querySelectorAll('[data-user]').forEach(el => el.onclick = () => { location.hash = '#/users/' + el.dataset.user; });

  setAutoRefresh(() => {
    if (location.hash.replace(/^#/, '') === '/overview' || location.hash === '') renderOverview();
  }, 20000);
}

/* ---------------- 节点列表 ---------------- */

async function renderNodes() {
  stopAutoRefresh();
  let d;
  try { d = await api('GET', '/api/nodes'); } catch (e) { return; }
  const nodes = d.nodes || [];

  const grid = nodes.length ? nodes.map(n => {
    const st = nodeStatus(n);
    return `<div class="node-card${n.enabled ? '' : ' off'}" data-id="${n.id}">
      <div class="node-top">
        <span class="status-dot ${st.cls}"></span>
        <span class="node-name">${esc(n.name)}</span>
        ${n.enabled ? '' : '<span class="chip warn">已停用</span>'}
        <span class="spacer" style="flex:1"></span>
        <span class="chip">${esc(n.transport)}/${esc(n.security)}</span>
      </div>
      <div class="node-addr">${esc(n.address)}:${n.port}</div>
      <div class="node-metrics">
        <div class="metric"><div class="k">状态</div><div class="v">${esc(st.text)}</div></div>
        <div class="metric"><div class="k">CPU</div><div class="v">${n.status === 'online' ? n.cpu_pct.toFixed(0) + '%' : '—'}</div></div>
        <div class="metric"><div class="k">内存</div><div class="v">${n.status === 'online' ? n.mem_pct.toFixed(0) + '%' : '—'}</div></div>
        <div class="metric"><div class="k">流量</div><div class="v">↑${fmtBytes(n.net_up || 0)} ↓${fmtBytes(n.net_down || 0)}</div></div>
      </div>
      <div class="node-foot">
        <span class="chip">配置 v${n.config_version}</span>
        ${n.applied_version === n.config_version && n.config_version > 0 ? '<span class="chip ok">已同步</span>' : '<span class="chip warn">待同步</span>'}
        <span class="chip">${esc(relTime(n.last_seen))}</span>
        <span class="spacer" style="flex:1"></span>
        <button class="btn btn-ghost btn-sm" data-move="up" title="上移">↑</button>
        <button class="btn btn-ghost btn-sm" data-move="down" title="下移">↓</button>
        <button class="btn btn-ghost btn-sm" data-toggle="${n.enabled ? '0' : '1'}">${n.enabled ? '停用' : '启用'}</button>
      </div>
    </div>`;
  }).join('') : `<div class="empty" style="grid-column:1/-1">还没有节点，添加后在节点上运行 agent 即可接入。</div>`;

  shell('nodes', '节点',
    `<div class="node-grid">${grid}</div>`,
    `<button class="btn btn-primary" id="add-node">${icon('plus', 16)} 添加节点</button>`);

  document.getElementById('add-node').onclick = openAddNode;
  document.querySelectorAll('.node-card').forEach(el => {
    const id = el.dataset.id;
    el.onclick = () => { location.hash = '#/nodes/' + id; };
    el.querySelectorAll('[data-move]').forEach(b => {
      b.onclick = async e => {
        e.stopPropagation();
        try { await api('POST', '/api/nodes/' + id + '/move', { dir: b.dataset.move }); renderNodes(); }
        catch (ex) { toast(ex.message, 'err'); }
      };
    });
    const tg = el.querySelector('[data-toggle]');
    if (tg) tg.onclick = async e => {
      e.stopPropagation();
      try { await api('PATCH', '/api/nodes/' + id, { enabled: tg.dataset.toggle === '1' }); renderNodes(); }
      catch (ex) { toast(ex.message, 'err'); }
    };
  });
}

function nodeFormHTML(n) {
  n = n || {};
  const security = n.security || 'reality';
  const transport = n.transport || 'tcp';
  return `
    <div class="grid2">
      <div class="field"><label>节点名称</label><input class="input" name="name" value="${esc(n.name || '')}" placeholder="如 洛杉矶-01" required></div>
      <div class="field"><label>对外地址</label><input class="input" name="address" value="${esc(n.address || '')}" placeholder="IP 或域名" required></div>
      <div class="field"><label>端口</label><input class="input" name="port" type="number" min="1" max="65535" value="${n.port || 443}" required></div>
      <div class="field"><label>传输方式</label>
        <select class="input" name="transport">
          <option value="tcp" ${transport === 'tcp' ? 'selected' : ''}>TCP</option>
          <option value="ws" ${transport === 'ws' ? 'selected' : ''}>WebSocket</option>
        </select></div>
      <div class="field"><label>安全类型</label>
        <select class="input" name="security">
          <option value="reality" ${security === 'reality' ? 'selected' : ''}>Reality</option>
          <option value="tls" ${security === 'tls' ? 'selected' : ''}>TLS（需证书）</option>
          <option value="none" ${security === 'none' ? 'selected' : ''}>无</option>
        </select></div>
      <div class="field"><label>SNI / 域名</label><input class="input" name="sni" value="${esc(n.sni || '')}" placeholder="www.microsoft.com"></div>
      <div class="field"><label>Reality dest</label><input class="input" name="dest" value="${esc(n.dest || '')}" placeholder="www.microsoft.com:443"></div>
      <div class="field"><label>WS 路径</label><input class="input" name="path" value="${esc(n.path || '')}" placeholder="/随机路径（留空自动生成）"></div>
    </div>
    <div class="field" data-sec="reality"><label>Flow</label>
      <input class="input" name="flow" value="${esc(n.flow || 'xtls-rprx-vision')}"></div>
    <div class="field" data-sec="tls"><label>TLS 证书（PEM）</label>
      <textarea class="input" name="cert_pem" placeholder="-----BEGIN CERTIFICATE-----">${esc(n.cert_pem || '')}</textarea></div>
    <div class="field" data-sec="tls"><label>TLS 私钥（PEM）</label>
      <textarea class="input" name="key_pem" placeholder="-----BEGIN PRIVATE KEY-----">${esc(n.key_pem || '')}</textarea></div>
    <div class="field"><label>备注</label><input class="input" name="note" value="${esc(n.note || '')}"></div>`;
}

function openAddNode() {
  const close = openModal({
    title: '添加节点',
    wide: true,
    body: `<form id="node-form">${nodeFormHTML({})}</form>`,
    foot: `<button class="btn" id="cancel">取消</button>
           <button class="btn btn-primary" id="submit" form="node-form">创建</button>`,
    onMount(m, closeFn) {
      const form = m.querySelector('#node-form');
      m.querySelector('#cancel').onclick = closeFn;
      form.onsubmit = async e => {
        e.preventDefault();
        const f = new FormData(form);
        const body = Object.fromEntries(f.entries());
        body.port = Number(body.port);
        try {
          const res = await api('POST', '/api/nodes', body);
          closeFn();
          showNodeInstall(res.node, res.token);
          renderNodes();
        } catch (ex) { toast(ex.message, 'err'); }
      };
    },
  });
}

function installCmd(n, token) {
  const base = location.origin;
  const insecure = location.protocol === 'https:' ? ' --insecure' : '';
  return `xpanel-agent --panel '${base}' --token '${token}'${insecure}`;
}

function showNodeInstall(n, token) {
  openModal({
    title: '节点已创建',
    wide: true,
    body: `
      <p style="color:var(--text-2);margin-top:0">在 <b>${esc(n.address)}</b> 上以 root 运行下面的命令接入（安装 xray + agent）：</p>
      <div class="field"><label>接入命令</label>
        <div class="code" id="install-cmd">${esc(installCmd(n, token))}</div></div>
      <p class="hint" style="color:var(--muted);font-size:12px">
        也可以先执行 <code class="mono">curl -fsSL \${面板地址}/agent-install.sh | bash</code> 安装二进制，再用上面的参数启动。
        启动后本页会显示「在线」。</p>`,
    foot: `<button class="btn" id="copy">${icon('copy', 15)} 复制命令</button>
           <button class="btn btn-primary" id="ok">完成</button>`,
    onMount(m, closeFn) {
      m.querySelector('#copy').onclick = () => copyText(m.querySelector('#install-cmd').textContent.trim(), '命令已复制');
      m.querySelector('#ok').onclick = closeFn;
    },
  });
}

/* ---------------- 节点详情 ---------------- */

async function renderNodeDetail(id) {
  stopAutoRefresh();
  let d;
  try { d = await api('GET', '/api/nodes/' + id); } catch (e) { location.hash = '#/nodes'; return; }
  const n = d.node;
  const st = nodeStatus(n);
  const synced = n.config_version === n.applied_version && n.config_version > 0;

  const info = `
    <div class="kv">
      <div><div class="k">状态</div><div class="v"><span class="status-dot ${st.cls}"></span> ${esc(st.text)} · ${esc(relTime(n.last_seen))}</div></div>
      <div><div class="k">地址</div><div class="v mono">${esc(n.address)}:${n.port}</div></div>
      <div><div class="k">协议</div><div class="v">${esc(n.transport)} / ${esc(n.security)}</div></div>
      <div><div class="k">配置版本</div><div class="v">v${n.config_version} ${synced ? '<span class="chip ok">已同步</span>' : '<span class="chip warn">待同步</span>'}</div></div>
      <div><div class="k">SNI / dest</div><div class="v mono">${esc(n.sni || '—')} / ${esc(n.dest || '—')}</div></div>
      <div><div class="k">系统</div><div class="v">${esc(n.os || '—')} ${esc(n.arch || '')} · Xray ${esc(n.xray_version || '—')}</div></div>
      <div><div class="k">CPU / 内存</div><div class="v">${n.status === 'online' ? n.cpu_pct.toFixed(1) + '% / ' + n.mem_pct.toFixed(1) + '%' : '—'}</div></div>
      <div><div class="k">运行时长</div><div class="v">${n.status === 'online' ? fmtUptime(n.uptime_secs) : '—'}</div></div>
      <div><div class="k">节点流量</div><div class="v">↑ ${fmtBytes(n.net_up)} · ↓ ${fmtBytes(n.net_down)}</div></div>
      <div><div class="k">agent</div><div class="v">${esc(n.agent_version || '—')} · ${esc(n.hostname || '')}</div></div>
    </div>
    ${n.error ? `<p style="color:var(--danger);margin-bottom:0">${esc(n.error)}</p>` : ''}`;

  const inbound = formInlineNode(n);
  const tokenHTML = `<div class="code" id="token-box" data-token="${esc(n.token || '')}">${n.token ? '••••••••••••••••（点击「显示」）' : ''}</div>`;

  shell('nodes', '节点 · ' + n.name,
    `<div class="panel"><div class="panel-head">
       <a class="btn btn-ghost btn-sm" href="#/nodes">${icon('back', 15)} 返回</a>
       <div class="spacer"></div>
       <button class="btn btn-sm" id="toggle">${n.enabled ? '停用节点' : '启用节点'}</button>
       <button class="btn btn-sm btn-danger" id="del">${icon('trash', 15)} 删除</button>
     </div>
     <div class="panel-body">${info}</div></div>

     <div class="panel"><div class="panel-head"><h3>接入凭据</h3></div>
       <div class="panel-body">
         <div class="field"><label>节点密钥</label>${tokenHTML}
           <div style="display:flex;gap:8px;margin-top:6px;flex-wrap:wrap">
             <button class="btn btn-sm" id="show-token">显示</button>
             <button class="btn btn-sm" id="copy-token">${icon('copy', 14)} 复制</button>
             <button class="btn btn-sm btn-danger" id="rotate">轮换密钥</button>
           </div></div>
         <div class="field"><label>agent 启动参数</label>
           <div class="code" id="tail-cmd">--panel '${esc(location.origin)}' --token '${esc(n.token || '')}'</div></div>
       </div></div>

     <div class="panel"><div class="panel-head"><h3>入站配置</h3><div class="spacer"></div>
       <button class="btn btn-ghost btn-sm" id="regen">重新生成 Reality 密钥</button></div>
       <div class="panel-body"><form id="inbound-form">${inbound}</form>
         <div style="display:flex;gap:8px;justify-content:flex-end">
           <button class="btn btn-ghost btn-sm" id="raw">查看 Xray 配置</button>
           <button class="btn btn-primary btn-sm" id="save-inbound">保存并下发</button>
         </div></div></div>`);

  document.getElementById('toggle').onclick = async () => {
    try { await api('PATCH', '/api/nodes/' + id, { enabled: !n.enabled }); renderNodeDetail(id); }
    catch (e) { toast(e.message, 'err'); }
  };
  document.getElementById('del').onclick = async () => {
    if (!await confirmDialog('删除节点', `确定删除节点「${n.name}」？节点上的 agent 会停止收到配置。`, true)) return;
    try { await api('DELETE', '/api/nodes/' + id); toast('节点已删除', 'ok'); location.hash = '#/nodes'; }
    catch (e) { toast(e.message, 'err'); }
  };
  const tokenBox = document.getElementById('token-box');
  document.getElementById('show-token').onclick = () => { tokenBox.textContent = n.token || ''; };
  document.getElementById('copy-token').onclick = () => copyText(n.token || '', '节点密钥已复制');
  document.getElementById('rotate').onclick = async () => {
    if (!await confirmDialog('轮换密钥', '旧密钥立即失效，节点需要更新启动参数后重新接入。', true)) return;
    try { const r = await api('POST', '/api/nodes/' + id + '/token', {}); toast('新密钥：' + r.token, 'ok'); renderNodeDetail(id); }
    catch (e) { toast(e.message, 'err'); }
  };
  document.getElementById('regen').onclick = async () => {
    if (!await confirmDialog('重新生成密钥', 'Reality 密钥/ShortID 会重置，已发出的订阅会立即失效，需要重新导入。', true)) return;
    try { await api('POST', '/api/nodes/' + id + '/regen', {}); toast('已重新生成', 'ok'); renderNodeDetail(id); }
    catch (e) { toast(e.message, 'err'); }
  };
  document.getElementById('raw').onclick = async () => {
    try {
      const res = await fetch('/api/nodes/' + id + '/config', { credentials: 'same-origin' });
      const text = await res.text();
      openModal({
        title: 'Xray 配置（面板生成的期望状态）',
        wide: true,
        body: `<pre class="code" style="max-height:56vh">${esc(text)}</pre>`,
        foot: `<button class="btn btn-primary" id="ok">关闭</button>`,
        onMount(m, closeFn) { m.querySelector('#ok').onclick = closeFn; },
      });
    } catch (e) { toast(e.message, 'err'); }
  };
  document.getElementById('inbound-form').onsubmit = async e => {
    e.preventDefault();
    const f = new FormData(e.target);
    const body = Object.fromEntries(f.entries());
    body.port = Number(body.port);
    try { await api('PATCH', '/api/nodes/' + id, body); toast('已保存并下发', 'ok'); renderNodeDetail(id); }
    catch (ex) { toast(ex.message, 'err'); }
  };

  setAutoRefresh(() => {
    if (location.hash === '#/nodes/' + id) renderNodeDetail(id);
  }, 10000);
}

function formInlineNode(n) {
  return `
    <div class="grid2">
      <div class="field"><label>名称</label><input class="input" name="name" value="${esc(n.name)}"></div>
      <div class="field"><label>对外地址</label><input class="input" name="address" value="${esc(n.address)}"></div>
      <div class="field"><label>端口</label><input class="input" name="port" type="number" value="${n.port}"></div>
      <div class="field"><label>SNI</label><input class="input" name="sni" value="${esc(n.sni || '')}"></div>
      <div class="field"><label>dest</label><input class="input" name="dest" value="${esc(n.dest || '')}"></div>
      <div class="field"><label>Reality 公钥</label><input class="input mono" value="${esc(n.public_key || '')}" readonly></div>
      <div class="field"><label>ShortID</label><input class="input mono" value="${esc(n.short_id || '')}" readonly></div>
      <div class="field"><label>Flow</label><input class="input" name="flow" value="${esc(n.flow || '')}"></div>
    </div>
    <div class="field"><label>备注</label><input class="input" name="note" value="${esc(n.note || '')}"></div>`;
}

/* ---------------- 用户 ---------------- */

const usersUI = { q: '', status: 'all', sort: 'created', sel: new Set() };
let usersCache = [];

async function renderUsers() {
  stopAutoRefresh();
  const qs = usersUI.q ? '?q=' + encodeURIComponent(usersUI.q) : '';
  let d;
  try { d = await api('GET', '/api/users' + qs); } catch (e) { return; }
  usersCache = d.users || [];
  usersUI.sel.clear();
  shell('users', '用户',
    `<div class="panel"><div class="panel-head" style="flex-wrap:wrap">
       <input class="input" id="search" placeholder="搜索用户名或备注" style="max-width:220px" value="${esc(usersUI.q)}">
       <select class="input" id="status-filter" style="max-width:130px">
         <option value="all">全部状态</option>
         <option value="ok">正常</option>
         <option value="disabled">已禁用</option>
         <option value="expired">已到期</option>
         <option value="quota">流量用尽</option>
       </select>
       <select class="input" id="sort-by" style="max-width:140px">
         <option value="created">按创建时间</option>
         <option value="used">按用量</option>
         <option value="expires">按到期时间</option>
         <option value="name">按名称</option>
       </select>
       <span class="spacer"></span>
       <div class="bulk-bar" id="bulk-bar"></div>
       <button class="btn btn-ghost btn-sm" id="refresh" title="刷新">${icon('refresh', 15)}</button>
     </div>
     <div class="panel-body flush"><table class="table"><thead><tr>
       <th style="width:34px"><input type="checkbox" id="sel-all" title="全选"></th>
       <th>用户</th><th>状态</th><th>用量</th><th>到期</th><th>订阅</th><th style="text-align:right">操作</th>
     </tr></thead><tbody id="user-rows"></tbody></table></div></div>`,
    `<button class="btn btn-primary" id="add-user">${icon('plus', 16)} 新建用户</button>`);

  document.getElementById('add-user').onclick = openAddUser;
  document.getElementById('refresh').onclick = () => renderUsers();
  const search = document.getElementById('search');
  let timer;
  search.oninput = () => {
    clearTimeout(timer);
    timer = setTimeout(async () => {
      usersUI.q = search.value.trim();
      const qs2 = usersUI.q ? '?q=' + encodeURIComponent(usersUI.q) : '';
      const r = await api('GET', '/api/users' + qs2);
      usersCache = r.users || [];
      renderUserRows(usersCache);
    }, 250);
  };
  document.getElementById('status-filter').onchange = e => { usersUI.status = e.target.value; renderUserRows(usersCache); };
  document.getElementById('sort-by').onchange = e => { usersUI.sort = e.target.value; renderUserRows(usersCache); };
  document.getElementById('sel-all').onchange = e => {
    const shown = [...document.querySelectorAll('#user-rows input[data-pick]')].map(x => Number(x.dataset.pick));
    if (e.target.checked) shown.forEach(id => usersUI.sel.add(id)); else shown.forEach(id => usersUI.sel.delete(id));
    renderUserRows(usersCache);
  };
  renderUserRows(usersCache);
}

function userStatusKey(u) {
  if (!u.enabled) return 'disabled';
  if (u.expires_at > 0 && u.expires_at <= Date.now() / 1000) return 'expired';
  const { used, total } = quotaInfo(u);
  if (total > 0 && used >= total) return 'quota';
  return 'ok';
}

function renderUserRows(users) {
  const tb = document.getElementById('user-rows');
  if (!tb) return;
  const statusSel = document.getElementById('status-filter');
  if (statusSel) statusSel.value = usersUI.status;
  const sortSel = document.getElementById('sort-by');
  if (sortSel) sortSel.value = usersUI.sort;

  let list = users.slice();
  if (usersUI.status !== 'all') list = list.filter(u => userStatusKey(u) === usersUI.status);
  if (usersUI.sort === 'used') list.sort((a, b) => quotaInfo(b).used - quotaInfo(a).used);
  else if (usersUI.sort === 'expires') list.sort((a, b) => (a.expires_at || 0) - (b.expires_at || 0));
  else if (usersUI.sort === 'name') list.sort((a, b) => String(a.name).localeCompare(String(b.name), 'zh-Hans-CN'));
  else list.sort((a, b) => b.id - a.id);

  tb.innerHTML = list.length ? list.map(u => {
    const st = userStatus(u);
    const { used, total, pct } = quotaInfo(u);
    return `<tr class="clickable" data-id="${u.id}">
      <td class="sel" data-label=""><input type="checkbox" data-pick="${u.id}" ${usersUI.sel.has(u.id) ? 'checked' : ''}></td>
      <td data-label="用户"><b>${esc(u.name)}</b>${u.note ? `<div class="meta" style="color:var(--muted);font-size:12px">${esc(u.note)}</div>` : ''}</td>
      <td data-label="状态"><span class="chip ${st.cls}">${esc(st.text)}</span></td>
      <td data-label="用量" style="min-width:150px">
        <div style="display:flex;justify-content:space-between;font-size:12.5px">
          <span>已用 ${fmtBytes(used)}</span><span style="color:var(--muted)">${total ? '总计 ' + fmtBytes(total) : '不限量'}</span></div>
        ${total ? `<div class="progress ${pct > 90 ? 'bad' : pct > 70 ? 'warn' : ''}" style="margin-top:5px"><i style="width:${pct.toFixed(1)}%"></i></div>` : ''}
      </td>
      <td data-label="到期">${u.expires_at ? fmtDay(u.expires_at) : '永久'}</td>
      <td data-label="订阅"><button class="btn btn-sm" data-sub="${u.id}">${icon('qr', 14)} 订阅</button></td>
      <td data-label="操作"><div class="actions" style="justify-content:flex-end">
        <a class="btn btn-ghost btn-sm" href="#/users/${u.id}">详情</a></div></td>
    </tr>`;
  }).join('') : `<tr><td colspan="7"><div class="empty">${users.length ? '没有符合筛选条件的用户' : '还没有用户，先创建一个。'}</div></td></tr>`;

  const selAll = document.getElementById('sel-all');
  if (selAll) {
    const shown = [...tb.querySelectorAll('input[data-pick]')];
    selAll.checked = shown.length > 0 && shown.every(x => x.checked);
  }
  bindUserRows();
}

function bindUserRows() {
  document.querySelectorAll('#user-rows tr[data-id]').forEach(tr => {
    tr.onclick = () => { location.hash = '#/users/' + tr.dataset.id; };
  });
  document.querySelectorAll('#user-rows input[data-pick]').forEach(cb => {
    cb.onclick = e => e.stopPropagation();
    cb.onchange = () => {
      const id = Number(cb.dataset.pick);
      if (cb.checked) usersUI.sel.add(id); else usersUI.sel.delete(id);
      updateBulkBar();
      const selAll = document.getElementById('sel-all');
      if (selAll) {
        const shown = [...document.querySelectorAll('#user-rows input[data-pick]')];
        selAll.checked = shown.length > 0 && shown.every(x => x.checked);
      }
    };
  });
  document.querySelectorAll('[data-sub]').forEach(btn => btn.onclick = async e => {
    e.stopPropagation();
    const r = await api('GET', '/api/users/' + btn.dataset.sub + '/subscription');
    showSubModal(r);
  });
  updateBulkBar();
}

function updateBulkBar() {
  const bar = document.getElementById('bulk-bar');
  if (!bar) return;
  const n = usersUI.sel.size;
  bar.style.display = n ? 'flex' : 'none';
  bar.innerHTML = n ? `
    <span class="hint" style="color:var(--muted);font-size:12px;margin-right:4px">已选 ${n}</span>
    <button class="btn btn-sm" data-bulk="enable">启用</button>
    <button class="btn btn-sm" data-bulk="disable">停用</button>
    <button class="btn btn-sm" data-bulk="reset">重置流量</button>
    <button class="btn btn-sm btn-danger" data-bulk="delete">删除</button>` : '';
  bar.querySelectorAll('[data-bulk]').forEach(b => b.onclick = () => bulkUsers(b.dataset.bulk));
}

async function bulkUsers(action) {
  const ids = [...usersUI.sel];
  if (!ids.length) return;
  const label = { enable: '启用', disable: '停用', reset: '重置流量', delete: '删除' }[action] || action;
  if (action === 'delete' && !await confirmDialog('批量删除', `确定删除选中的 ${ids.length} 个用户？该操作不可恢复。`, true)) return;
  try {
    const r = await api('POST', '/api/users/bulk', { ids, action });
    toast('已' + label + ' ' + r.count + ' 个用户', 'ok');
    renderUsers();
  } catch (e) { toast(e.message, 'err'); }
}

function openAddUser() {
  const body = `
    <div class="field"><label>用户名</label><input class="input" name="name" placeholder="如 alice" required></div>
    <div class="grid2">
      <div class="field"><label>流量配额（GB）</label><input class="input" name="quota" type="number" min="0" step="0.001" value="0" placeholder="0 表示不限"></div>
      <div class="field"><label>到期日期</label><input class="input" name="expires" type="date"></div>
    </div>
    <div class="field"><label>备注</label><input class="input" name="note"></div>`;
  openModal({
    title: '新建用户',
    body: `<form id="user-form">${body}</form>`,
    foot: `<button class="btn" id="cancel">取消</button><button class="btn btn-primary" id="submit" form="user-form">创建</button>`,
    onMount(m, closeFn) {
      m.querySelector('#cancel').onclick = closeFn;
      m.querySelector('#user-form').onsubmit = async e => {
        e.preventDefault();
        const f = new FormData(e.target);
        const quotaGb = Number(f.get('quota') || 0);
        const expires = f.get('expires');
        const payload = {
          name: String(f.get('name') || '').trim(),
          quota_bytes: Math.round(quotaGb * 1024 * 1024 * 1024),
          expires_at: expires ? Math.floor(new Date(expires + 'T23:59:59').getTime() / 1000) : 0,
          note: String(f.get('note') || ''),
        };
        try {
          await api('POST', '/api/users', payload);
          closeFn();
          toast('用户已创建', 'ok');
          renderUsers();
        } catch (ex) { toast(ex.message, 'err'); }
      };
    },
  });
}

function showSubModal(r) {
  const u = r.user;
  const links = (r.links || []).filter(l => l.link);
  const linksHTML = links.length ? links.map(l => `
    <div class="list-row" style="padding:10px 0">
      <div class="grow"><div class="title">${esc(l.node)}</div>
        <div class="meta mono" style="font-size:11px;overflow-wrap:anywhere">${esc(l.link)}</div></div>
      <button class="btn btn-sm" data-copy="${esc(l.link)}">${icon('copy', 14)}</button>
    </div>`).join('') : `<div class="empty">还没有可用节点，先添加节点。</div>`;

  openModal({
    title: '订阅 · ' + u.name,
    wide: true,
    body: `
      <div style="display:flex;gap:18px;align-items:flex-start;flex-wrap:wrap">
        <div style="background:#fff;border-radius:12px;padding:6px">${qrSvg(r.sub_url, 140)}</div>
        <div style="flex:1;min-width:220px">
          <div class="field"><label>订阅地址</label>
            <div class="code" style="font-size:11.5px">${esc(r.sub_url)}</div></div>
          <div style="display:flex;gap:8px;flex-wrap:wrap">
            <button class="btn btn-sm btn-primary" id="copy-sub">${icon('copy', 14)} 复制订阅</button>
            <a class="btn btn-sm" href="${esc(r.sub_url)}" target="_blank" rel="noreferrer">打开</a>
          </div>
        </div>
      </div>
      <h3 style="font-size:13px;margin:18px 0 6px;color:var(--text-2)">单节点链接</h3>
      <div class="list">${linksHTML}</div>`,
    foot: `<button class="btn btn-primary" id="ok">关闭</button>`,
    onMount(m, closeFn) {
      m.querySelector('#ok').onclick = closeFn;
      m.querySelector('#copy-sub').onclick = () => copyText(r.sub_url, '订阅地址已复制');
      m.querySelectorAll('[data-copy]').forEach(b => b.onclick = () => copyText(b.dataset.copy, '链接已复制'));
    },
  });
}

/* ---------------- 用户详情 ---------------- */

async function renderUserDetail(id) {
  stopAutoRefresh();
  let d;
  try { d = await api('GET', '/api/users/' + id); } catch (e) { location.hash = '#/users'; return; }
  const u = d.user;
  const st = userStatus(u);
  const { used, total, pct } = quotaInfo(u);

  shell('users', '用户 · ' + u.name,
    `<div class="panel"><div class="panel-head">
       <a class="btn btn-ghost btn-sm" href="#/users">${icon('back', 15)} 返回</a>
       <div class="spacer"></div>
       <button class="btn btn-sm" id="toggle">${u.enabled ? '禁用' : '启用'}</button>
       <button class="btn btn-sm btn-danger" id="del">${icon('trash', 15)} 删除</button>
     </div>
     <div class="panel-body">
       <div class="kv">
         <div><div class="k">状态</div><div class="v"><span class="chip ${st.cls}">${esc(st.text)}</span></div></div>
         <div><div class="k">UUID</div><div class="v mono" style="font-size:12px">${esc(u.uuid)}</div></div>
         <div><div class="k">已用流量</div><div class="v">${fmtBytes(used)} ${total ? '/ ' + fmtBytes(total) : '（不限量）'}${total && used >= total ? ' <span class="chip warn">已超配额</span>' : ''}</div></div>
         <div><div class="k">到期</div><div class="v">${u.expires_at ? fmtDate(u.expires_at) : '永久'}</div></div>
         <div><div class="k">创建时间</div><div class="v">${fmtDate(u.created_at)}</div></div>
         <div><div class="k">最后活跃</div><div class="v">${relTime(u.last_seen)}</div></div>
       </div>
       ${total ? `<div class="progress ${pct > 90 ? 'bad' : pct > 70 ? 'warn' : ''}" style="margin-top:16px"><i style="width:${pct.toFixed(1)}%"></i></div>` : ''}
     </div></div>

     <div class="panel"><div class="panel-head"><h3>配额与有效期</h3></div>
       <div class="panel-body"><form id="edit-form">
         <div class="grid2">
           <div class="field"><label>流量配额（GB，0 = 不限）</label>
             <input class="input" name="quota" type="number" min="0" step="0.001" value="${total ? +(total / 1073741824).toFixed(3) : 0}" placeholder="0 表示不限"></div>
           <div class="field"><label>到期日期</label>
             <input class="input" name="expires" type="date" value="${u.expires_at ? fmtDay(u.expires_at) : ''}"></div>
         </div>
         <div class="field"><label>备注</label><input class="input" name="note" value="${esc(u.note || '')}"></div>
         <div style="display:flex;gap:8px;justify-content:flex-end">
           <button type="button" class="btn btn-ghost btn-sm" id="reset">重置已用流量</button>
           <button class="btn btn-primary btn-sm" id="save">保存</button>
         </div>
       </form></div></div>

     <div class="panel"><div class="panel-head"><h3>订阅</h3></div>
       <div class="panel-body" id="sub-body">加载中…</div></div>`);

  document.getElementById('toggle').onclick = async () => {
    try { await api('PATCH', '/api/users/' + id, { enabled: !u.enabled }); renderUserDetail(id); }
    catch (e) { toast(e.message, 'err'); }
  };
  document.getElementById('del').onclick = async () => {
    if (!await confirmDialog('删除用户', `确定删除用户「${u.name}」？其订阅会立即失效。`, true)) return;
    try { await api('DELETE', '/api/users/' + id); toast('已删除', 'ok'); location.hash = '#/users'; }
    catch (e) { toast(e.message, 'err'); }
  };
  document.getElementById('reset').onclick = async () => {
    if (!await confirmDialog('重置流量', '把该用户的已用流量清零（订阅里的用量计数也会归零）。', false)) return;
    try { await api('POST', '/api/users/' + id + '/reset', {}); toast('已重置', 'ok'); renderUserDetail(id); }
    catch (e) { toast(e.message, 'err'); }
  };
  document.getElementById('edit-form').onsubmit = async e => {
    e.preventDefault();
    const f = new FormData(e.target);
    const quotaGb = Number(f.get('quota') || 0);
    const expires = f.get('expires');
    try {
      await api('PATCH', '/api/users/' + id, {
        quota_bytes: Math.round(quotaGb * 1073741824),
        expires_at: expires ? Math.floor(new Date(expires + 'T23:59:59').getTime() / 1000) : 0,
        note: String(f.get('note') || ''),
      });
      toast('已保存', 'ok');
      renderUserDetail(id);
    } catch (ex) { toast(ex.message, 'err'); }
  };

  try {
    const sub = await api('GET', '/api/users/' + id + '/subscription');
    const links = (sub.links || []).filter(l => l.link);
    document.getElementById('sub-body').innerHTML = `
      <div style="display:flex;gap:18px;align-items:flex-start;flex-wrap:wrap">
        <div style="background:#fff;border-radius:12px;padding:6px">${qrSvg(sub.sub_url, 132)}</div>
        <div style="flex:1;min-width:220px">
          <div class="code" style="font-size:11.5px">${esc(sub.sub_url)}</div>
          <div style="display:flex;gap:8px;margin-top:10px;flex-wrap:wrap">
            <button class="btn btn-sm btn-primary" id="copy-sub">${icon('copy', 14)} 复制订阅</button>
            <a class="btn btn-sm" href="${esc(sub.sub_url)}" target="_blank" rel="noreferrer">打开订阅</a>
          </div>
        </div>
      </div>
      <div class="list" style="margin-top:10px">
        ${links.map(l => `<div class="list-row" style="padding:9px 0">
          <div class="grow"><div class="title">${esc(l.node)}</div>
          <div class="meta mono" style="font-size:11px;overflow-wrap:anywhere">${esc(l.link)}</div></div>
          <button class="btn btn-sm" data-copy="${esc(l.link)}">${icon('copy', 14)}</button></div>`).join('') ||
          '<div class="empty">还没有可用节点</div>'}
      </div>`;
    document.getElementById('copy-sub').onclick = () => copyText(sub.sub_url, '订阅地址已复制');
    document.querySelectorAll('#sub-body [data-copy]').forEach(b => b.onclick = () => copyText(b.dataset.copy, '链接已复制'));
  } catch (e) {
    document.getElementById('sub-body').innerHTML = `<div class="empty">读取订阅失败：${esc(e.message)}</div>`;
  }
}

/* ---------------- 设置 ---------------- */

async function renderSettings() {
  stopAutoRefresh();
  const pref = themePref();
  let d;
  try { d = await api('GET', '/api/settings'); } catch (e) { return; }
  const s = d.settings || {};
  let st = null;
  try { st = await api('GET', '/api/status'); } catch (e) { /* 状态信息非关键 */ }

  shell('settings', '设置',
    `<div class="panel"><div class="panel-head"><h3>面板</h3></div>
      <div class="panel-body"><form id="settings-form">
        <div class="grid2">
          <div class="field"><label>面板名称</label><input class="input" name="panel_name" value="${esc(s.panel_name || 'xpanel')}"></div>
          <div class="field"><label>订阅基地址</label><input class="input" name="sub_base_url" value="${esc(s.sub_base_url || '')}" placeholder="https://panel.example.com（留空用当前访问地址）"></div>
        </div>
        <div class="field" style="max-width:260px"><label>agent 同步间隔（秒）</label>
          <input class="input" name="sync_interval" type="number" min="5" max="300" value="${esc(s.sync_interval || '10')}"></div>
        <div style="display:flex;justify-content:flex-end"><button class="btn btn-primary btn-sm">保存</button></div>
      </form></div></div>

      <div class="panel"><div class="panel-head"><h3>外观</h3></div>
        <div class="panel-body" style="display:flex;align-items:center;gap:14px;flex-wrap:wrap">
          <div class="seg" id="theme-seg">
            <button data-pref="light" class="${pref === 'light' ? 'on' : ''}">浅色</button>
            <button data-pref="dark" class="${pref === 'dark' ? 'on' : ''}">深色</button>
            <button data-pref="system" class="${pref === 'system' ? 'on' : ''}">跟随系统</button>
          </div>
          <span class="hint" style="color:var(--muted);font-size:12px">只影响当前浏览器，立即生效。</span>
        </div></div>

      <div class="panel"><div class="panel-head"><h3>管理员密码</h3></div>
        <div class="panel-body"><form id="pass-form">
          <div class="grid2">
            <div class="field"><label>当前密码</label><input class="input" type="password" name="old" autocomplete="current-password"></div>
            <div class="field"><label>新密码（至少 8 位）</label><input class="input" type="password" name="new" autocomplete="new-password"></div>
          </div>
          <div style="display:flex;justify-content:flex-end"><button class="btn btn-primary btn-sm">修改密码</button></div>
        </form>
        <hr style="border:0;border-top:1px solid var(--line);margin:16px 0">
        <form id="rename-form">
          <div class="grid2">
            <div class="field"><label>管理员用户名</label>
              <input class="input" name="username" value="${esc((st && st.admin) || (state.me && state.me.username) || '')}" placeholder="2-32 位"></div>
          </div>
          <div style="display:flex;justify-content:flex-end"><button class="btn btn-sm">保存用户名</button></div>
        </form></div></div>

      <div class="panel"><div class="panel-head"><h3>系统状态</h3></div>
        <div class="panel-body">${st ? `<div class="kv">
          <div><div class="k">控制面版本</div><div class="v">v${esc(st.version)}</div></div>
          <div><div class="k">运行时长</div><div class="v">${fmtUptime(st.uptime_secs)}</div></div>
          <div><div class="k">数据库大小</div><div class="v">${fmtBytes(st.db_size)}</div></div>
          <div><div class="k">数据库路径</div><div class="v mono" style="overflow-wrap:anywhere">${esc(st.db_path)}</div></div>
          <div><div class="k">用户 / 启用</div><div class="v">${st.users} / ${st.users_on}</div></div>
          <div><div class="k">节点</div><div class="v">${st.nodes} 台</div></div>
          <div><div class="k">内存占用</div><div class="v">${fmtBytes(st.mem_alloc)}</div></div>
          <div><div class="k">Go 版本</div><div class="v mono">${esc(st.go_version)}</div></div>
        </div>` : '<div class="empty">状态信息加载失败</div>'}</div></div>

      <div class="panel"><div class="panel-head"><h3>数据库备份</h3></div>
        <div class="panel-body">
          <p style="color:var(--text-2);margin-top:0">导出 SQLite 数据库作为完整备份；恢复会覆盖当前全部数据并自动重启面板。</p>
          <div style="display:flex;gap:8px;flex-wrap:wrap;align-items:center">
            <button class="btn btn-sm" id="backup-btn">${icon('download', 15)} 下载备份</button>
            <label class="btn btn-sm" style="cursor:pointer">${icon('upload', 15)} 恢复备份
              <input type="file" id="restore-file" accept=".db,application/octet-stream" style="display:none">
            </label>
          </div>
        </div></div>

      <div class="panel"><div class="panel-head"><h3>节点接入</h3></div>
        <div class="panel-body">
          <p style="color:var(--text-2);margin-top:0">在节点上执行（root）：</p>
          <div class="code" id="install-hint">curl -fsSL ${esc(location.origin)}/agent-install.sh | bash</div>
          <p class="hint" style="color:var(--muted);font-size:12px;margin-bottom:0">
            安装后在节点上以 <span class="mono">--panel '${esc(location.origin)}' --token '节点密钥'</span> 启动 agent。
            控制面版本 v${esc(state.version || '')}。</p>
        </div></div>`);

  document.querySelectorAll('#theme-seg button').forEach(b => {
    b.onclick = () => {
      setThemePref(b.dataset.pref);
      document.querySelectorAll('#theme-seg button').forEach(x => x.classList.toggle('on', x === b));
    };
  });
  document.getElementById('settings-form').onsubmit = async e => {
    e.preventDefault();
    const f = new FormData(e.target);
    try {
      await api('PUT', '/api/settings', {
        panel_name: f.get('panel_name'),
        sub_base_url: f.get('sub_base_url'),
        sync_interval_sec: Number(f.get('sync_interval') || 10),
      });
      toast('设置已保存', 'ok');
      const me = await api('GET', '/api/me');
      state.panelName = me.panel;
      renderSettings();
    } catch (ex) { toast(ex.message, 'err'); }
  };
  document.getElementById('pass-form').onsubmit = async e => {
    e.preventDefault();
    const f = new FormData(e.target);
    try {
      await api('POST', '/api/password', { old: f.get('old'), new: f.get('new') });
      toast('密码已修改', 'ok');
      e.target.reset();
    } catch (ex) { toast(ex.message, 'err'); }
  };
  document.getElementById('rename-form').onsubmit = async e => {
    e.preventDefault();
    const f = new FormData(e.target);
    try {
      const r = await api('PUT', '/api/admin', { username: f.get('username') });
      state.me.username = r.username;
      toast('用户名已修改', 'ok');
      renderSettings();
    } catch (ex) { toast(ex.message, 'err'); }
  };
  document.getElementById('backup-btn').onclick = () => { window.location = '/api/backup'; };
  document.getElementById('restore-file').onchange = async e => {
    const file = e.target.files && e.target.files[0];
    if (!file) return;
    if (!await confirmDialog('恢复备份', '将用所选备份覆盖当前全部数据，面板会自动重启。确定继续？', true)) {
      e.target.value = ''; return;
    }
    try {
      const buf = await file.arrayBuffer();
      await api('POST', '/api/restore', buf, { raw: true });
      toast('备份已上传，面板正在重启…', 'ok');
      setTimeout(() => location.reload(), 4000);
    } catch (ex) { toast(ex.message, 'err'); }
  };
}

/* ---------------- 启动 ---------------- */

window.addEventListener('hashchange', () => {
  if (!state.me) return;
  route();
});

setInterval(() => {
  // 顶部面包屑时间感：每 30 秒刷新在线页的相对时间
  if (!state.me) return;
}, 30000);

if (location.hash === '') location.hash = '#/overview';
boot();
