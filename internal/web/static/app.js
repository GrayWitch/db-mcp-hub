/* ============================================================
   DB MCP Hub · 控制台前端逻辑
   Vanilla ES6 · 零构建依赖 · 完全离线可用
   ============================================================ */
(function () {
  'use strict';

  /* ---------------------------------------------------------
     DOM 与通用工具
     --------------------------------------------------------- */
  const $ = (sel, root) => (root || document).querySelector(sel);
  const $$ = (sel, root) => Array.from((root || document).querySelectorAll(sel));

  const ESC_MAP = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' };
  function esc(value) {
    return String(value == null ? '' : value).replace(/[&<>"']/g, (c) => ESC_MAP[c]);
  }

  function pad2(n) { return String(n).padStart(2, '0'); }

  function formatTime(ts) {
    if (!ts) return '—';
    const d = new Date(ts);
    if (isNaN(d.getTime())) return String(ts);
    return `${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`;
  }

  function platformName(os, arch) {
    const k = String(os || '').toLowerCase();
    let label = os || '未知平台';
    if (k === 'windows' || k === 'win32' || k === 'win') label = 'Windows';
    else if (k === 'darwin' || k === 'macos' || k === 'mac') label = 'macOS';
    else if (k === 'linux') label = 'Linux';
    return arch ? `${label} · ${arch}` : label;
  }

  const SVG_ATTRS = 'viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"';
  const ICON = {
    plus: `<svg ${SVG_ATTRS}><path d="M12 5v14"></path><path d="M5 12h14"></path></svg>`,
    check: `<svg ${SVG_ATTRS}><path d="M20 6L9 17l-5-5"></path></svg>`,
    checkCircle: `<svg ${SVG_ATTRS}><circle cx="12" cy="12" r="9"></circle><path d="M8.5 12.2l2.4 2.4 4.6-4.8"></path></svg>`,
    alert: `<svg ${SVG_ATTRS}><path d="M10.3 3.9L2.7 17a2 2 0 0 0 1.7 3h15.2a2 2 0 0 0 1.7-3L13.7 3.9a2 2 0 0 0-3.4 0z"></path><path d="M12 9v4"></path><circle cx="12" cy="16.5" r="1" fill="currentColor" stroke="none"></circle></svg>`,
    shield: `<svg ${SVG_ATTRS}><path d="M12 3l7 3v5c0 4.4-2.8 8.2-7 10-4.2-1.8-7-5.6-7-10V6l7-3z"></path><path d="M9 12l2 2 4-4"></path></svg>`,
    bolt: `<svg ${SVG_ATTRS}><path d="M13 2L4.5 13.5H11L10 22l8.5-11.5H12L13 2z"></path></svg>`,
    copy: `<svg ${SVG_ATTRS}><rect x="9" y="9" width="11" height="11" rx="2"></rect><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"></path></svg>`,
    table: `<svg ${SVG_ATTRS}><rect x="3" y="4" width="18" height="16" rx="2.5"></rect><path d="M3 9.5h18"></path><path d="M3 14.5h18"></path><path d="M9 9.5V20"></path></svg>`,
    view: `<svg ${SVG_ATTRS}><rect x="3" y="4" width="18" height="16" rx="2.5"></rect><path d="M3 9.5h18"></path><path d="M8 14h8"></path></svg>`,
    db: `<svg ${SVG_ATTRS}><ellipse cx="12" cy="5.5" rx="7.5" ry="3"></ellipse><path d="M4.5 5.5v6c0 1.66 3.36 3 7.5 3s7.5-1.34 7.5-3v-6"></path><path d="M4.5 11.5v6c0 1.66 3.36 3 7.5 3s7.5-1.34 7.5-3v-6"></path></svg>`,
    key: `<svg ${SVG_ATTRS}><circle cx="8" cy="15" r="4"></circle><path d="M11 12l8-8"></path><path d="M15 8l3 3"></path><path d="M18 5l2 2"></path></svg>`
  };

  const TOAST_ICONS = {
    success: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round"><path d="M20 6L9 17l-5-5"></path></svg>',
    error: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.6" stroke-linecap="round"><path d="M6 6l12 12"></path><path d="M18 6L6 18"></path></svg>',
    info: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round"><path d="M12 11v5"></path><circle cx="12" cy="7.5" r="1" fill="currentColor" stroke="none"></circle></svg>'
  };

  const TYPE_META = {
    oracle: { label: 'Oracle', cls: 'type-oracle', port: 1521 },
    postgres: { label: 'PostgreSQL', cls: 'type-postgres', port: 5432 },
    mysql: { label: 'MySQL', cls: 'type-mysql', port: 3306 },
    sqlserver: { label: 'SQL Server', cls: 'type-sqlserver', port: 1433 },
    sqlite: { label: 'SQLite', cls: 'type-sqlite', port: 0 }
  };

  function normalizeType(t) {
    const k = String(t || '').trim().toLowerCase();
    if (k === 'oracle' || k === 'ora') return 'oracle';
    if (k === 'postgres' || k === 'postgresql' || k === 'pg' || k === 'pgsql') return 'postgres';
    if (k === 'mysql' || k === 'mariadb') return 'mysql';
    if (k === 'sqlserver' || k === 'mssql' || k === 'sql server' || k === 'sql_server') return 'sqlserver';
    if (k === 'sqlite' || k === 'sqlite3') return 'sqlite';
    return k || 'oracle';
  }

  const CLIENT_META = {
    antigravity: { name: 'Antigravity', letter: 'A', accent: 'indigo' },
    pi: { name: 'pi CLI', letter: 'π', accent: 'teal' },
    cursor: { name: 'Cursor', letter: 'C', accent: 'blue' },
    claude: { name: 'Claude Code', letter: '✳', accent: 'orange' }
  };

  /* ---------------------------------------------------------
     全局状态
     --------------------------------------------------------- */
  const state = {
    auth: {
      status: null,
      setupRequired: false,
      authenticated: false,
      mode: 'login',
      expireLock: false
    },

    status: null,
    sources: [],
    sourcesLoaded: false,
    sourceTests: {},
    sourceForm: { editingId: null, type: 'oracle', oracleMode: 'service', sslMode: '', extraParams: '' },
    activeTab: 'sources',

    querySourceId: '',
    queryMaxRowsTouched: false,
    objects: [],
    objectMode: 'list',
    objectSearchPattern: '',
    objectsLoadedFor: null,
    objectsLoading: false,
    objectReqSeq: 0,
    selectedObjectKey: null,
    currentSamples: [],

    clients: [],
    mcpUrl: '',
    clientBusy: {},
    genericSnippets: { http: '', stdio: '' },

    tokens: [],
    tokensLoaded: false,
    anonymousAccess: false,
    tokenForm: { editingId: null },

    logs: [],
    logsLoaded: false,
    logsLoading: false,
    logsSignature: '',
    logAutoRefresh: true,
    logTimer: null,

    settingsDirty: false,
    confirmHandler: null
  };

  /* ---------------------------------------------------------
     API 请求封装
     --------------------------------------------------------- */
  async function api(path, options) {
    const opts = options || {};
    const cfg = { method: opts.method || 'GET', headers: {} };
    if (opts.body !== undefined) {
      cfg.headers['Content-Type'] = 'application/json';
      cfg.body = typeof opts.body === 'string' ? opts.body : JSON.stringify(opts.body);
    }
    let res;
    try {
      res = await fetch(path, cfg);
    } catch (e) {
      throw new Error('无法连接到本地服务，请确认 DB MCP Hub 正在运行');
    }
    const text = await res.text();
    let data = null;
    if (text) {
      try { data = JSON.parse(text); } catch (e) { data = { raw: text }; }
    }
    if (res.status === 401 && !opts.skipAuthRedirect) {
      handleAuthExpired();
      throw new Error('登录已失效，请重新登录');
    }
    if (!res.ok) {
      let msg = '';
      if (data) {
        msg = typeof data.error === 'string' ? data.error
          : typeof data.message === 'string' ? data.message
          : typeof data.raw === 'string' ? data.raw : '';
      }
      throw new Error(msg || `请求失败（HTTP ${res.status}）`);
    }
    return data || {};
  }

  /* ---------------------------------------------------------
     Toast
     --------------------------------------------------------- */
  function toast(message, type, duration) {
    const container = $('#toastContainer');
    if (!container) return;
    const kind = type === 'success' || type === 'error' ? type : 'info';
    const el = document.createElement('div');
    el.className = `toast ${kind}`;
    el.innerHTML = `<div class="toast-icon">${TOAST_ICONS[kind]}</div>
      <div class="toast-body">${esc(message)}</div>
      <button class="toast-close" type="button" aria-label="关闭">×</button>`;
    const remove = () => {
      if (el.classList.contains('leaving')) return;
      el.classList.add('leaving');
      setTimeout(() => el.remove(), 210);
    };
    el.querySelector('.toast-close').addEventListener('click', remove);
    container.appendChild(el);
    while (container.children.length > 4) container.removeChild(container.firstElementChild);
    const ms = duration != null ? duration : (kind === 'error' ? 5200 : 3200);
    setTimeout(remove, ms);
  }

  /* ---------------------------------------------------------
     剪贴板
     --------------------------------------------------------- */
  function fallbackCopy(text) {
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.style.position = 'fixed';
    ta.style.left = '-9999px';
    ta.style.top = '0';
    document.body.appendChild(ta);
    ta.focus();
    ta.select();
    let ok = false;
    try { ok = document.execCommand('copy'); } catch (e) { ok = false; }
    ta.remove();
    if (!ok) throw new Error('execCommand copy failed');
  }

  async function copyText(text, okMessage) {
    const value = String(text == null ? '' : text);
    if (!value.trim()) {
      toast('没有可复制的内容', 'error');
      return false;
    }
    try {
      if (navigator.clipboard && navigator.clipboard.writeText) {
        await navigator.clipboard.writeText(value);
      } else {
        fallbackCopy(value);
      }
      toast(okMessage || '已复制到剪贴板', 'success');
      return true;
    } catch (e) {
      try {
        fallbackCopy(value);
        toast(okMessage || '已复制到剪贴板', 'success');
        return true;
      } catch (e2) {
        toast('复制失败，请手动选中文本复制', 'error');
        return false;
      }
    }
  }

  /* ---------------------------------------------------------
     弹窗管理
     --------------------------------------------------------- */
  function openModal(id) {
    const modal = document.getElementById(id);
    if (!modal) return;
    modal.classList.add('open');
    modal.setAttribute('aria-hidden', 'false');
    document.body.classList.add('modal-open');
    const target = modal.querySelector('input:not([type="checkbox"]):not([disabled]), textarea, select');
    if (target && id !== 'confirmModal') {
      setTimeout(() => { try { target.focus(); } catch (e) { /* ignore */ } }, 70);
    }
  }

  function closeModal(id) {
    const modal = document.getElementById(id);
    if (!modal) return;
    modal.classList.remove('open');
    modal.setAttribute('aria-hidden', 'true');
    if (id === 'tokenOnceModal') {
      const v = $('#tokenOnceValue');
      if (v) v.textContent = '';
    }
    if (!document.querySelector('.modal-backdrop.open')) {
      document.body.classList.remove('modal-open');
    }
  }

  function closeAllModals() {
    $$('.modal-backdrop.open').forEach((m) => closeModal(m.id));
    state.confirmHandler = null;
  }

  function openConfirm(message, handler, opts) {
    const o = opts || {};
    $('#confirmTitle').textContent = o.title || '请确认操作';
    $('#confirmMessage').textContent = message;
    const okBtn = $('#btnConfirmOk');
    okBtn.textContent = o.okText || '确认';
    okBtn.className = `btn ${o.danger === false ? 'btn-primary' : 'btn-danger'}`;
    state.confirmHandler = handler || null;
    openModal('confirmModal');
  }

  async function handleConfirmOk() {
    const btn = $('#btnConfirmOk');
    const handler = state.confirmHandler;
    if (!handler) { closeModal('confirmModal'); return; }
    btn.disabled = true;
    try {
      await handler();
      state.confirmHandler = null;
      closeModal('confirmModal');
    } catch (e) {
      toast(e && e.message ? e.message : '操作失败', 'error');
    } finally {
      btn.disabled = false;
    }
  }

  function setBtnLoading(btn, loading, text) {
    if (!btn) return;
    if (loading) {
      if (!btn.dataset.originalHtml) btn.dataset.originalHtml = btn.innerHTML;
      btn.classList.add('is-loading');
      btn.disabled = true;
      if (text) btn.textContent = text;
    } else {
      btn.classList.remove('is-loading');
      btn.disabled = false;
      if (btn.dataset.originalHtml) {
        btn.innerHTML = btn.dataset.originalHtml;
        delete btn.dataset.originalHtml;
      }
    }
  }

  /* ---------------------------------------------------------
     登录 / 首次设置 / 退出 / 改密码
     --------------------------------------------------------- */
  function setAuthError(message) {
    const el = $('#authError');
    if (!el) return;
    if (message) {
      el.textContent = message;
      el.classList.remove('hidden');
    } else {
      el.textContent = '';
      el.classList.add('hidden');
    }
  }

  function showAuth(mode, message) {
    const m = mode === 'setup' ? 'setup' : 'login';
    state.auth.mode = m;
    state.auth.authenticated = false;

    const app = $('#appRoot');
    if (app) app.classList.add('hidden');

    const title = $('#authTitle');
    const sub = $('#authSub');
    const confirmField = $('#authConfirmField');
    const submit = $('#btnAuthSubmit');
    const hint = $('#authFooterHint');
    const pwd = $('#authPassword');
    const confirmPwd = $('#authConfirmPassword');
    const err = $('#authError');

    if (title) title.textContent = m === 'setup' ? '首次设置网页管理账号' : '登录 DB MCP Hub';
    if (sub) sub.textContent = m === 'setup'
      ? '仅允许本机回环地址完成首次管理员创建。此账号仅用于登录控制台，与 MCP Token 相互独立；密码只保存哈希，不会明文存储。'
      : '请输入网页管理账号登录控制台。';
    if (confirmField) confirmField.classList.toggle('hidden', m !== 'setup');
    if (submit) {
      delete submit.dataset.originalHtml;
      submit.classList.remove('is-loading');
      submit.disabled = false;
      submit.textContent = m === 'setup' ? '创建账号并登录' : '登录';
    }
    if (hint) hint.textContent = m === 'setup'
      ? '注意：开启匿名访问后，任何能访问 MCP 端点的客户端无需 Token 即可访问全部已启用数据源。'
      : '网页管理账号与 MCP Token 完全独立。';
    if (pwd) pwd.value = '';
    if (confirmPwd) confirmPwd.value = '';
    if (err) {
      err.textContent = '';
      err.classList.add('hidden');
      if (message) setAuthError(message);
    }
    openModal('authModal');
  }

  function hideAuth() {
    closeModal('authModal');
    setAuthError('');
    const app = $('#appRoot');
    if (app) app.classList.remove('hidden');
  }

  async function handleAuthSubmit(e) {
    if (e) e.preventDefault();
    const mode = state.auth.mode;
    const username = ($('#authUsername') ? $('#authUsername').value : '').trim();
    const password = $('#authPassword') ? $('#authPassword').value : '';
    const confirmPassword = $('#authConfirmPassword') ? $('#authConfirmPassword').value : '';

    setAuthError('');
    if (!username) { setAuthError('请填写网页管理账号'); return; }
    if (!password) { setAuthError('请填写密码'); return; }
    if (mode === 'setup' && password !== confirmPassword) {
      setAuthError('两次输入的密码不一致');
      return;
    }

    const btn = $('#btnAuthSubmit');
    setBtnLoading(btn, true, mode === 'setup' ? '创建中…' : '登录中…');
    try {
      const path = mode === 'setup' ? '/api/auth/setup' : '/api/auth/login';
      const data = await api(path, {
        method: 'POST',
        body: { username, password },
        skipAuthRedirect: true
      });
      if (data && data.error) throw new Error(data.error);
      state.auth.authenticated = true;
      state.auth.setupRequired = false;
      if ($('#authPassword')) $('#authPassword').value = '';
      if ($('#authConfirmPassword')) $('#authConfirmPassword').value = '';
      hideAuth();
      toast(mode === 'setup' ? '管理账号已创建并登录' : '登录成功', 'success');
      await loadInitialData();
    } catch (err) {
      setAuthError(err && err.message ? err.message : '操作失败');
    } finally {
      setBtnLoading(btn, false);
    }
  }

  function handleLogout() {
    openConfirm(
      '确定退出网页管理后台吗？退出后将清除当前页面中的敏感数据与 Token 明文。',
      async () => {
        try {
          await api('/api/auth/logout', { method: 'POST', skipAuthRedirect: true });
        } catch (e) { /* 即使会话已失效也继续清理本地状态 */ }
        clearSensitiveState();
        showAuth('login');
        toast('已退出登录', 'success');
      },
      { title: '退出登录', okText: '确认退出' }
    );
  }

  function handleAuthExpired() {
    if (state.auth.expireLock) return;
    state.auth.expireLock = true;
    clearSensitiveState();
    showAuth('login', '登录已失效，请重新登录');
    toast('登录已失效，请重新登录', 'error');
    setTimeout(() => { state.auth.expireLock = false; }, 800);
  }

  function clearSensitiveState() {
    stopLogTimer();
    closeAllModals();

    state.status = null;
    state.sources = [];
    state.sourcesLoaded = false;
    state.sourceTests = {};
    state.sourceForm = { editingId: null, type: 'oracle', oracleMode: 'service', sslMode: '', extraParams: '' };

    state.querySourceId = '';
    state.queryMaxRowsTouched = false;
    state.objects = [];
    state.objectMode = 'list';
    state.objectSearchPattern = '';
    state.objectsLoadedFor = null;
    state.objectsLoading = false;
    state.objectReqSeq += 1;
    state.selectedObjectKey = null;
    state.currentSamples = [];

    state.clients = [];
    state.mcpUrl = '';
    state.clientBusy = {};
    state.genericSnippets = { http: '', stdio: '' };

    state.tokens = [];
    state.tokensLoaded = false;
    state.anonymousAccess = false;
    state.tokenForm = { editingId: null };

    state.logs = [];
    state.logsLoaded = false;
    state.logsLoading = false;
    state.logsSignature = '';
    state.settingsDirty = false;
    state.confirmHandler = null;
    state.auth.authenticated = false;
    state.auth.status = null;

    state.activeTab = 'sources';
    $$('.nav-item').forEach((btn) => btn.classList.toggle('active', btn.dataset.tab === 'sources'));
    $$('.view').forEach((view) => view.classList.toggle('active', view.id === 'view-sources'));

    ['#sourcesGrid', '#clientsGrid', '#logsTableWrap', '#objectList', '#tokensList', '#tokenSourceList'].forEach((sel) => {
      const el = $(sel);
      if (el) el.innerHTML = '';
    });
    ['#httpSnippet', '#stdioSnippet', '#snippetContent', '#snippetPathHint', '#tokenOnceValue', '#settingConfigPath'].forEach((sel) => {
      const el = $(sel);
      if (el) el.textContent = '';
    });
    ['#clientInstallToken', '#oldPassword', '#newPassword', '#confirmNewPassword', '#sqlInput', '#objectSearchInput', '#srcPassword', '#authPassword', '#authConfirmPassword', '#importContent'].forEach((sel) => {
      const el = $(sel);
      if (el) el.value = '';
    });
    const importError = $('#importError');
    if (importError) {
      importError.textContent = '';
      importError.classList.add('hidden');
    }
    const resultEl = $('#queryResult');
    if (resultEl) resultEl.innerHTML = QUERY_PLACEHOLDER_HTML;
  }

  /* =========================================================
     顶部状态栏
     ========================================================= */
  async function loadStatus() {
    try {
      const data = await api('/api/status');
      state.status = data || {};
    } catch (e) {
      state.status = null;
    }
    renderStatus();
  }

  function updateCounts() {
    let total = 0;
    let enabled = 0;
    if (state.sourcesLoaded) {
      total = state.sources.length;
      enabled = state.sources.filter((s) => s.enabled).length;
    } else if (state.status) {
      total = Number(state.status.sourceCount) || 0;
      enabled = Number(state.status.enabledCount) || 0;
    }
    const enabledEl = $('#enabledCount');
    const totalEl = $('#sourceCount');
    const navEl = $('#navSourceCount');
    if (enabledEl) enabledEl.textContent = String(enabled);
    if (totalEl) totalEl.textContent = String(total);
    if (navEl) navEl.textContent = String(total);
  }

  function renderStatus() {
    const pod = $('#serviceStatusPod');
    const textEl = $('#serviceStatusText');
    const s = state.status;
    if (!pod || !textEl) return;
    if (!s) {
      pod.classList.add('offline');
      pod.classList.remove('pending');
      textEl.textContent = '未连接';
      const mcpEl = $('#mcpUrlText');
      if (mcpEl) { mcpEl.textContent = '服务未连接'; mcpEl.title = ''; }
      const verEl = $('#versionText');
      if (verEl) verEl.textContent = '—';
      const badge = $('#platformBadge');
      if (badge) { badge.textContent = '离线'; badge.title = ''; }
      updateCounts();
      renderSettings();
      renderGenericSnippets();
      return;
    }
    pod.classList.remove('offline', 'pending');
    textEl.textContent = '运行中';
    const url = s.mcpUrl || state.mcpUrl || '';
    state.mcpUrl = url;
    $('#mcpUrlText').textContent = url || '—';
    $('#mcpUrlText').title = url;
    $('#versionText').textContent = s.version || '—';
    const platform = platformName(s.os, s.arch);
    const badge = $('#platformBadge');
    badge.textContent = platform;
    badge.title = [s.os, s.arch].filter(Boolean).join(' ') || platform;
    updateCounts();
    renderSettings();
    renderGenericSnippets();
  }

  /* =========================================================
     1. 数据源管理
     ========================================================= */
  function normalizeSource(raw) {
    const s = raw || {};
    const type = normalizeType(s.type);
    const meta = TYPE_META[type] || TYPE_META.oracle;
    return {
      id: s.id || '',
      name: s.name || s.id || '',
      type,
      host: s.host || '',
      port: s.port != null && s.port !== '' ? Number(s.port) : (meta.port || 0),
      database: s.database || '',
      oracleMode: String(s.oracleMode || 'service').toLowerCase() === 'sid' ? 'sid' : 'service',
      username: s.username || '',
      hasPassword: !!s.hasPassword,
      sslMode: s.sslMode || '',
      extraParams: s.extraParams || '',
      readOnly: s.readOnly !== false,
      maxRows: Number(s.maxRows) > 0 ? Number(s.maxRows) : 200,
      timeoutSec: Number(s.timeoutSec) > 0 ? Number(s.timeoutSec) : 15,
      enabled: s.enabled !== false,
      description: s.description || ''
    };
  }

  function sourceToPayload(s) {
    const p = {
      id: s.id,
      name: s.name,
      type: s.type,
      host: s.host,
      port: s.port,
      database: s.database,
      username: s.username,
      readOnly: s.readOnly,
      maxRows: s.maxRows,
      timeoutSec: s.timeoutSec,
      enabled: s.enabled,
      description: s.description || ''
    };
    if (s.type === 'oracle') p.oracleMode = s.oracleMode || 'service';
    if (s.sslMode) p.sslMode = s.sslMode;
    if (s.extraParams) p.extraParams = s.extraParams;
    if (s.password) p.password = s.password;
    return p;
  }

  async function loadSources() {
    try {
      const data = await api('/api/sources');
      state.sources = (Array.isArray(data.sources) ? data.sources : []).map(normalizeSource);
      state.sourcesLoaded = true;
    } catch (e) {
      if (!state.sourcesLoaded) {
        state.sources = [];
        state.sourcesLoaded = true;
        renderSources();
        updateCounts();
      }
      toast('加载数据源失败：' + e.message, 'error');
    }
    renderSources();
    updateCounts();
    syncQuerySourceSelect();
  }

  function renderSourceTest(test) {
    if (!test) return '';
    if (test.loading) {
      return `<div class="source-test loading"><span class="spinner-dot"></span><span>正在测试连接，请稍候…</span></div>`;
    }
    if (test.ok) {
      const r = test.result || {};
      const parts = [];
      if (r.latencyMs != null) parts.push(`延迟 ${r.latencyMs} ms`);
      if (r.serverInfo) parts.push(String(r.serverInfo));
      if (r.schema) parts.push(`Schema ${r.schema}`);
      if (r.tableCount != null) parts.push(`表 ${r.tableCount} 张`);
      return `<div class="source-test ok">${ICON.checkCircle}<span>连接成功 · ${esc(parts.join(' · '))}</span></div>`;
    }
    return `<div class="source-test err">${ICON.alert}<span>${esc(test.error || '连接测试失败')}</span></div>`;
  }

  function renderSources() {
    const grid = $('#sourcesGrid');
    if (!grid) return;
    if (!state.sources.length) {
      grid.innerHTML = `<div class="empty-state">
        <div class="empty-icon">${ICON.db}</div>
        <h4>还没有配置数据源</h4>
        <p>点击「新增数据源」手动填写连接信息，或使用「从 properties 导入」粘贴 Spring 配置文件自动解析。</p>
        <div class="empty-actions">
          <button class="btn btn-primary" type="button" data-empty-action="add">${ICON.plus} 新增数据源</button>
          <button class="btn btn-secondary" type="button" data-empty-action="import">从 properties 导入</button>
        </div>
      </div>`;
      return;
    }

    grid.innerHTML = state.sources.map((s) => {
      const meta = TYPE_META[s.type] || { label: s.type || '未知', cls: 'type-other' };
      const isSqlite = s.type === 'sqlite';
      const addr = isSqlite
        ? (s.database || '未设置数据库文件路径')
        : `${s.host || '—'}:${s.port || '—'}/${s.database || '—'}`;
      const testHtml = renderSourceTest(state.sourceTests[s.id]);
      return `<article class="source-card ${s.enabled ? '' : 'is-disabled'}" data-id="${esc(s.id)}">
        <div class="source-card-top">
          <div class="source-identity">
            <span class="type-badge ${esc(meta.cls)}">${esc(meta.label)}</span>
            <span class="source-state ${s.enabled ? '' : 'off'}"><i></i>${s.enabled ? '已启用' : '已停用'}</span>
          </div>
          <div class="source-badges">
            ${s.readOnly
              ? `<span class="pill pill-shield">${ICON.shield} 只读</span>`
              : `<span class="pill pill-warn">可写</span>`}
          </div>
        </div>
        <h3 class="source-name">${esc(s.name || s.id)}</h3>
        <div class="source-id">ID: <code>${esc(s.id)}</code></div>
        <div class="source-addr">${ICON.db}<code title="${esc(addr)}">${esc(addr)}</code></div>
        ${s.description ? `<p class="source-desc" title="${esc(s.description)}">${esc(s.description)}</p>` : ''}
        <div class="source-meta-grid">
          <div><span>最大行数</span><strong>${esc(s.maxRows)}</strong></div>
          <div><span>超时</span><strong>${esc(s.timeoutSec)}s</strong></div>
          <div><span>用户名</span><strong>${esc(s.username || '—')}</strong></div>
          ${s.type === 'oracle'
            ? `<div><span>Oracle 模式</span><strong>${s.oracleMode === 'sid' ? 'SID' : 'Service'}</strong></div>`
            : `<div><span>密码</span><strong>${s.hasPassword ? '已保存' : '未设置'}</strong></div>`}
        </div>
        ${testHtml}
        <div class="source-actions">
          <button class="btn btn-sm btn-secondary" type="button" data-action="test" data-id="${esc(s.id)}">测试连接</button>
          <button class="btn btn-sm btn-ghost" type="button" data-action="edit" data-id="${esc(s.id)}">编辑</button>
          <button class="btn btn-sm btn-danger-ghost" type="button" data-action="delete" data-id="${esc(s.id)}">删除</button>
        </div>
      </article>`;
    }).join('');
  }

  async function testSourceFromCard(id) {
    const src = state.sources.find((s) => s.id === id);
    if (!src) return;
    if (state.sourceTests[id] && state.sourceTests[id].loading) return;
    state.sourceTests[id] = { loading: true };
    renderSources();
    try {
      const payload = sourceToPayload(src);
      if (!payload.password) payload.preservePassword = true;
      const data = await api('/api/sources/test', { method: 'POST', body: payload });
      if (data.error || data.success === false) {
        state.sourceTests[id] = { loading: false, ok: false, error: data.error || '连接测试失败' };
      } else {
        state.sourceTests[id] = { loading: false, ok: true, result: data };
      }
    } catch (e) {
      state.sourceTests[id] = { loading: false, ok: false, error: e.message || '连接测试失败' };
    }
    renderSources();
  }

  function deleteSource(id) {
    const src = state.sources.find((s) => s.id === id);
    const name = src ? (src.name || src.id) : id;
    openConfirm(
      `确定要删除数据源「${name}」吗？删除后使用该数据源的 AI 工具将无法访问，此操作不可恢复。`,
      async () => {
        const data = await api(`/api/sources/${encodeURIComponent(id)}`, { method: 'DELETE' });
        if (data && data.error) throw new Error(data.error);
        delete state.sourceTests[id];
        toast('数据源已删除', 'success');
        await Promise.all([loadSources(), loadStatus()]);
      },
      { title: '删除数据源', okText: '确认删除' }
    );
  }

  /* =========================================================
     数据源新增 / 编辑表单
     ========================================================= */
  function resetSourceTestPanel() {
    const panel = $('#sourceTestPanel');
    if (!panel) return;
    panel.className = 'test-panel hidden';
    panel.innerHTML = '';
  }

  function updateGuardUI() {
    const box = $('#readOnlyGuardBox');
    const cb = $('#srcReadOnly');
    if (!box || !cb) return;
    box.classList.toggle('off', !cb.checked);
  }

  function setOracleMode(mode) {
    state.sourceForm.oracleMode = mode === 'sid' ? 'sid' : 'service';
    $$('#oracleModeGroup .seg-btn').forEach((btn) => {
      btn.classList.toggle('active', btn.dataset.mode === state.sourceForm.oracleMode);
    });
    if ($('#srcType').value === 'oracle') {
      const label = state.sourceForm.oracleMode === 'sid' ? 'SID' : 'Service Name';
      $('#srcDatabaseLabel').innerHTML = `数据库 / ${label} <span class="req">*</span>`;
      $('#srcDatabase').placeholder = state.sourceForm.oracleMode === 'sid' ? '例如 ORCL' : '例如 ORCL / ORCLPDB1';
    }
  }

  function applyTypeUI(type, forcePort) {
    const meta = TYPE_META[type] || { port: 0 };
    const isSqlite = type === 'sqlite';
    const portInput = $('#srcPort');
    const dbLabel = $('#srcDatabaseLabel');
    const dbInput = $('#srcDatabase');

    $('#connHostPortRow').classList.toggle('hidden', isSqlite);
    $('#credentialsRow').classList.toggle('hidden', isSqlite);
    $('#oracleModeField').classList.toggle('hidden', type !== 'oracle');
    portInput.disabled = isSqlite;
    portInput.placeholder = meta.port ? String(meta.port) : '';

    if (isSqlite) {
      dbLabel.innerHTML = '数据库文件路径 <span class="req">*</span>';
      dbInput.placeholder = '例如 C:\\data\\mydb.db 或 /opt/data/mydb.db';
      if (forcePort) portInput.value = '';
    } else if (type === 'oracle') {
      const mode = state.sourceForm.oracleMode === 'sid' ? 'SID' : 'Service Name';
      dbLabel.innerHTML = `数据库 / ${mode} <span class="req">*</span>`;
      dbInput.placeholder = state.sourceForm.oracleMode === 'sid' ? '例如 ORCL' : '例如 ORCL / ORCLPDB1';
      if (forcePort) portInput.value = meta.port || '';
    } else {
      dbLabel.innerHTML = '数据库名 <span class="req">*</span>';
      dbInput.placeholder = type === 'sqlserver' ? '例如 mydb' : '例如 app_db';
      if (forcePort) portInput.value = meta.port || '';
    }
  }

  function onSrcTypeChange() {
    const newType = $('#srcType').value;
    const prevType = state.sourceForm.type;
    const prevDefault = TYPE_META[prevType] ? TYPE_META[prevType].port : 0;
    const curPort = parseInt($('#srcPort').value, 10) || 0;

    state.sourceForm.type = newType;
    applyTypeUI(newType, false);

    if (newType === 'sqlite') {
      $('#srcPort').value = '';
    } else {
      const newDefault = TYPE_META[newType] ? TYPE_META[newType].port : 0;
      if (!curPort || curPort === prevDefault) {
        $('#srcPort').value = newDefault || '';
      }
    }
    resetSourceTestPanel();
  }

  function openSourceModal(source, opts) {
    const o = opts || {};
    const isEdit = !!(o.edit && source && source.id);
    const defaults = normalizeSource({
      type: 'oracle',
      host: '127.0.0.1',
      port: 1521,
      oracleMode: 'service',
      readOnly: true,
      maxRows: 200,
      timeoutSec: 15,
      enabled: true
    });
    const s = source ? normalizeSource(source) : defaults;
    state.sourceForm = {
      editingId: isEdit ? s.id : null,
      type: s.type,
      oracleMode: s.oracleMode,
      sslMode: s.sslMode || '',
      extraParams: s.extraParams || ''
    };

    $('#sourceModalTitle').textContent = isEdit ? '编辑数据源' : '新增数据源';
    $('#sourceModalSub').textContent = isEdit
      ? `修改数据源「${s.name || s.id}」的连接与安全配置。`
      : '填写数据库连接信息，建议保持只读安全护栏开启。';

    $('#srcType').value = TYPE_META[s.type] ? s.type : 'oracle';
    $('#srcId').value = s.id || '';
    $('#srcId').disabled = isEdit;
    $('#srcIdHint').textContent = isEdit
      ? '数据源 ID 创建后不可修改。'
      : '仅允许字母、数字、连字符与下划线，创建后不可修改。';
    $('#srcName').value = s.name || '';
    $('#srcHost').value = s.host || '';
    $('#srcPort').value = s.port || (TYPE_META[s.type] ? TYPE_META[s.type].port : '') || '';
    $('#srcDatabase').value = s.database || '';
    $('#srcUsername').value = s.username || '';
    $('#srcPassword').value = '';
    $('#srcPassword').placeholder = isEdit && s.hasPassword ? '留空表示保留原密码' : '数据库密码';
    $('#srcPasswordHint').textContent = isEdit
      ? (s.hasPassword ? '已保存密码，留空表示保留原密码。' : '当前未保存密码，可在此填写新密码。')
      : '密码仅保存在本机配置文件中。';

    $('#srcReadOnly').checked = s.readOnly;
    $('#srcMaxRows').value = s.maxRows;
    $('#srcTimeout').value = s.timeoutSec;
    $('#srcEnabled').checked = s.enabled;
    $('#srcDescription').value = s.description || '';

    state.sourceForm.oracleMode = s.oracleMode === 'sid' ? 'sid' : 'service';
    $$('#oracleModeGroup .seg-btn').forEach((btn) => {
      btn.classList.toggle('active', btn.dataset.mode === state.sourceForm.oracleMode);
    });

    const actualType = $('#srcType').value;
    state.sourceForm.type = actualType;
    applyTypeUI(actualType, false);
    if (actualType === 'sqlite') $('#srcPort').value = '';
    if (actualType === 'oracle') setOracleMode(state.sourceForm.oracleMode);

    updateGuardUI();
    resetSourceTestPanel();

    const testBtn = $('#btnTestSource');
    if (testBtn) {
      delete testBtn.dataset.originalHtml;
      testBtn.classList.remove('is-loading');
      testBtn.disabled = false;
      testBtn.innerHTML = `${ICON.bolt} 测试连接`;
    }

    openModal('sourceModal');
  }

  function collectSourceForm() {
    const type = $('#srcType').value;
    const payload = {
      id: $('#srcId').value.trim(),
      name: $('#srcName').value.trim(),
      type,
      host: $('#srcHost').value.trim(),
      port: type === 'sqlite' ? 0 : (parseInt($('#srcPort').value, 10) || 0),
      database: $('#srcDatabase').value.trim(),
      username: type === 'sqlite' ? '' : $('#srcUsername').value.trim(),
      readOnly: $('#srcReadOnly').checked,
      maxRows: parseInt($('#srcMaxRows').value, 10) || 0,
      timeoutSec: parseInt($('#srcTimeout').value, 10) || 0,
      enabled: $('#srcEnabled').checked,
      description: $('#srcDescription').value.trim()
    };
    if (type === 'oracle') payload.oracleMode = state.sourceForm.oracleMode;
    if (state.sourceForm.sslMode) payload.sslMode = state.sourceForm.sslMode;
    if (state.sourceForm.extraParams) payload.extraParams = state.sourceForm.extraParams;
    const pwd = $('#srcPassword').value;
    if (pwd) {
      payload.password = pwd;
    } else if (state.sourceForm.editingId) {
      payload.preservePassword = true;
    }
    return payload;
  }

  function validateSourcePayload(p) {
    if (!p.id) return '请填写数据源 ID';
    if (!/^[A-Za-z0-9][A-Za-z0-9_-]*$/.test(p.id)) return '数据源 ID 仅允许字母、数字、连字符与下划线，且需以字母或数字开头';
    if (!p.name) return '请填写显示名称';
    if (!p.maxRows || p.maxRows < 1) return '最大返回行数必须大于 0';
    if (!p.timeoutSec || p.timeoutSec < 1) return '查询超时必须大于 0 秒';
    if (p.type === 'sqlite') {
      if (!p.database) return '请填写 SQLite 数据库文件路径';
      return '';
    }
    if (!p.host) return '请填写主机地址';
    if (!p.port || p.port < 1 || p.port > 65535) return '请填写有效端口（1 - 65535）';
    if (!p.database) {
      if (p.type === 'oracle') return state.sourceForm.oracleMode === 'sid' ? '请填写 SID' : '请填写 Service Name';
      return '请填写数据库名';
    }
    if (!p.username) return '请填写用户名';
    return '';
  }

  function renderModalTestResult(ok, errorMessage, data) {
    const panel = $('#sourceTestPanel');
    if (!panel) return;
    panel.classList.remove('hidden');
    if (ok) {
      const r = data || {};
      const metrics = [];
      if (r.latencyMs != null) metrics.push(`<span class="test-metric">延迟 <strong>${esc(r.latencyMs)} ms</strong></span>`);
      if (r.serverInfo) metrics.push(`<span class="test-metric">版本 <strong>${esc(r.serverInfo)}</strong></span>`);
      if (r.schema) metrics.push(`<span class="test-metric">Schema <strong>${esc(r.schema)}</strong></span>`);
      if (r.tableCount != null) metrics.push(`<span class="test-metric">表数量 <strong>${esc(r.tableCount)}</strong></span>`);
      panel.className = 'test-panel ok';
      panel.innerHTML = `<div class="test-panel-title">${ICON.checkCircle} 连接成功</div>
        ${metrics.length ? `<div class="test-panel-metrics">${metrics.join('')}</div>` : ''}`;
    } else {
      panel.className = 'test-panel err';
      panel.innerHTML = `<div class="test-panel-title">${ICON.alert} 连接失败</div>
        <div class="test-panel-detail">${esc(errorMessage || '未知错误')}</div>`;
    }
  }

  async function testSourceForm() {
    const payload = collectSourceForm();
    const err = validateSourcePayload(payload);
    if (err) {
      toast(err, 'error');
      return;
    }
    const btn = $('#btnTestSource');
    const panel = $('#sourceTestPanel');
    btn.classList.add('is-loading');
    btn.disabled = true;
    panel.classList.remove('hidden');
    panel.className = 'test-panel pending';
    panel.innerHTML = '<span class="spinner-dot"></span><span>正在连接数据库，请稍候…</span>';
    try {
      const data = await api('/api/sources/test', { method: 'POST', body: payload });
      if (data.error || data.success === false) {
        renderModalTestResult(false, data.error || '连接测试失败', data);
      } else {
        renderModalTestResult(true, '', data);
      }
    } catch (e) {
      renderModalTestResult(false, e.message || '连接测试失败', null);
    } finally {
      btn.classList.remove('is-loading');
      btn.disabled = false;
    }
  }

  async function saveSourceForm() {
    const payload = collectSourceForm();
    const err = validateSourcePayload(payload);
    if (err) {
      toast(err, 'error');
      return;
    }
    const btn = $('#btnSaveSource');
    const editingId = state.sourceForm.editingId;
    setBtnLoading(btn, true, '保存中…');
    try {
      let data;
      if (editingId) {
        data = await api(`/api/sources/${encodeURIComponent(editingId)}`, { method: 'PUT', body: payload });
      } else {
        data = await api('/api/sources', { method: 'POST', body: payload });
      }
      if (data && data.error) throw new Error(data.error);
      closeModal('sourceModal');
      toast(editingId ? '数据源已更新' : '数据源已创建', 'success');
      delete state.sourceTests[payload.id];
      await Promise.all([loadSources(), loadStatus()]);
    } catch (e) {
      toast('保存失败：' + (e.message || '未知错误'), 'error');
    } finally {
      setBtnLoading(btn, false);
    }
  }

  /* =========================================================
     从 properties 导入
     ========================================================= */
  function openImportModal() {
    $('#importContent').value = '';
    const errBox = $('#importError');
    errBox.classList.add('hidden');
    errBox.textContent = '';
    openModal('importModal');
  }

  function showImportError(message) {
    const errBox = $('#importError');
    errBox.textContent = message || '解析失败';
    errBox.classList.remove('hidden');
  }

  async function doImportProperties() {
    const content = $('#importContent').value;
    const errBox = $('#importError');
    errBox.classList.add('hidden');
    errBox.textContent = '';
    if (!content.trim()) {
      showImportError('请先粘贴 application-localhost.properties 的内容');
      return;
    }
    const btn = $('#btnDoImport');
    setBtnLoading(btn, true, '解析中…');
    try {
      const data = await api('/api/sources/import-properties', { method: 'POST', body: { content } });
      if (data && data.error) throw new Error(data.error);
      const parsed = data.source || data;
      if (!parsed || typeof parsed !== 'object') throw new Error('后端未返回可用的解析结果');
      closeModal('importModal');
      const normalized = normalizeSource(parsed);
      if (!normalized.id) normalized.id = `imported-${state.sources.length + 1}`;
      if (!normalized.name) normalized.name = normalized.id;
      openSourceModal(normalized, { edit: false });
      if (typeof parsed.password === 'string' && parsed.password) {
        $('#srcPassword').value = parsed.password;
      }
      toast('properties 解析成功，请确认信息后保存', 'success');
    } catch (e) {
      showImportError(e.message || '解析失败，请检查粘贴内容');
    } finally {
      setBtnLoading(btn, false);
    }
  }

  /* =========================================================
     2. SQL 试跑 & 表结构浏览器
     ========================================================= */
  function currentQuerySource() {
    return state.sources.find((s) => s.id === state.querySourceId) || null;
  }

  const QUERY_PLACEHOLDER_HTML = `<div class="empty-state compact">
    <div class="empty-icon">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="16" rx="2.5"></rect><path d="M8 9.5l-2.2 2.2L8 13.9"></path><path d="M12.5 14.5h3.5"></path></svg>
    </div>
    <h4>等待执行查询</h4>
    <p>选择数据源并输入只读 SQL，结果将以表格形式展示。写操作会被只读护栏拦截。</p>
  </div>`;

  function syncQuerySourceSelect() {
    const sel = $('#querySourceSelect');
    if (!sel) return;
    const prev = state.querySourceId;

    if (!state.sources.length) {
      sel.innerHTML = '<option value="">暂无数据源</option>';
      sel.disabled = true;
    } else {
      sel.disabled = false;
      sel.innerHTML = state.sources.map((s) => {
        const label = TYPE_META[s.type] ? TYPE_META[s.type].label : s.type;
        return `<option value="${esc(s.id)}">${esc(s.name || s.id)}（${esc(label)}${s.enabled ? '' : ' · 已停用'}）</option>`;
      }).join('');
      if (prev && state.sources.some((s) => s.id === prev)) {
        sel.value = prev;
      } else {
        const preferred = state.sources.find((s) => s.enabled) || state.sources[0];
        sel.value = preferred.id;
      }
    }

    const next = sel.disabled ? '' : sel.value;
    if (next !== state.querySourceId) {
      state.querySourceId = next;
      state.objects = [];
      state.objectsLoadedFor = null;
      state.selectedObjectKey = null;
      state.objectReqSeq += 1;
      state.objectsLoading = false;
      state.queryMaxRowsTouched = false;
      showBrowserList();
      if (!next) {
        renderObjectsMessage('暂无数据源', '请先在「数据源管理」中新增并启用数据源。');
      } else {
        renderObjectsMessage('请选择或搜索表', '从左侧列表选择表或视图查看列、主键与索引详情。');
      }
    }
    const src = currentQuerySource();
    if (src && !state.queryMaxRowsTouched) {
      $('#queryMaxRows').value = src.maxRows || 200;
    }
    renderSamples();
    if (state.activeTab === 'sql') ensureQueryData();
  }

  function renderSamples() {
    const wrap = $('#sqlSamples');
    if (!wrap) return;
    const samples = buildSqlSamples();
    state.currentSamples = samples;
    wrap.innerHTML = samples.map((s, i) =>
      `<button type="button" class="sample-chip" data-sample-index="${i}">${esc(s.label)}</button>`
    ).join('');
  }

  function buildSqlSamples() {
    const src = currentQuerySource();
    const type = src ? src.type : 'oracle';
    const deleteSample = {
      label: '测试只读拦截 (DELETE)',
      sql: '-- 该语句应被只读安全护栏拦截\nDELETE FROM your_table\nWHERE 1 = 0'
    };

    if (type === 'oracle') {
      return [
        {
          label: '查库版本/身份',
          sql: "SELECT SYS_CONTEXT('USERENV', 'DB_NAME') AS db_name,\n       USER AS current_user,\n       SYSDATE AS server_time\nFROM dual"
        },
        {
          label: '查前 10 张表',
          sql: 'SELECT table_name\nFROM (\n  SELECT table_name FROM user_tables ORDER BY table_name\n)\nWHERE ROWNUM <= 10'
        },
        deleteSample
      ];
    }
    if (type === 'sqlserver') {
      return [
        {
          label: '查库版本/身份',
          sql: 'SELECT DB_NAME() AS db_name,\n       SUSER_SNAME() AS current_user,\n       @@VERSION AS version,\n       GETDATE() AS server_time'
        },
        {
          label: '查前 10 张表',
          sql: "SELECT TOP 10 table_schema, table_name\nFROM information_schema.tables\nWHERE table_type = 'BASE TABLE'\nORDER BY table_schema, table_name"
        },
        deleteSample
      ];
    }
    if (type === 'sqlite') {
      return [
        {
          label: '查库版本/身份',
          sql: "SELECT 'main' AS db_name,\n       sqlite_version() AS version,\n       datetime('now') AS server_time"
        },
        {
          label: '查前 10 张表',
          sql: "SELECT name AS table_name\nFROM sqlite_master\nWHERE type IN ('table', 'view') AND name NOT LIKE 'sqlite_%'\nORDER BY name\nLIMIT 10"
        },
        deleteSample
      ];
    }
    if (type === 'mysql') {
      return [
        {
          label: '查库版本/身份',
          sql: 'SELECT DATABASE() AS db_name,\n       CURRENT_USER() AS current_user,\n       VERSION() AS version,\n       NOW() AS server_time'
        },
        {
          label: '查前 10 张表',
          sql: "SELECT table_name\nFROM information_schema.tables\nWHERE table_schema = DATABASE()\n  AND table_type = 'BASE TABLE'\nORDER BY table_name\nLIMIT 10"
        },
        deleteSample
      ];
    }
    return [
      {
        label: '查库版本/身份',
        sql: 'SELECT current_database() AS db_name,\n       current_user AS current_user,\n       version() AS version,\n       now() AS server_time'
      },
      {
        label: '查前 10 张表',
        sql: "SELECT table_schema, table_name\nFROM information_schema.tables\nWHERE table_schema NOT IN ('pg_catalog', 'information_schema')\n  AND table_type = 'BASE TABLE'\nORDER BY table_schema, table_name\nLIMIT 10"
      },
      deleteSample
    ];
  }

  function renderObjectsMessage(title, desc) {
    const el = $('#objectList');
    if (!el) return;
    el.innerHTML = `<div class="object-empty"><strong>${esc(title)}</strong>${esc(desc || '')}</div>`;
  }

  async function ensureQueryData() {
    if (!state.querySourceId) {
      if (!state.sources.length) {
        renderObjectsMessage('暂无数据源', '请先在「数据源管理」中新增并启用数据源。');
      }
      return;
    }
    if (state.objectsLoadedFor !== state.querySourceId && !state.objectsLoading) {
      loadObjects();
    }
  }

  async function loadObjects(pattern) {
    const sid = state.querySourceId;
    if (!sid) {
      renderObjectsMessage('暂无数据源', '请先在「数据源管理」中新增并启用数据源。');
      return;
    }
    const seq = ++state.objectReqSeq;
    const pat = String(pattern || '').trim();
    state.objectsLoading = true;
    state.selectedObjectKey = null;
    showBrowserList();
    if (pat) renderObjectsMessage('正在搜索…', '正在匹配表名 / 视图名。');
    else renderObjectsMessage('正在加载…', '正在读取表与视图列表。');

    const qs = new URLSearchParams({ sourceId: sid, limit: '100' });
    if (pat) qs.set('pattern', pat);
    try {
      const data = await api(`/api/objects?${qs.toString()}`);
      if (seq !== state.objectReqSeq || state.querySourceId !== sid) return;
      if (data && data.error) throw new Error(data.error);
      state.objects = Array.isArray(data.objects) ? data.objects : [];
      state.objectMode = data.mode || 'list';
      state.objectSearchPattern = pat;
      state.objectsLoadedFor = sid;
      renderObjectList();
    } catch (e) {
      if (seq !== state.objectReqSeq || state.querySourceId !== sid) return;
      state.objects = [];
      state.objectsLoadedFor = null;
      renderObjectsMessage('加载失败', e.message || '无法获取对象列表');
    } finally {
      if (seq === state.objectReqSeq) state.objectsLoading = false;
    }
  }

  function renderObjectList() {
    const el = $('#objectList');
    if (!el) return;
    if (!state.objects.length) {
      const pat = state.objectSearchPattern;
      el.innerHTML = `<div class="object-empty">
        <strong>${pat ? '未找到匹配对象' : '暂无可访问对象'}</strong>
        ${pat ? '尝试调整搜索关键字，例如只输入表名片段。' : '当前 Schema 下没有表或视图，或账号权限不足。'}
      </div>`;
      return;
    }
    el.innerHTML = state.objects.map((o, idx) => {
      const key = `${o.schema || ''}.${o.name}`;
      const type = String(o.type || 'TABLE').toUpperCase();
      const isView = type === 'VIEW';
      const subParts = [];
      if (o.schema) subParts.push(o.schema);
      if (o.comment) subParts.push(o.comment);
      const selected = state.selectedObjectKey === key;
      return `<button type="button" class="object-item ${isView ? 'view' : 'table'} ${selected ? 'selected' : ''}" data-obj-index="${idx}" title="${esc(key)}">
        <span class="object-ico">${isView ? ICON.view : ICON.table}</span>
        <span class="object-info">
          <span class="object-name">${esc(o.name)}</span>
          <span class="object-sub">${esc(subParts.join(' · ') || '无注释')}</span>
        </span>
        <span class="object-type-tag">${isView ? 'VIEW' : 'TABLE'}</span>
      </button>`;
    }).join('');
  }

  function showBrowserList() {
    const list = $('#browserListPane');
    const detail = $('#browserDetailPane');
    if (list) list.classList.remove('hidden');
    if (detail) detail.classList.add('hidden');
  }

  function showDetailPane() {
    const list = $('#browserListPane');
    const detail = $('#browserDetailPane');
    if (list) list.classList.add('hidden');
    if (detail) detail.classList.remove('hidden');
  }

  async function describeObject(idx) {
    const obj = state.objects[idx];
    if (!obj) return;
    const sid = state.querySourceId;
    if (!sid) return;
    state.selectedObjectKey = `${obj.schema || ''}.${obj.name}`;
    renderObjectList();
    showDetailPane();
    const detailEl = $('#objectDetail');
    detailEl.innerHTML = `<div class="object-empty"><span class="spinner-dot" style="display:inline-block;margin-bottom:8px"></span><strong>正在读取表结构…</strong>${esc(obj.name)}</div>`;

    const qs = new URLSearchParams({ sourceId: sid, table: obj.name });
    if (obj.schema) qs.set('schema', obj.schema);
    try {
      const data = await api(`/api/objects?${qs.toString()}`);
      if (data && data.error) throw new Error(data.error);
      renderObjectDetail(data.detail, data.durationMs, obj);
    } catch (e) {
      detailEl.innerHTML = `<div class="object-empty"><strong>读取表结构失败</strong>${esc(e.message || '请稍后重试')}</div>`;
      toast('读取表结构失败：' + (e.message || '未知错误'), 'error');
    }
  }

  function renderObjectDetail(detail, durationMs, fallbackObj) {
    const detailEl = $('#objectDetail');
    if (!detailEl) return;
    const d = detail || {
      name: fallbackObj.name,
      type: fallbackObj.type,
      schema: fallbackObj.schema,
      comment: fallbackObj.comment,
      columns: [],
      primaryKey: [],
      indexes: []
    };
    const cols = Array.isArray(d.columns) ? d.columns : [];
    const pks = Array.isArray(d.primaryKey) ? d.primaryKey : [];
    const indexes = Array.isArray(d.indexes) ? d.indexes : [];
    const isView = String(d.type || fallbackObj.type || 'TABLE').toUpperCase() === 'VIEW';
    const typeLabel = isView ? 'VIEW · 视图' : 'TABLE · 表';
    const typeCls = isView ? 'type-sqlserver' : 'type-postgres';

    const head = `<div class="detail-head">
      <div class="detail-title">${esc(d.name || fallbackObj.name)}
        <span class="type-badge ${typeCls}">${esc(typeLabel)}</span>
      </div>
      <div class="detail-meta">
        ${d.schema ? `<span class="meta-pill blue">Schema: ${esc(d.schema)}</span>` : ''}
        <span class="meta-pill">列 ${cols.length}</span>
        <span class="meta-pill">主键 ${pks.length}</span>
        <span class="meta-pill">索引 ${indexes.length}</span>
        ${durationMs != null ? `<span class="meta-pill">${esc(durationMs)} ms</span>` : ''}
      </div>
      ${d.comment ? `<div class="detail-comment">${esc(d.comment)}</div>` : ''}
    </div>`;

    const pkHtml = `<div class="detail-section">
      <div class="detail-section-title">主键 <span class="count">${pks.length}</span></div>
      ${pks.length
        ? `<div class="kv-pills">${pks.map((k) => `<span class="kv-pill">${esc(k)}</span>`).join('')}</div>`
        : '<div class="field-hint">未定义主键</div>'}
    </div>`;

    const colsHtml = `<div class="detail-section">
      <div class="detail-section-title">列详情 <span class="count">${cols.length}</span></div>
      ${cols.length
        ? `<div class="col-list">${cols.map((c) => `
            <div class="col-item">
              <span class="col-name">${c.isPrimaryKey ? '<span class="pk-dot">PK</span>' : ''}${esc(c.name)}${c.comment ? `<span class="col-flag" title="${esc(c.comment)}">✎</span>` : ''}</span>
              <span class="col-type">${esc(c.dataType || '')}${c.nullable === false ? ' <span class="col-flag">NOT NULL</span>' : ''}</span>
            </div>`).join('')}</div>`
        : '<div class="field-hint">未返回列信息（可能账号权限不足）</div>'}
    </div>`;

    const idxHtml = `<div class="detail-section">
      <div class="detail-section-title">索引 <span class="count">${indexes.length}</span></div>
      ${indexes.length
        ? indexes.map((ix) => `<div class="index-item">
            <div class="index-name">${esc(ix.name || '')}${ix.unique ? '<span class="unique-tag">UNIQUE</span>' : ''}</div>
            <div class="index-cols">${esc(Array.isArray(ix.columns) ? ix.columns.join(', ') : '')}</div>
          </div>`).join('')
        : '<div class="field-hint">未定义索引</div>'}
    </div>`;

    detailEl.innerHTML = head + pkHtml + colsHtml + idxHtml;
  }

  function renderQueryError(message, sql) {
    const resultEl = $('#queryResult');
    const msg = message || '查询失败';
    const isBlocked = /只读|read[\s-]?only|写操作|禁止|不允许|拦截|blocked|not\s+allowed|only\s+select|must\s+be\s+select/i.test(msg);
    const snippet = sql && sql.length > 240 ? sql.slice(0, 240) + '…' : (sql || '');
    resultEl.innerHTML = `<div class="result-banner ${isBlocked ? 'blocked' : 'error'}">
      ${isBlocked ? ICON.shield : ICON.alert}
      <div style="min-width:0">
        <strong>${isBlocked ? '只读安全护栏已拦截该语句' : '查询执行失败'}</strong>
        <div class="banner-sub">${isBlocked
          ? '当前数据源已启用强制只读模式，仅允许 SELECT / SHOW / DESC 等只读语句，写操作不会发送到数据库。'
          : '请检查 SQL 语法、表名或数据源连接状态后重试。'}</div>
        <div class="banner-detail">${esc(msg)}</div>
        ${snippet ? `<div class="banner-detail">SQL: ${esc(snippet)}</div>` : ''}
      </div>
    </div>`;
  }

  function renderCell(v) {
    if (v === null || v === undefined) return '<td><span class="cell-null">NULL</span></td>';
    if (typeof v === 'number' || typeof v === 'boolean') {
      return `<td class="cell-num">${esc(v)}</td>`;
    }
    let text;
    if (typeof v === 'object') {
      try { text = JSON.stringify(v); } catch (e) { text = String(v); }
    } else {
      text = String(v);
    }
    const shortText = text.length > 300 ? text.slice(0, 300) + '…' : text;
    const titleText = text.length > 500 ? text.slice(0, 500) + '…' : text;
    return `<td title="${esc(titleText)}">${esc(shortText)}</td>`;
  }

  function renderQueryResult(data, sql) {
    const resultEl = $('#queryResult');
    const d = data || {};
    const rows = Array.isArray(d.rows) ? d.rows : [];
    let columns = Array.isArray(d.columns) ? d.columns.slice() : [];
    if (!columns.length && rows.length && rows[0] && typeof rows[0] === 'object' && !Array.isArray(rows[0])) {
      columns = Object.keys(rows[0]);
    }
    const rowCount = d.rowCount != null ? d.rowCount : rows.length;
    const durationMs = d.durationMs != null ? d.durationMs : 0;
    const truncated = !!d.truncated;
    const truncationReason = d.truncationReason ? String(d.truncationReason) : '超出最大行数限制';

    const rowArrays = rows.map((r) => {
      if (Array.isArray(r)) return r;
      if (r && typeof r === 'object') return columns.map((c) => r[c]);
      return [r];
    });

    const metaHtml = `<div class="result-meta">
      <span class="result-stat ok">查询成功</span>
      <span class="result-stat">耗时 <strong>${esc(durationMs)} ms</strong></span>
      <span class="result-stat">返回 <strong>${esc(rowCount)}</strong> 行</span>
      <span class="result-stat ${truncated ? 'warn' : ''}">${truncated ? '结果已截断（' + esc(truncationReason) + '）' : '结果完整'}</span>
      <span class="result-stat">数据源 <strong>${esc(d.sourceId || state.querySourceId)}</strong></span>
    </div>`;

    if (!rows.length || !columns.length) {
      resultEl.innerHTML = `${metaHtml}
        <div class="empty-state compact">
          <div class="empty-icon">${ICON.checkCircle}</div>
          <h4>查询成功，返回 0 行</h4>
          <p>语句已正常执行，当前结果集为空。</p>
        </div>`;
      return;
    }

    const thead = columns.map((c) => `<th>${esc(c)}</th>`).join('');
    const tbody = rowArrays.map((row) =>
      `<tr>${columns.map((c, i) => renderCell(row[i])).join('')}</tr>`
    ).join('');

    resultEl.innerHTML = `${metaHtml}
      <div class="result-table-wrap">
        <table class="result-table">
          <thead><tr>${thead}</tr></thead>
          <tbody>${tbody}</tbody>
        </table>
      </div>
      ${truncated ? '<div class="result-note">结果已截断：' + esc(truncationReason) + '。可在数据源设置中调整「最大返回行数」。</div>' : ''}`;
  }

  async function runQuery() {
    const sql = $('#sqlInput').value.trim();
    const sid = state.querySourceId;
    if (!sid) { toast('请先选择数据源', 'error'); return; }
    if (!sql) { toast('请输入要执行的 SQL 语句', 'error'); return; }

    let maxRows = parseInt($('#queryMaxRows').value, 10);
    if (!maxRows || maxRows < 1) maxRows = 200;
    state.queryMaxRowsTouched = true;

    const btn = $('#btnRunQuery');
    const resultEl = $('#queryResult');
    setBtnLoading(btn, true, '执行中…');
    resultEl.innerHTML = `<div class="empty-state compact">
      <span class="spinner-dot" style="width:18px;height:18px;margin-bottom:10px"></span>
      <h4>正在执行查询…</h4>
      <p>等待数据库返回结果，请稍候。</p>
    </div>`;

    try {
      const data = await api('/api/query', { method: 'POST', body: { sourceId: sid, sql, maxRows } });
      if (data && data.error) {
        renderQueryError(data.error, sql);
      } else {
        renderQueryResult(data || {}, sql);
      }
    } catch (e) {
      renderQueryError(e.message || '查询失败', sql);
    } finally {
      setBtnLoading(btn, false);
    }
  }

  /* =========================================================
     3. 一键接入 AI 工具
     ========================================================= */
  function clientMeta(id, name) {
    const key = String(id || '').toLowerCase();
    let meta = null;
    if (key.indexOf('antigravity') >= 0) meta = CLIENT_META.antigravity;
    else if (key === 'pi' || key === 'pi-cli' || key.indexOf('pi-cli') >= 0 || key.indexOf('picode') === 0) meta = CLIENT_META.pi;
    else if (key.indexOf('cursor') >= 0) meta = CLIENT_META.cursor;
    else if (key.indexOf('claude') >= 0) meta = CLIENT_META.claude;
    return {
      name: name || (meta ? meta.name : id),
      letter: meta ? meta.letter : String(name || id || '?').slice(0, 1).toUpperCase(),
      accent: meta ? meta.accent : 'slate'
    };
  }

  function firstDefined(obj, keys) {
    for (let i = 0; i < keys.length; i++) {
      const k = keys[i];
      if (obj[k] !== undefined && obj[k] !== null) return obj[k];
    }
    return undefined;
  }

  function truthy(v) {
    return v === true || v === 'true' || v === 1 || v === 'yes' || v === 'installed' || v === 'configured';
  }

  function normalizeClient(raw, idx) {
    const c = raw || {};
    const id = String(c.id || c.clientId || c.key || c.client || ['antigravity', 'pi', 'cursor', 'claude'][idx] || `client-${idx}`);
    const meta = clientMeta(id, c.name || c.displayName || c.label);

    const detectedRaw = firstDefined(c, ['detected', 'available', 'present', 'installed', 'found', 'exists']);
    const configuredRaw = firstDefined(c, ['configured', 'hasConfig', 'mcpConfigured', 'configInstalled', 'written']);

    return {
      id,
      name: meta.name,
      letter: meta.letter,
      accent: meta.accent,
      detected: truthy(detectedRaw),
      configPath: c.configPath || c.configFile || c.path || c.settingsPath || '',
      configured: truthy(configuredRaw)
    };
  }

  async function loadClients() {
    try {
      const data = await api('/api/clients');
      state.clients = (Array.isArray(data.clients) ? data.clients : []).map(normalizeClient);
      if (data.mcpUrl) state.mcpUrl = data.mcpUrl;
    } catch (e) {
      if (!state.clients.length) state.clients = [];
      toast('加载客户端状态失败：' + e.message, 'error');
    }
    renderClients();
    renderGenericSnippets();
  }

  function renderClients() {
    const grid = $('#clientsGrid');
    if (!grid) return;
    if (!state.clients.length) {
      grid.innerHTML = `<div class="empty-state">
        <div class="empty-icon">${ICON.db}</div>
        <h4>未检测到可接入的 AI 客户端</h4>
        <p>请确认本机已安装 Antigravity、pi CLI、Cursor 或 Claude Code，然后点击「刷新检测状态」。</p>
      </div>`;
      return;
    }

    grid.innerHTML = state.clients.map((c) => {
      const busy = state.clientBusy[c.id];
      const disabledAttr = busy ? 'disabled' : '';
      return `<article class="client-card" data-client-id="${esc(c.id)}">
        <div class="client-head">
          <div class="client-logo accent-${esc(c.accent)}">${esc(c.letter)}</div>
          <div class="client-title">
            <h3>${esc(c.name)}</h3>
            <span class="client-id">${esc(c.id)}</span>
          </div>
          <span class="detect-badge ${c.detected ? 'detected' : 'missing'}">${c.detected ? '已检测到' : '未检测到'}</span>
        </div>
        <div class="client-info">
          <div class="client-info-row">
            <span class="client-info-label">配置文件</span>
            <span class="client-info-value">${c.configPath ? `<code>${esc(c.configPath)}</code>` : '<span class="state-badge unknown">未检测到路径</span>'}</span>
          </div>
          <div class="client-info-row">
            <span class="client-info-label">MCP 配置</span>
            <span class="client-info-value"><span class="state-badge ${c.configured ? 'yes' : 'no'}">${c.configured ? '已配置' : '未配置'}</span></span>
          </div>
        </div>
        <div class="client-actions">
          <button class="btn btn-sm btn-primary ${busy === 'install' ? 'is-loading' : ''}" type="button" data-action="install" ${disabledAttr}>
            ${busy === 'install' ? '写入中…' : '一键写入 MCP 配置'}
          </button>
          <button class="btn btn-sm btn-danger-ghost ${busy === 'uninstall' ? 'is-loading' : ''}" type="button" data-action="uninstall" ${disabledAttr}>
            ${busy === 'uninstall' ? '移除中…' : '移除配置'}
          </button>
          <button class="btn btn-sm btn-ghost" type="button" data-action="snippet" ${disabledAttr}>查看 / 复制 JSON 片段</button>
        </div>
      </article>`;
    }).join('');
  }

  function getClientInstallToken() {
    const el = $('#clientInstallToken');
    return el ? el.value.trim() : '';
  }

  async function installClient(id) {
    if (state.clientBusy[id]) return;
    const providedToken = getClientInstallToken();
    const needToken = !!(state.status && state.status.server && state.status.server.hasAuthToken);
    if (needToken && !providedToken) {
      toast('当前 MCP 端点需要访问 Token。请先在「访问控制」创建 Token，并粘贴到「安装用 Token」输入框后再安装。', 'error', 5600);
      return;
    }
    state.clientBusy[id] = 'install';
    renderClients();
    try {
      const body = { serverName: 'db-mcp-hub' };
      if (providedToken) body.token = providedToken;
      const data = await api(`/api/clients/${encodeURIComponent(id)}/install`, {
        method: 'POST',
        body
      });
      if (data && data.error) throw new Error(data.error);
      const input = $('#clientInstallToken');
      if (input) input.value = '';
      toast('已写入 MCP 配置', 'success');
      await loadClients();
    } catch (e) {
      toast('写入配置失败：' + (e.message || '未知错误'), 'error');
    } finally {
      delete state.clientBusy[id];
      renderClients();
    }
  }

  function removeClient(id) {
    const client = state.clients.find((c) => c.id === id);
    const name = client ? client.name : id;
    openConfirm(
      `确定要从「${name}」中移除 db-mcp-hub 的 MCP 配置吗？移除后该客户端将无法调用本服务。`,
      async () => {
        state.clientBusy[id] = 'uninstall';
        renderClients();
        try {
          const data = await api(`/api/clients/${encodeURIComponent(id)}/uninstall`, {
            method: 'POST',
            body: { serverName: 'db-mcp-hub' }
          });
          if (data && data.error) throw new Error(data.error);
          toast(`已移除 ${name} 的 MCP 配置`, 'success');
          await loadClients();
        } finally {
          delete state.clientBusy[id];
          renderClients();
        }
      },
      { title: '移除 MCP 配置', okText: '确认移除' }
    );
  }

  function prettyJsonMaybe(text) {
    const t = String(text || '').trim();
    if (!t) return '';
    if ((t.startsWith('{') && t.endsWith('}')) || (t.startsWith('[') && t.endsWith(']'))) {
      try { return JSON.stringify(JSON.parse(t), null, 2); } catch (e) { return t; }
    }
    return t;
  }

  async function showClientSnippet(id) {
    const client = state.clients.find((c) => c.id === id);
    try {
      const data = await api(`/api/clients/${encodeURIComponent(id)}/snippet`);
      if (data && data.error) throw new Error(data.error);
      let snippet = data.snippet;
      if (snippet != null && typeof snippet === 'object') snippet = JSON.stringify(snippet, null, 2);
      const pretty = prettyJsonMaybe(snippet || '');
      $('#snippetModalTitle').textContent = `${client ? client.name : id} · MCP 配置片段`;
      $('#snippetModalSub').textContent = '将以下 JSON 片段合并到客户端 MCP 配置文件中即可。片段仅包含 Token 占位符，不会显示明文 Token。';
      $('#snippetPathHint').textContent = client && client.configPath ? `配置文件：${client.configPath}` : '';
      $('#snippetContent').textContent = pretty || '（后端未返回配置片段）';
      openModal('snippetModal');
    } catch (e) {
      toast('获取配置片段失败：' + (e.message || '未知错误'), 'error');
    }
  }

  function renderGenericSnippets() {
    const httpEl = $('#httpSnippet');
    const stdioEl = $('#stdioSnippet');
    if (!httpEl || !stdioEl) return;
    const url = (state.status && state.status.mcpUrl) || state.mcpUrl || (location.origin + '/mcp');
    const needAuth = !state.anonymousAccess && !!(state.status && state.status.server && state.status.server.hasAuthToken);
    const httpServer = { url };
    if (needAuth) {
      httpServer.headers = {
        Authorization: 'Bearer <YOUR_MCP_TOKEN>'
      };
    }
    const http = {
      mcpServers: {
        'db-mcp-hub': httpServer
      }
    };
    const executablePath = (state.status && state.status.executablePath) || 'db-mcp-hub';
    const configPath = (state.status && state.status.configPath) || '<CONFIG_PATH>';
    const stdio = {
      mcpServers: {
        'db-mcp-hub': {
          command: executablePath,
          args: ['--stdio', '--config', configPath]
        }
      }
    };
    state.genericSnippets.http = JSON.stringify(http, null, 2);
    state.genericSnippets.stdio = JSON.stringify(stdio, null, 2);
    httpEl.textContent = state.genericSnippets.http;
    stdioEl.textContent = state.genericSnippets.stdio;
  }

  /* =========================================================
     4. 访问控制 · MCP Token / 匿名访问 / 修改密码
     ========================================================= */
  function renderTokens() {
    const wrap = $('#tokensList');
    if (!wrap) return;
    const tokens = Array.isArray(state.tokens) ? state.tokens : [];
    const hasTokens = tokens.length > 0;

    const sw = $('#anonymousSwitch');
    const lbl = $('#anonymousLabel');
    if (sw) {
      sw.checked = !hasTokens && !!state.anonymousAccess;
      sw.disabled = hasTokens;
    }
    if (lbl) {
      lbl.textContent = hasTokens
        ? '存在 Token，匿名访问强制关闭'
        : (state.anonymousAccess ? '已开启（无需 Token）' : '已关闭');
    }

    if (!tokens.length) {
      wrap.innerHTML = `<div class="empty-state compact">
        <div class="empty-icon">${ICON.key}</div>
        <h4>还没有 MCP Token</h4>
        <p>新增 Token 可限制客户端访问的数据源范围。若确实需要无 Token 访问，可在上方显式开启匿名访问。</p>
      </div>`;
      return;
    }

    wrap.innerHTML = tokens.map((t) => {
      const srcIds = Array.isArray(t.sourceIds) ? t.sourceIds : [];
      let scope = '未选择数据源';
      if (t.allSources) {
        scope = '全部数据源';
      } else if (srcIds.length) {
        scope = srcIds.map((id) => {
          const s = state.sources.find((x) => x.id === id);
          return s ? (s.name || s.id) : id;
        }).join('、');
      }
      const hasPlain = !!(t.token && String(t.token).trim());
      const tokenBlock = hasPlain
        ? `<div class="token-secret">
            <div class="token-secret-head">
              <span class="meta-label">Token 明文</span>
              <button class="btn btn-xs btn-secondary" type="button" data-action="copy-token" data-id="${esc(t.id)}">复制 Token</button>
            </div>
            <code class="token-secret-value">${esc(t.token)}</code>
          </div>`
        : `<div class="token-secret">
            <div class="token-secret-head">
              <span class="meta-label">Token 明文</span>
            </div>
            <span class="field-hint">旧版仅保存摘要，无法反查明文；如需查看请重新生成或新建 Token。</span>
          </div>`;
      return `<article class="card token-card" data-token-id="${esc(t.id)}">
        <div class="token-card-head">
          <div>
            <h3 class="token-name">${esc(t.name || t.id)}</h3>
            <div class="token-id">ID: <code>${esc(t.id)}</code> ${t.legacy ? '<span class="pill pill-warn">旧版单 Token</span>' : ''}</div>
          </div>
        </div>
        <div class="token-scope">
          <span class="meta-label">访问范围</span>
          <div class="meta-value">${t.allSources
            ? '<span class="state-badge yes">全部数据源</span>'
            : `<span class="state-badge">${esc(scope)}</span>`}</div>
        </div>
        ${tokenBlock}
        <div class="source-actions">
          <button class="btn btn-sm btn-secondary" type="button" data-action="edit-token" data-id="${esc(t.id)}">编辑</button>
          <button class="btn btn-sm btn-danger-ghost" type="button" data-action="delete-token" data-id="${esc(t.id)}">撤销</button>
        </div>
      </article>`;
    }).join('');
  }

  async function loadTokens() {
    try {
      const data = await api('/api/tokens');
      state.tokens = Array.isArray(data.tokens) ? data.tokens : [];
      state.anonymousAccess = !!data.anonymous;
      state.tokensLoaded = true;
    } catch (e) {
      if (!state.tokensLoaded) {
        state.tokens = [];
        state.anonymousAccess = false;
      }
      toast('加载访问控制失败：' + e.message, 'error');
    }
    renderTokens();
  }

  function showTokenFormError(message) {
    const el = $('#tokenFormError');
    if (!el) return;
    el.textContent = message || '';
    el.classList.toggle('hidden', !message);
  }

  function hideTokenFormError() {
    showTokenFormError('');
  }

  function renderTokenSourceList(selectedIds) {
    const wrap = $('#tokenSourceList');
    if (!wrap) return;
    if (!state.sources.length) {
      wrap.innerHTML = '<div class="field-hint">暂无可选数据源，请先在「数据源管理」中新增数据源。</div>';
      return;
    }
    const selected = new Set(Array.isArray(selectedIds) ? selectedIds : []);
    wrap.innerHTML = state.sources.map((s) => `<label class="checkbox-line">
      <input type="checkbox" class="token-source-cb" value="${esc(s.id)}" ${selected.has(s.id) ? 'checked' : ''}>
      <span>${esc(s.name || s.id)} <code>${esc(s.id)}</code></span>
    </label>`).join('');
  }

  function syncTokenSourcesUI() {
    const allCb = $('#tokenAllSources');
    const field = $('#tokenSourcesField');
    if (!allCb || !field) return;
    const all = allCb.checked;
    field.classList.toggle('hidden', all);
    $$('.token-source-cb').forEach((cb) => { cb.disabled = all; });
  }

  async function openTokenModal(token) {
    if (!state.sourcesLoaded) await loadSources();
    const isEdit = !!(token && token.id);
    state.tokenForm = { editingId: isEdit ? token.id : null };

    $('#tokenModalTitle').textContent = isEdit ? '编辑 Token' : '新增 Token';
    $('#tokenModalSub').textContent = isEdit
      ? '修改 Token 名称与可访问数据源范围。'
      : '创建后将生成可用于接入 MCP 的访问令牌，可随时在访问控制列表查看和复制。';
    $('#tokenName').value = token ? (token.name || '') : '';
    const allSources = token ? !!token.allSources : false;
    $('#tokenAllSources').checked = allSources;
    renderTokenSourceList(token && Array.isArray(token.sourceIds) ? token.sourceIds : []);
    syncTokenSourcesUI();
    hideTokenFormError();
    openModal('tokenModal');
  }

  function collectTokenForm() {
    const allSources = $('#tokenAllSources').checked;
    const sourceIds = $$('.token-source-cb:checked').map((cb) => cb.value);
    return {
      name: $('#tokenName').value.trim(),
      sourceIds: allSources ? [] : sourceIds,
      allSources
    };
  }

  async function saveTokenForm(e) {
    if (e) e.preventDefault();
    hideTokenFormError();
    const payload = collectTokenForm();
    if (!payload.name) {
      showTokenFormError('请填写 Token 名称');
      return;
    }
    if (!payload.allSources && payload.sourceIds.length === 0) {
      showTokenFormError('请至少选择一个数据源，或勾选允许访问全部数据源');
      return;
    }

    const btn = $('#btnSaveToken');
    const editingId = state.tokenForm.editingId;
    setBtnLoading(btn, true, '保存中…');
    try {
      let data;
      if (editingId) {
        data = await api(`/api/tokens/${encodeURIComponent(editingId)}`, { method: 'PUT', body: payload });
      } else {
        data = await api('/api/tokens', { method: 'POST', body: payload });
      }
      if (data && data.error) throw new Error(data.error);
      closeModal('tokenModal');
      await loadTokens();
      await loadStatus();
      if (!editingId && data && data.token) {
        $('#tokenOnceValue').textContent = data.token;
        openModal('tokenOnceModal');
        toast('Token 已创建，可在列表随时查看或复制', 'success', 4200);
      } else {
        toast('Token 已更新', 'success');
      }
    } catch (err) {
      showTokenFormError(err && err.message ? err.message : '保存 Token 失败');
      toast('保存 Token 失败：' + (err && err.message ? err.message : '未知错误'), 'error');
    } finally {
      setBtnLoading(btn, false);
    }
  }

  function deleteToken(id) {
    const t = state.tokens.find((x) => x.id === id);
    const name = t ? (t.name || t.id) : id;
    const lastHint = state.tokens.length <= 1
      ? '这是最后一个 Token，撤销后不会自动开启匿名访问，仍需显式开启匿名访问。'
      : '';
    openConfirm(
      `确定要撤销 Token「${name}」吗？使用该 Token 的客户端将立即无法访问 MCP。${lastHint}`,
      async () => {
        const data = await api(`/api/tokens/${encodeURIComponent(id)}`, { method: 'DELETE' });
        if (data && data.error) throw new Error(data.error);
        toast('Token 已撤销', 'success');
        await loadTokens();
        await loadStatus();
      },
      { title: '撤销 Token', okText: '确认撤销' }
    );
  }

  function handleAnonymousToggle() {
    const sw = $('#anonymousSwitch');
    if (!sw) return;
    const target = !!sw.checked;

    if (state.tokens.length > 0) {
      sw.checked = false;
      toast('存在 Token 时匿名访问强制关闭', 'error');
      return;
    }

    if (target) {
      sw.checked = false;
      openConfirm(
        '开启匿名访问后，任何能访问 MCP 端点的客户端无需 Token 即可查询已授权数据源。请确认仅在可信局域网使用。确定要开启匿名访问吗？',
        async () => {
          const data = await api('/api/tokens/access', { method: 'PUT', body: { anonymous: true } });
          if (data && data.error) throw new Error(data.error);
          state.anonymousAccess = true;
          toast('已开启匿名访问', 'success');
          await loadTokens();
          await loadStatus();
        },
        { title: '开启匿名访问', okText: '确认开启', danger: true }
      );
      return;
    }

    sw.checked = false;
    api('/api/tokens/access', { method: 'PUT', body: { anonymous: false } })
      .then(async (data) => {
        if (data && data.error) throw new Error(data.error);
        state.anonymousAccess = false;
        toast('已关闭匿名访问', 'success');
        await loadTokens();
        await loadStatus();
      })
      .catch((err) => {
        sw.checked = true;
        toast('关闭匿名访问失败：' + (err && err.message ? err.message : '未知错误'), 'error');
      });
  }

  async function changePassword(e) {
    if (e) e.preventDefault();
    const oldPassword = $('#oldPassword').value;
    const newPassword = $('#newPassword').value;
    const confirmNewPassword = $('#confirmNewPassword').value;

    if (!oldPassword) { toast('请填写当前密码', 'error'); return; }
    if (!newPassword) { toast('请填写新密码', 'error'); return; }
    if (newPassword !== confirmNewPassword) { toast('两次输入的新密码不一致', 'error'); return; }

    const btn = $('#btnChangePassword');
    setBtnLoading(btn, true, '提交中…');
    try {
      const data = await api('/api/auth/password', {
        method: 'POST',
        body: { oldPassword, newPassword }
      });
      if (data && data.error) throw new Error(data.error);
      toast('密码已修改，请使用新密码重新登录', 'success', 5200);
      clearSensitiveState();
      showAuth('login', '密码已修改，请使用新密码重新登录');
    } catch (err) {
      toast('修改密码失败：' + (err && err.message ? err.message : '未知错误'), 'error');
    } finally {
      setBtnLoading(btn, false);
    }
  }

  /* =========================================================
     5. 审计日志
     ========================================================= */
  async function loadLogs(silent) {
    if (state.logsLoading) return;
    state.logsLoading = true;
    try {
      const data = await api('/api/logs?limit=100');
      const logs = Array.isArray(data.logs) ? data.logs : [];
      const sig = logs.map((l) => `${l.id}|${l.timestamp}|${l.status}`).join(',');
      if (!silent || sig !== state.logsSignature) {
        state.logs = logs;
        state.logsSignature = sig;
        renderLogs();
      }
      state.logsLoaded = true;
    } catch (e) {
      if (!silent) {
        if (!state.logsLoaded) {
          const wrap = $('#logsTableWrap');
          if (wrap) {
            wrap.innerHTML = `<div class="logs-empty"><strong>加载审计日志失败</strong>${esc(e.message || '请稍后重试')}</div>`;
          }
        }
        toast('加载审计日志失败：' + e.message, 'error');
      }
    } finally {
      state.logsLoading = false;
    }
  }

  function renderLogs() {
    const wrap = $('#logsTableWrap');
    if (!wrap) return;
    if (!state.logs.length) {
      wrap.innerHTML = `<div class="logs-empty">
        <strong>暂无审计日志</strong>
        执行 SQL 试跑或通过 AI 工具调用 MCP 后，调用记录会实时显示在这里。
      </div>`;
      return;
    }
    const rowsHtml = state.logs.map((l) => {
      const statusRaw = String(l.status || 'ok').toLowerCase();
      const status = (statusRaw === 'ok' || statusRaw === 'blocked' || statusRaw === 'error') ? statusRaw : 'error';
      const statusLabel = status === 'ok' ? '成功' : status === 'blocked' ? '已拦截' : '失败';
      const ch = String(l.channel || 'ui').toLowerCase();
      const chCls = ch === 'mcp' ? 'mcp' : ch === 'ui' ? 'ui' : 'other';
      const sql = l.sql || '';
      const sqlShort = sql.length > 90 ? sql.slice(0, 90) + '…' : sql;
      const statusTitle = l.error ? `错误：${l.error}` : statusLabel;
      const dur = l.durationMs != null ? `${l.durationMs} ms` : '—';
      const rowCount = l.rowCount != null ? l.rowCount : '—';
      return `<tr>
        <td class="log-time" title="${esc(l.timestamp || '')}">${esc(formatTime(l.timestamp))}</td>
        <td><span class="log-channel ${chCls}">${esc(ch)}</span></td>
        <td class="log-tool">${esc(l.tool || '—')}</td>
        <td class="log-source">${esc(l.sourceId || '—')}</td>
        <td><div class="log-sql" title="${esc(sql)}">${esc(sqlShort || '—')}</div></td>
        <td class="log-num">${esc(dur)}</td>
        <td class="log-num">${esc(rowCount)}</td>
        <td><span class="log-status ${status}" title="${esc(statusTitle)}">${statusLabel}</span></td>
      </tr>`;
    }).join('');
    wrap.innerHTML = `<table class="logs-table">
      <thead>
        <tr>
          <th>时间</th><th>来源</th><th>工具</th><th>数据源</th><th>SQL 摘要</th><th>耗时</th><th>行数</th><th>状态</th>
        </tr>
      </thead>
      <tbody>${rowsHtml}</tbody>
    </table>`;
  }

  function startLogTimer() {
    stopLogTimer();
    if (!state.logAutoRefresh) return;
    state.logTimer = setInterval(() => {
      if (state.activeTab === 'logs' && state.logAutoRefresh) loadLogs(true);
    }, 3000);
  }

  function stopLogTimer() {
    if (state.logTimer) {
      clearInterval(state.logTimer);
      state.logTimer = null;
    }
  }

  function clearLogs() {
    openConfirm(
      '确定要清空全部审计日志吗？此操作不可恢复。',
      async () => {
        const data = await api('/api/logs', { method: 'DELETE' });
        if (data && data.error) throw new Error(data.error);
        state.logs = [];
        state.logsSignature = '';
        state.logsLoaded = true;
        renderLogs();
        toast('审计日志已清空', 'success');
      },
      { title: '清空审计日志', okText: '确认清空' }
    );
  }

  /* =========================================================
     服务设置
     ========================================================= */
  function renderSettings() {
    const s = state.status;
    const cfgEl = $('#settingConfigPath');
    if (cfgEl) cfgEl.textContent = (s && s.configPath) || '—';

    if (s && s.server && !state.settingsDirty) {
      const hostEl = $('#settingHost');
      const portEl = $('#settingPort');
      if (hostEl && document.activeElement !== hostEl) hostEl.value = s.server.host || '';
      if (portEl && document.activeElement !== portEl) portEl.value = s.server.port != null ? s.server.port : '';
    }
  }

  async function saveSettings(e) {
    if (e) e.preventDefault();
    const host = $('#settingHost').value.trim();
    const port = parseInt($('#settingPort').value, 10);

    if (!host) { toast('请填写监听地址', 'error'); return; }
    if (!port || port < 1 || port > 65535) { toast('请填写有效端口（1 - 65535）', 'error'); return; }

    const payload = { host, port };
    const btn = $('#btnSaveSettings');
    setBtnLoading(btn, true, '保存中…');
    try {
      const data = await api('/api/settings', { method: 'PUT', body: payload });
      if (data && data.error) throw new Error(data.error);
      state.settingsDirty = false;
      const notice = $('#restartNotice');
      if (notice) notice.classList.remove('hidden');
      toast('设置已保存，请重启 DB MCP Hub 服务使配置生效', 'success');
      await loadStatus();
      if (data && data.server && state.status) {
        state.status.server = Object.assign({}, state.status.server || {}, data.server);
      }
      renderSettings();
    } catch (err) {
      toast('保存设置失败：' + (err.message || '未知错误'), 'error');
    } finally {
      setBtnLoading(btn, false);
    }
  }

  /* =========================================================
     标签页切换
     ========================================================= */
  async function switchTab(tab) {
    if (!document.getElementById('view-' + tab)) return;
    state.activeTab = tab;
    $$('.nav-item').forEach((btn) => btn.classList.toggle('active', btn.dataset.tab === tab));
    $$('.view').forEach((view) => view.classList.toggle('active', view.id === 'view-' + tab));

    if (tab === 'sql') {
      ensureQueryData();
    } else if (tab === 'clients') {
      loadClients();
    } else if (tab === 'access') {
      if (!state.sourcesLoaded) await loadSources();
      await loadTokens();
    } else if (tab === 'logs') {
      loadLogs(true);
      renderSettings();
    }

    if (tab === 'logs' && state.logAutoRefresh) startLogTimer();
    else stopLogTimer();

    window.scrollTo({ top: 0, behavior: 'smooth' });
  }

  /* =========================================================
     刷新全部
     ========================================================= */
  async function refreshAll(showToast) {
    const btn = $('#btnRefreshAll');
    if (btn) btn.disabled = true;
    try {
      await Promise.allSettled([
        loadStatus(),
        loadSources(),
        loadClients(),
        loadLogs(true),
        loadTokens()
      ]);
      if (showToast) toast('全部数据已刷新', 'success');
    } finally {
      if (btn) btn.disabled = false;
    }
  }

  async function loadInitialData() {
    await Promise.allSettled([
      loadStatus(),
      loadSources(),
      loadClients(),
      loadLogs(true)
    ]);
    syncQuerySourceSelect();
    renderSettings();
    renderGenericSnippets();
  }

  /* =========================================================
     事件绑定
     ========================================================= */
  function bindEvents() {
    // 登录 / 首次设置
    const authForm = $('#authForm');
    if (authForm) authForm.addEventListener('submit', handleAuthSubmit);
    const logoutBtn = $('#btnLogout');
    if (logoutBtn) logoutBtn.addEventListener('click', handleLogout);

    // 侧边导航
    const nav = $('#nav');
    if (nav) {
      nav.addEventListener('click', (e) => {
        const btn = e.target.closest('.nav-item[data-tab]');
        if (!btn) return;
        switchTab(btn.dataset.tab);
      });
    }

    // 顶部状态栏
    const copyUrlBtn = $('#btnCopyMcpUrl');
    if (copyUrlBtn) {
      copyUrlBtn.addEventListener('click', () => {
        const url = (state.status && state.status.mcpUrl) || state.mcpUrl || '';
        copyText(url, 'MCP 端点地址已复制');
      });
    }
    const refreshBtn = $('#btnRefreshAll');
    if (refreshBtn) refreshBtn.addEventListener('click', () => refreshAll(true));

    // 数据源管理
    const addBtn = $('#btnAddSource');
    if (addBtn) addBtn.addEventListener('click', () => openSourceModal(null));
    const importBtn = $('#btnImportProps');
    if (importBtn) importBtn.addEventListener('click', openImportModal);

    const sourcesGrid = $('#sourcesGrid');
    if (sourcesGrid) {
      sourcesGrid.addEventListener('click', (e) => {
        const emptyBtn = e.target.closest('[data-empty-action]');
        if (emptyBtn) {
          if (emptyBtn.dataset.emptyAction === 'add') openSourceModal(null);
          else openImportModal();
          return;
        }
        const btn = e.target.closest('button[data-action]');
        if (!btn) return;
        const id = btn.dataset.id;
        const action = btn.dataset.action;
        if (action === 'test') testSourceFromCard(id);
        else if (action === 'edit') {
          const src = state.sources.find((s) => s.id === id);
          if (src) openSourceModal(src, { edit: true });
        } else if (action === 'delete') {
          deleteSource(id);
        }
      });
    }

    // 数据源弹窗
    const srcType = $('#srcType');
    if (srcType) srcType.addEventListener('change', onSrcTypeChange);
    const modeGroup = $('#oracleModeGroup');
    if (modeGroup) {
      modeGroup.addEventListener('click', (e) => {
        const btn = e.target.closest('.seg-btn[data-mode]');
        if (!btn) return;
        setOracleMode(btn.dataset.mode);
      });
    }
    const readOnlyCb = $('#srcReadOnly');
    if (readOnlyCb) readOnlyCb.addEventListener('change', updateGuardUI);
    const testSourceBtn = $('#btnTestSource');
    if (testSourceBtn) testSourceBtn.addEventListener('click', testSourceForm);
    const saveSourceBtn = $('#btnSaveSource');
    if (saveSourceBtn) saveSourceBtn.addEventListener('click', saveSourceForm);

    // 导入 properties
    const doImportBtn = $('#btnDoImport');
    if (doImportBtn) doImportBtn.addEventListener('click', doImportProperties);

    // SQL 工作台
    const querySourceSelect = $('#querySourceSelect');
    if (querySourceSelect) {
      querySourceSelect.addEventListener('change', () => {
        state.querySourceId = querySourceSelect.value || '';
        state.queryMaxRowsTouched = false;
        state.objects = [];
        state.objectsLoadedFor = null;
        state.selectedObjectKey = null;
        state.objectReqSeq += 1;
        state.objectsLoading = false;
        showBrowserList();
        const src = currentQuerySource();
        if (src) $('#queryMaxRows').value = src.maxRows || 200;
        renderSamples();
        const resultEl = $('#queryResult');
        if (resultEl) resultEl.innerHTML = QUERY_PLACEHOLDER_HTML;
        loadObjects();
      });
    }

    const reloadObjectsBtn = $('#btnReloadObjects');
    if (reloadObjectsBtn) {
      reloadObjectsBtn.addEventListener('click', () => {
        const searchEl = $('#objectSearchInput');
        loadObjects(searchEl ? searchEl.value.trim() : '');
      });
    }
    const searchObjectsBtn = $('#btnSearchObjects');
    if (searchObjectsBtn) {
      searchObjectsBtn.addEventListener('click', () => {
        if (!state.querySourceId) { toast('请先选择数据源', 'error'); return; }
        loadObjects($('#objectSearchInput').value.trim());
      });
    }
    const searchInput = $('#objectSearchInput');
    if (searchInput) {
      let timer = null;
      searchInput.addEventListener('input', () => {
        clearTimeout(timer);
        timer = setTimeout(() => {
          if (state.activeTab !== 'sql' || !state.querySourceId) return;
          loadObjects(searchInput.value.trim());
        }, 450);
      });
      searchInput.addEventListener('keydown', (e) => {
        if (e.key === 'Enter') {
          e.preventDefault();
          clearTimeout(timer);
          if (state.querySourceId) loadObjects(searchInput.value.trim());
        }
      });
    }

    const objectList = $('#objectList');
    if (objectList) {
      objectList.addEventListener('click', (e) => {
        const item = e.target.closest('.object-item[data-obj-index]');
        if (!item) return;
        const idx = parseInt(item.dataset.objIndex, 10);
        if (!isNaN(idx)) describeObject(idx);
      });
    }
    const backBtn = $('#btnBackToObjects');
    if (backBtn) {
      backBtn.addEventListener('click', () => {
        state.selectedObjectKey = null;
        showBrowserList();
        renderObjectList();
      });
    }

    const samplesWrap = $('#sqlSamples');
    if (samplesWrap) {
      samplesWrap.addEventListener('click', (e) => {
        const chip = e.target.closest('.sample-chip[data-sample-index]');
        if (!chip) return;
        const idx = parseInt(chip.dataset.sampleIndex, 10);
        const sample = state.currentSamples[idx];
        if (!sample) return;
        const sqlInput = $('#sqlInput');
        sqlInput.value = sample.sql;
        sqlInput.focus();
        toast(`已填入示例：${sample.label}`, 'info', 1600);
      });
    }

    const runBtn = $('#btnRunQuery');
    if (runBtn) runBtn.addEventListener('click', runQuery);
    const sqlInput = $('#sqlInput');
    if (sqlInput) {
      sqlInput.addEventListener('keydown', (e) => {
        if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
          e.preventDefault();
          runQuery();
        }
      });
    }
    const maxRowsInput = $('#queryMaxRows');
    if (maxRowsInput) {
      maxRowsInput.addEventListener('input', () => { state.queryMaxRowsTouched = true; });
    }

    // 客户端接入
    const clientsGrid = $('#clientsGrid');
    if (clientsGrid) {
      clientsGrid.addEventListener('click', (e) => {
        const btn = e.target.closest('button[data-action]');
        if (!btn) return;
        const card = btn.closest('[data-client-id]');
        if (!card) return;
        const id = card.dataset.clientId;
        const action = btn.dataset.action;
        if (action === 'install') installClient(id);
        else if (action === 'uninstall') removeClient(id);
        else if (action === 'snippet') showClientSnippet(id);
      });
    }
    const reloadClientsBtn = $('#btnReloadClients');
    if (reloadClientsBtn) {
      reloadClientsBtn.addEventListener('click', async () => {
        await loadClients();
        toast('客户端检测状态已刷新', 'success');
      });
    }

    // 通用配置片段复制
    $$('[data-copy-snippet]').forEach((btn) => {
      btn.addEventListener('click', () => {
        const key = btn.dataset.copySnippet;
        const text = state.genericSnippets && state.genericSnippets[key] ? state.genericSnippets[key] : '';
        copyText(text, key === 'http' ? 'Streamable HTTP 配置片段已复制' : 'Stdio 启动参数已复制');
      });
    });

    // 访问控制
    const addTokenBtn = $('#btnAddToken');
    if (addTokenBtn) addTokenBtn.addEventListener('click', () => openTokenModal(null));
    const tokensList = $('#tokensList');
    if (tokensList) {
      tokensList.addEventListener('click', (e) => {
        const btn = e.target.closest('button[data-action]');
        if (!btn) return;
        const id = btn.dataset.id;
        const action = btn.dataset.action;
        if (action === 'copy-token') {
          const t = state.tokens.find((x) => x.id === id);
          if (t && t.token) copyText(t.token, 'Token 已复制到剪贴板');
        } else if (action === 'edit-token') {
          const t = state.tokens.find((x) => x.id === id);
          if (t) openTokenModal(t);
        } else if (action === 'delete-token') {
          deleteToken(id);
        }
      });
    }
    const anonymousSwitch = $('#anonymousSwitch');
    if (anonymousSwitch) anonymousSwitch.addEventListener('change', handleAnonymousToggle);
    const tokenAllSources = $('#tokenAllSources');
    if (tokenAllSources) tokenAllSources.addEventListener('change', syncTokenSourcesUI);
    const tokenForm = $('#tokenForm');
    if (tokenForm) tokenForm.addEventListener('submit', saveTokenForm);
    const saveTokenBtn = $('#btnSaveToken');
    if (saveTokenBtn) saveTokenBtn.addEventListener('click', saveTokenForm);
    const copyTokenOnceBtn = $('#btnCopyTokenOnce');
    if (copyTokenOnceBtn) {
      copyTokenOnceBtn.addEventListener('click', () => {
        const value = $('#tokenOnceValue') ? $('#tokenOnceValue').textContent : '';
        copyText(value, 'Token 已复制到剪贴板');
      });
    }
    const passwordForm = $('#passwordForm');
    if (passwordForm) passwordForm.addEventListener('submit', changePassword);

    // 日志
    const logAuto = $('#logAutoRefresh');
    if (logAuto) {
      logAuto.addEventListener('change', () => {
        state.logAutoRefresh = logAuto.checked;
        if (state.logAutoRefresh && state.activeTab === 'logs') startLogTimer();
        else stopLogTimer();
      });
    }
    const refreshLogsBtn = $('#btnRefreshLogs');
    if (refreshLogsBtn) {
      refreshLogsBtn.addEventListener('click', async () => {
        await loadLogs(false);
        toast('日志已刷新', 'success');
      });
    }
    const clearLogsBtn = $('#btnClearLogs');
    if (clearLogsBtn) clearLogsBtn.addEventListener('click', clearLogs);

    // 设置
    const settingsForm = $('#settingsForm');
    if (settingsForm) settingsForm.addEventListener('submit', saveSettings);
    ['#settingHost', '#settingPort'].forEach((sel) => {
      const el = $(sel);
      if (el) el.addEventListener('input', () => { state.settingsDirty = true; });
    });
    const copyConfigPathBtn = $('#btnCopyConfigPath');
    if (copyConfigPathBtn) {
      copyConfigPathBtn.addEventListener('click', () => {
        const path = (state.status && state.status.configPath) || '';
        copyText(path, '配置文件路径已复制');
      });
    }

    // 确认弹窗
    const confirmOk = $('#btnConfirmOk');
    if (confirmOk) confirmOk.addEventListener('click', handleConfirmOk);

    // 弹窗关闭按钮（data-close）
    document.addEventListener('click', (e) => {
      const closer = e.target.closest('[data-close]');
      if (!closer) return;
      const id = closer.dataset.close;
      if (id === 'authModal') return;
      closeModal(id);
      if (id === 'confirmModal') state.confirmHandler = null;
    });

    // 点击遮罩关闭
    $$('.modal-backdrop').forEach((backdrop) => {
      backdrop.addEventListener('mousedown', (e) => {
        if (e.target !== backdrop) return;
        if (backdrop.id === 'authModal') return;
        closeModal(backdrop.id);
        if (backdrop.id === 'confirmModal') state.confirmHandler = null;
      });
    });

    // ESC 关闭弹窗
    document.addEventListener('keydown', (e) => {
      if (e.key !== 'Escape') return;
      const openModals = $$('.modal-backdrop.open');
      if (!openModals.length) return;
      const top = openModals[openModals.length - 1];
      if (top.id === 'authModal') return;
      closeModal(top.id);
      if (top.id === 'confirmModal') state.confirmHandler = null;
    });

    // 复制片段弹窗
    const copySnippetBtn = $('#btnCopySnippet');
    if (copySnippetBtn) {
      copySnippetBtn.addEventListener('click', () => {
        const content = $('#snippetContent').textContent || '';
        copyText(content, 'JSON 片段已复制');
      });
    }
  }

  /* =========================================================
     初始化
     ========================================================= */
  async function init() {
    bindEvents();
    renderStatus();
    renderSources();
    renderSamples();
    renderTokens();
    const resultEl = $('#queryResult');
    if (resultEl) resultEl.innerHTML = QUERY_PLACEHOLDER_HTML;

    try {
      const auth = await api('/api/auth/status', { skipAuthRedirect: true });
      state.auth.status = auth || {};
      state.auth.setupRequired = !!auth.setupRequired;
      state.auth.authenticated = !!auth.authenticated;

      if (!state.auth.authenticated) {
        showAuth(state.auth.setupRequired ? 'setup' : 'login');
        return;
      }

      hideAuth();
      await loadInitialData();
    } catch (e) {
      showAuth('login', '无法获取登录状态：' + (e && e.message ? e.message : '请确认 DB MCP Hub 正在运行'));
    }
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
})();
