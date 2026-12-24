/* 传输画布：机器卡片、自由连线与多机路径分发 */
(function () {
  'use strict';

  var STORE_KEY = 'fb.canvas.v1';
  var TPL_KEY = 'fb.canvas.templates.v1';
  var SCHED_KEY = 'fb.canvas.schedules.v1';
  var TERMINAL = { done: true, error: true, canceled: true };

  function L(zh, en) {
    return (window.I18N && window.I18N.lang === 'en') ? en : zh;
  }

  function api(url, options) {
    var opts = Object.assign({ headers: { 'Content-Type': 'application/json' } }, options || {});
    return fetch(url, opts).then(function (res) {
      return res.text().then(function (txt) {
        var data = null;
        try { data = txt ? JSON.parse(txt) : null; } catch (e) { /* ignore */ }
        if (!res.ok) {
          var err = new Error((data && data.error) || ('HTTP ' + res.status));
          err.status = res.status;
          err.data = data;
          throw err;
        }
        return data;
      });
    });
  }

  function el(tag, cls, txt) {
    var n = document.createElement(tag);
    if (cls) n.className = cls;
    if (txt !== undefined && txt !== null) n.textContent = txt;
    return n;
  }

  function basename(p) {
    p = String(p || '');
    var arr = p.split('/').filter(Boolean);
    return arr.length ? arr[arr.length - 1] : '/';
  }

  function fmtBytes(n) {
    if (n === null || n === undefined || isNaN(n)) return '—';
    n = Number(n);
    if (n < 1024) return n + ' B';
    var units = ['KB', 'MB', 'GB', 'TB'];
    var i = -1;
    do { n /= 1024; i++; } while (n >= 1024 && i < units.length - 1);
    return n.toFixed(n >= 10 ? 1 : 2) + ' ' + units[i];
  }

  function fmtSpeed(n) {
    if (!n) return '0 B/s';
    return fmtBytes(n) + '/s';
  }

  var S = {
    active: false,
    cards: [],
    edges: [],
    sourceId: null,
    mode: 'endpoint',
    view: { x: 70, y: 50, scale: 1 },
    jobs: [],
    templates: [],
    schedules: [],
    linkFrom: null,
    pan: null,
    drag: null,
    dragEdge: null,
    seq: 1,
    modal: null,
    pollTimer: null,
  };

  var dom = {};

  function uid(prefix) {
    S.seq += 1;
    return prefix + Date.now().toString(36) + S.seq.toString(36);
  }

  function cardById(id) {
    for (var i = 0; i < S.cards.length; i++) if (S.cards[i].id === id) return S.cards[i];
    return null;
  }

  function edgeById(id) {
    for (var i = 0; i < S.edges.length; i++) if (S.edges[i].id === id) return S.edges[i];
    return null;
  }

  function bridgeSessions() {
    try {
      if (typeof window.FBCanvasSessions === 'function') return window.FBCanvasSessions() || [];
    } catch (e) { /* ignore */ }
    return [];
  }

  function newCard(sess, opts) {
    opts = opts || {};
    var x = opts.x;
    var y = opts.y;
    if (x === undefined) {
      var n = S.cards.length;
      x = 80 + (n % 4) * 290;
      y = 70 + Math.floor(n / 4) * 220;
    }
    return {
      id: uid('c'),
      name: opts.name || sess.label || (sess.user + '@' + sess.host + ':' + sess.port),
      sid: sess.sid || '',
      host: sess.host || '',
      port: sess.port || 22,
      user: sess.user || '',
      home: sess.home || '/',
      dir: sess.dir || sess.path || sess.home || '/',
      dstDir: opts.dstDir || sess.home || '/',
      paths: [],
      group: '',
      receive: false,
      isTarget: false,
      connected: !!sess.sid,
      sessionSource: opts.sessionSource || (sess.sid ? 'pane' : 'saved'),
      x: x,
      y: y,
    };
  }

  function loadState() {
    try {
      var raw = localStorage.getItem(STORE_KEY);
      if (!raw) return;
      var data = JSON.parse(raw);
      S.cards = (data.cards || []).map(function (c) {
        var isCanvas = c.sessionSource === 'canvas';
        return Object.assign({
          id: uid('c'), name: '', sid: '', host: '', port: 22, user: '', home: '/', dir: '/', dstDir: '/',
          paths: [], group: '', receive: false, isTarget: false, connected: false, sessionSource: 'saved', x: 80, y: 70,
        }, c, { sid: isCanvas ? (c.sid || '') : '', connected: false, sessionSource: isCanvas ? 'canvas' : 'saved' });
      });
      S.edges = (data.edges || []).filter(function (e) { return e && e.from && e.to; });
      S.sourceId = data.sourceId || null;
      S.mode = data.mode || 'endpoint';
      if (data.view && typeof data.view.scale === 'number') S.view = data.view;
    } catch (e) { /* ignore */ }
    try { S.templates = JSON.parse(localStorage.getItem(TPL_KEY) || '[]') || []; } catch (e) { S.templates = []; }
    try { S.schedules = JSON.parse(localStorage.getItem(SCHED_KEY) || '[]') || []; } catch (e) { S.schedules = []; }
  }

  function saveTemplates() {
    try { localStorage.setItem(TPL_KEY, JSON.stringify(S.templates)); } catch (e) { /* ignore */ }
  }

  function saveSchedules() {
    try { localStorage.setItem(SCHED_KEY, JSON.stringify(S.schedules)); } catch (e) { /* ignore */ }
  }

  function persist() {
    try {
      var data = {
        cards: S.cards.map(function (c) {
          return {
            id: c.id, name: c.name, host: c.host, port: c.port, user: c.user, home: c.home,
            dir: c.dir, dstDir: c.dstDir, paths: c.paths, group: c.group || '', receive: !!c.receive, isTarget: !!c.isTarget, x: c.x, y: c.y,
            sid: c.sessionSource === 'canvas' ? (c.sid || '') : '', sessionSource: c.sessionSource === 'canvas' ? 'canvas' : 'saved',
          };
        }),
        edges: S.edges,
        sourceId: S.sourceId,
        mode: S.mode,
        view: S.view,
      };
      localStorage.setItem(STORE_KEY, JSON.stringify(data));
    } catch (e) { /* ignore */ }
  }

  // ---------- 会话联动 ----------
  function refreshLinks() {
    var list = bridgeSessions();
    S.cards.forEach(function (c) {
      if (c.sessionSource !== 'saved' && c.sid) {
        if (c.connected) return;
        var hit = list.filter(function (s) { return s.sid === c.sid; })[0] || null;
        if (hit) {
          c.connected = true;
          if (!c.home || c.home === '/') c.home = hit.home || '/';
          if (!c.dir || c.dir === '/') c.dir = hit.path || c.home || '/';
          if (!c.dstDir || c.dstDir === '/') c.dstDir = c.home || '/';
        }
        return;
      }
      var found = list.filter(function (s) { return s.sid === c.sid; })[0] || null;
      if (!found) {
        found = list.filter(function (s) {
          return s.user === c.user && s.host === c.host && Number(s.port) === Number(c.port);
        })[0] || null;
      }
      if (found) {
        c.sid = found.sid;
        c.connected = true;
        c.sessionSource = 'pane';
        if (!c.home || c.home === '/') c.home = found.home || '/';
        if (!c.dir || c.dir === '/') c.dir = found.path || c.home || '/';
        if (!c.dstDir || c.dstDir === '/') c.dstDir = c.home || '/';
      } else {
        c.sid = '';
        c.connected = false;
      }
    });
  }

  // 刷新后探测仍存在于服务端的画布会话，避免重复输入凭据重连
  function probeSavedSessions() {
    S.cards.forEach(function (c) {
      if (c.connected || !c.sid || c.sessionSource === 'saved') return;
      api('/api/list?sid=' + encodeURIComponent(c.sid) + '&path=' + encodeURIComponent(c.dir || c.home || '/')).then(function () {
        c.connected = true;
        persist();
        if (S.active) renderAll();
      }).catch(function () {
        c.sid = '';
        c.connected = false;
        persist();
        if (S.active) renderAll();
      });
    });
  }

  // ---------- 图与路径 ----------
  function edgesOfEnabled() {
    return S.edges.filter(function (e) { return e.enabled !== false; });
  }

  function hasPath(from, to) {
    if (from === to) return true;
    var seen = {};
    var stack = [from];
    var adj = {};
    edgesOfEnabled().forEach(function (e) { (adj[e.from] = adj[e.from] || []).push(e.to); });
    while (stack.length) {
      var cur = stack.pop();
      if (cur === to) return true;
      if (seen[cur]) continue;
      seen[cur] = true;
      (adj[cur] || []).forEach(function (n) { if (!seen[n]) stack.push(n); });
    }
    return false;
  }

  function addEdge(from, to) {
    if (!from || !to || from === to) return;
    if (!cardById(from) || !cardById(to)) return;
    if (S.edges.some(function (e) { return e.from === from && e.to === to; })) {
      setHint(L('这两台机器之间已经有连线', 'These machines are already connected'));
      return;
    }
    if (hasPath(to, from)) {
      setHint(L('不能建立循环连接，请检查现有连线方向', 'Circular connection is not allowed'));
      return;
    }
    S.edges.push({ id: uid('e'), from: from, to: to, enabled: true });
    S.linkFrom = null;
    persist();
    renderAll();
    setHint(L('已建立连线；点击连线可停用/启用，右键可删除', 'Connected; click a link to toggle, right-click to delete'));
  }

  function findPaths(start, target) {
    var res = [];
    var adj = {};
    edgesOfEnabled().forEach(function (e) { (adj[e.from] = adj[e.from] || []).push(e.to); });
    function dfs(cur, path) {
      if (res.length >= 24) return;
      if (cur === target) {
        if (path.length > 1) res.push(path.slice());
        return;
      }
      if (path.length >= 8) return;
      var nexts = adj[cur] || [];
      for (var i = 0; i < nexts.length; i++) {
        var nx = nexts[i];
        if (path.indexOf(nx) >= 0) continue;
        path.push(nx);
        dfs(nx, path);
        path.pop();
      }
    }
    dfs(start, [start]);
    return res;
  }

  function computePlan() {
    var src = cardById(S.sourceId);
    var errors = [];
    var jobs = [];
    var transit = {};
    var allNodesOnRoutes = {};
    var routesAll = [];
    if (!src) {
      return { error: L('请先把一台机器设为起点', 'Set a machine as the source first'), errors: [], jobs: [], transit: [], routes: [] };
    }
    if (!src.connected || !src.sid) errors.push(L('起点机器尚未连接：', 'Source is not connected: ') + src.name);
    if (!src.paths.length) errors.push(L('起点机器还没有选择要传输的文件或目录', 'No files or directories selected on the source'));
    var targets = S.cards.filter(function (c) { return c.isTarget && c.id !== src.id; });
    if (!targets.length) errors.push(L('请至少把一台机器设为终点', 'Mark at least one machine as destination'));
    if (!edgesOfEnabled().length && targets.length) errors.push(L('还没有可用连线，请先从卡片右侧端口拖线连接', 'No enabled connections; drag from a card port to connect'));

    var recipients = {};
    targets.forEach(function (t) {
      var paths = findPaths(src.id, t.id);
      if (!paths.length) {
        errors.push(L('起点到终点没有可达路径：', 'No route from source to destination: ') + t.name);
        return;
      }
      paths.forEach(function (path) {
        if (routesAll.length < 40) routesAll.push(path);
        var chosen = [];
        if (S.mode === 'endpoint') {
          chosen = [path[path.length - 1]];
        } else if (S.mode === 'all') {
          chosen = path.slice(1);
        } else {
          path.slice(1).forEach(function (id, idx) {
            var isLast = idx === path.length - 2;
            var c = cardById(id);
            if (isLast || (c && c.receive)) chosen.push(id);
          });
        }
        chosen.forEach(function (id) {
          if (!recipients[id]) recipients[id] = { cardId: id, routes: [] };
          if (!recipients[id].routes.some(function (r) { return r.join('>') === path.join('>'); })) recipients[id].routes.push(path);
        });
        path.forEach(function (id) {
          if (id === src.id) return;
          allNodesOnRoutes[id] = true;
          if (!recipients[id]) transit[id] = true;
        });
      });
    });
    Object.keys(recipients).forEach(function (id) {
      var card = cardById(id);
      var reasons = [];
      if (!card) reasons.push(L('机器已被删除', 'Machine removed'));
      else {
        if (!card.connected || !card.sid) reasons.push(L('未连接', 'Not connected'));
        if (!card.dstDir) reasons.push(L('未设置目标目录', 'No target directory'));
      }
      jobs.push({
        cardId: id,
        name: card ? card.name : id,
        dstDir: card ? (card.dstDir || card.home || '/') : '/',
        routes: recipients[id].routes,
        role: 'recv',
        ok: reasons.length === 0,
        reason: reasons.join('；'),
      });
    });
    Object.keys(transit).forEach(function (id) {
      if (recipients[id]) return;
      transit[id] = true;
    });
    jobs.sort(function (a, b) { return a.name.localeCompare(b.name); });
    return {
      src: src,
      errors: errors,
      jobs: jobs,
      transit: Object.keys(transit).filter(function (id) { return allNodesOnRoutes[id]; }).map(function (id) { return cardById(id); }).filter(Boolean),
      routes: routesAll,
    };
  }

  // ---------- 渲染：外壳 ----------
  function buildShell() {
    var root = el('section', 'hidden');
    root.id = 'canvasMode';
    root.setAttribute('data-no-i18n', '1');
    document.body.insertBefore(root, document.querySelector('.transfer-actions'));

    var bar = el('div', 'cv-toolbar');
    dom.importBtn = el('button', 'btn small');
    dom.connectBtn = el('button', 'btn small');
    dom.modeLabel = el('label', 'cv-label');
    dom.modeSpan = el('span');
    dom.modeSelect = el('select');
    [['endpoint', '仅终点接收', 'Only destinations'], ['all', '沿途全部接收', 'All along route'], ['selected', '指定接收点', 'Selected recipients']].forEach(function (x) {
      var o = el('option'); o.value = x[0]; o.textContent = L(x[1], x[2]); dom.modeSelect.appendChild(o);
    });
    dom.modeLabel.append(dom.modeSpan, dom.modeSelect);
    dom.sourceInfo = el('span', 'cv-source');
    dom.planBtn = el('button', 'btn small primary');
    dom.templatesBtn = el('button', 'btn small');
    dom.groupsBtn = el('button', 'btn small');
    dom.compareBtn = el('button', 'btn small');
    dom.aiBtn = el('button', 'btn small');
    dom.clearBtn = el('button', 'btn small');
    dom.resetViewBtn = el('button', 'btn small');
    dom.barSpacer = el('span', 'cv-spacer');
    dom.hintBtn = el('span', 'muted');
    dom.hintBtn.style.fontSize = '11px';
    bar.append(dom.importBtn, dom.connectBtn, dom.modeLabel, dom.sourceInfo, dom.barSpacer, dom.hintBtn, dom.planBtn, dom.templatesBtn, dom.groupsBtn, dom.compareBtn, dom.aiBtn, dom.clearBtn, dom.resetViewBtn);

    var viewport = el('div', 'cv-viewport');
    viewport.id = 'cvViewport';
    var world = el('div', 'cv-world');
    world.id = 'cvWorld';
    var svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
    svg.id = 'cvEdges';
    svg.innerHTML =
      '<defs>' +
      '<marker id="cvArrowG" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="8" markerHeight="8" markerUnits="userSpaceOnUse" orient="auto"><path d="M1 1 L7 4 L1 7 Z" fill="#94a3b8"/></marker>' +
      '<marker id="cvArrowB" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="8" markerHeight="8" markerUnits="userSpaceOnUse" orient="auto"><path d="M1 1 L7 4 L1 7 Z" fill="#3b82f6"/></marker>' +
      '<marker id="cvArrowA" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="8" markerHeight="8" markerUnits="userSpaceOnUse" orient="auto"><path d="M1 1 L7 4 L1 7 Z" fill="#0ea5e9"/></marker>' +
      '<marker id="cvArrowD" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="8" markerHeight="8" markerUnits="userSpaceOnUse" orient="auto"><path d="M1 1 L7 4 L1 7 Z" fill="#10b981"/></marker>' +
      '<marker id="cvArrowE" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="8" markerHeight="8" markerUnits="userSpaceOnUse" orient="auto"><path d="M1 1 L7 4 L1 7 Z" fill="#ef4444"/></marker>' +
      '<marker id="cvArrowI" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="8" markerHeight="8" markerUnits="userSpaceOnUse" orient="auto"><path d="M1 1 L7 4 L1 7 Z" fill="#6366f1"/></marker>' +
      '</defs>';
    var cardsLayer = el('div');
    cardsLayer.id = 'cvCards';
    cardsLayer.style.position = 'absolute';
    cardsLayer.style.left = '0';
    cardsLayer.style.top = '0';
    world.append(svg, cardsLayer);
    viewport.appendChild(world);

    dom.emptyTip = el('div', 'cv-empty-tip');
    viewport.appendChild(dom.emptyTip);
    dom.hint = el('div', 'cv-hint');
    viewport.appendChild(dom.hint);
    dom.jobsPanel = el('div', 'cv-jobs');
    viewport.appendChild(dom.jobsPanel);

    var zoom = el('div', 'cv-zoom');
    var zOut = el('button'); zOut.type = 'button'; zOut.textContent = '−';
    var zLabel = el('span'); zLabel.id = 'cvZoomLabel';
    var zIn = el('button'); zIn.type = 'button'; zIn.textContent = '+';
    var zReset = el('button'); zReset.type = 'button'; zReset.textContent = '⌂'; zReset.title = L('复位视图', 'Reset view');
    zoom.append(zOut, zLabel, zIn, zReset);
    viewport.appendChild(zoom);
    dom.zLabel = zLabel;

    var modalHost = el('div');
    modalHost.id = 'cvModalHost';
    root.append(bar, viewport, modalHost);

    dom.root = root; dom.bar = bar; dom.viewport = viewport; dom.world = world; dom.svg = svg;
    dom.cardsLayer = cardsLayer; dom.modalHost = modalHost; dom.zoom = zoom;

    dom.importBtn.addEventListener('click', openImportModal);
    dom.connectBtn.addEventListener('click', function () { openConnectModal(null); });
    dom.modeSelect.addEventListener('change', function () {
      S.mode = dom.modeSelect.value;
      persist(); updateHint(); updateSourceInfo();
    });
    dom.planBtn.addEventListener('click', openPlanModal);
    dom.templatesBtn.addEventListener('click', openTemplatesModal);
    dom.groupsBtn.addEventListener('click', openGroupsModal);
    dom.compareBtn.addEventListener('click', openCompareModal);
    dom.aiBtn.addEventListener('click', openAIModal);
    dom.clearBtn.addEventListener('click', clearLinks);
    dom.resetViewBtn.addEventListener('click', resetView);
    zOut.addEventListener('click', function () { zoomBy(1 / 1.15); });
    zIn.addEventListener('click', function () { zoomBy(1.15); });
    zReset.addEventListener('click', resetView);

    viewport.addEventListener('pointerdown', onViewportPointerDown);
    viewport.addEventListener('wheel', onViewportWheel, { passive: false });
    document.addEventListener('keydown', function (ev) {
      if (ev.key === 'Escape' && S.active) {
        if (S.linkFrom) { S.linkFrom = null; renderAll(); setHint(''); }
        else closeModal();
      }
    });
  }

  async function clearLinks() {
    if (!S.edges.length) return;
    var clearMsg = L('确定清空画布上的全部连线吗？（不影响机器卡片）', 'Clear all connections on the canvas? Machines remain.');
    var clearOk = window.FBUI ? await FBUI.confirm(clearMsg) : window.confirm(clearMsg);
    if (!clearOk) return;
    S.edges = [];
    S.linkFrom = null;
    persist();
    renderAll();
  }

  function setHint(text) {
    if (!dom.hint) return;
    dom.hint.textContent = text || defaultHint();
  }

  function defaultHint() {
    if (S.linkFrom) return L('点击另一台机器建立连线（Esc 取消）', 'Click another machine to connect (Esc to cancel)');
    return L('拖动卡片右下端口到另一台机器建立连线；点击连线可停用，右键删除；滚轮缩放画布', 'Drag the right port onto another machine to connect; click a link to toggle, right-click to delete; wheel to zoom');
  }

  function updateHint() { setHint(S.linkFrom ? '' : defaultHint()); }

  function updateSourceInfo() {
    var src = cardById(S.sourceId);
    dom.sourceInfo.replaceChildren();
    if (!src) {
      dom.sourceInfo.textContent = L('未选择起点', 'No source selected');
      return;
    }
    dom.sourceInfo.append(document.createTextNode(L('起点：', 'Source: ')));
    var b = el('b', null, src.name);
    dom.sourceInfo.appendChild(b);
  }

  function updateToolbarText() {
    dom.importBtn.textContent = L('导入已连接', 'Import Connected');
    dom.connectBtn.textContent = L('新建机器', 'New Machine');
    dom.modeSpan.textContent = L('接收模式', 'Recipients');
    var opts = dom.modeSelect.options;
    if (opts[0]) opts[0].textContent = L('仅终点接收', 'Only destinations');
    if (opts[1]) opts[1].textContent = L('沿途全部接收', 'All along route');
    if (opts[2]) opts[2].textContent = L('指定接收点', 'Selected recipients');
    dom.planBtn.textContent = L('生成传输计划', 'Transfer Plan');
    dom.templatesBtn.textContent = L('模板与定时', 'Templates & Schedules');
    dom.groupsBtn.textContent = L('分组', 'Groups');
    dom.compareBtn.textContent = L('一致性对比', 'Consistency');
    dom.aiBtn.textContent = L('AI 编排', 'AI Plan');
    dom.clearBtn.textContent = L('清空连线', 'Clear Links');
    dom.resetViewBtn.textContent = L('复位视图', 'Reset View');
    dom.hintBtn.textContent = L('拖端口连线 · 点卡片选起点/终点', 'Drag port to link · pick source/target');
    dom.modeSelect.value = S.mode;
    updateSourceInfo();
    setHint(S.linkFrom ? defaultHint() : '');
    updateEmptyTip();
    var topBtn = document.getElementById('btnCanvas');
    if (topBtn) topBtn.classList.toggle('primary', S.active);
  }

  function updateEmptyTip() {
    if (!dom.emptyTip) return;
    if (S.cards.length) {
      dom.emptyTip.classList.add('hidden');
      dom.emptyTip.replaceChildren();
      return;
    }
    dom.emptyTip.classList.remove('hidden');
    var b = el('b', null, L('传输画布', 'Transfer Canvas'));
    dom.emptyTip.append(b, document.createTextNode(L('点击「导入已连接」把已有会话变成机器卡片，或「新建机器」连接一台新机器', 'Click Import Connected to turn existing sessions into cards, or New Machine to connect a host')));
  }

  // ---------- 视图变换 ----------
  function applyView() {
    if (!dom.world) return;
    dom.world.style.transform = 'translate(' + S.view.x + 'px,' + S.view.y + 'px) scale(' + S.view.scale + ')';
    if (dom.zLabel) dom.zLabel.textContent = Math.round(S.view.scale * 100) + '%';
  }

  function resetView() {
    S.view = { x: 70, y: 50, scale: 1 };
    applyView();
    persist();
  }

  function zoomBy(factor) {
    var rect = dom.viewport.getBoundingClientRect();
    zoomAt(rect.left + rect.width / 2, rect.top + rect.height / 2, factor);
  }

  function zoomAt(cx, cy, factor) {
    var rect = dom.viewport.getBoundingClientRect();
    var old = S.view.scale;
    var next = Math.max(0.35, Math.min(1.9, old * factor));
    if (next === old) return;
    var mx = cx - rect.left;
    var my = cy - rect.top;
    S.view.x = mx - (mx - S.view.x) * (next / old);
    S.view.y = my - (my - S.view.y) * (next / old);
    S.view.scale = next;
    applyView();
    persist();
  }

  function onViewportWheel(ev) {
    if (!S.active) return;
    ev.preventDefault();
    zoomAt(ev.clientX, ev.clientY, Math.exp(-ev.deltaY * 0.0012));
  }

  function evToWorld(ev) {
    var rect = dom.viewport.getBoundingClientRect();
    return {
      x: (ev.clientX - rect.left - S.view.x) / S.view.scale,
      y: (ev.clientY - rect.top - S.view.y) / S.view.scale,
    };
  }

  function onViewportPointerDown(ev) {
    if (ev.button !== 0 && ev.button !== 1) return;
    if (ev.target.closest && ev.target.closest('.cv-card, .cv-modal, .cv-jobs, .cv-zoom')) return;
    if (ev.button === 1) ev.preventDefault();
    var startX = ev.clientX, startY = ev.clientY;
    var vx = S.view.x, vy = S.view.y;
    dom.viewport.classList.add('cv-panning');
    function move(e) {
      S.view.x = vx + (e.clientX - startX);
      S.view.y = vy + (e.clientY - startY);
      applyView();
    }
    function up() {
      dom.viewport.classList.remove('cv-panning');
      window.removeEventListener('pointermove', move);
      window.removeEventListener('pointerup', up);
      persist();
    }
    window.addEventListener('pointermove', move);
    window.addEventListener('pointerup', up);
  }

  // ---------- 卡片渲染 ----------
  function renderAll() {
    if (!dom.root) return;
    updateToolbarText();
    renderCards();
    applyView();
    redrawEdges();
    applyCardJobs();
    renderJobsPanel();
  }

  function renderCards() {
    var layer = dom.cardsLayer;
    layer.replaceChildren();
    S.cards.forEach(function (c) {
      layer.appendChild(createCardEl(c));
    });
    updateEmptyTip();
    updateSourceInfo();
  }

  function createCardEl(c) {
    var card = el('div', 'cv-card');
    card.dataset.id = c.id;
    card.style.left = c.x + 'px';
    card.style.top = c.y + 'px';
    if (c.connected) card.classList.add('cv-online');
    if (c.group) {
      card.classList.add('cv-has-group');
      card.style.setProperty('--cv-group', groupColor(c.group));
    }
    if (c.id === S.sourceId) card.classList.add('cv-source');
    if (c.isTarget) card.classList.add('cv-target');
    if (c.receive) card.classList.add('cv-receiver');
    if (S.linkFrom && S.linkFrom !== c.id) card.classList.add('cv-link-target');

    var head = el('div', 'cv-head');
    var dot = el('span', 'cv-dot');
    var title = el('span', 'cv-title', c.name);
    head.append(dot, title);
    if (c.group) {
      var gb = el('span', 'cv-group-badge', c.group);
      gb.title = L('机器分组：', 'Group: ') + c.group;
      head.appendChild(gb);
    }
    if (c.id === S.sourceId) head.appendChild(el('span', 'cv-role-badge', L('起点', 'Source')));
    if (c.isTarget && c.id !== S.sourceId) head.appendChild(el('span', 'cv-role-badge tgt', L('终点', 'Target')));
    card.appendChild(head);

    var body = el('div', 'cv-body');
    var addr = el('div', 'cv-addr', (c.user || '—') + '@' + (c.host || '—') + ':' + (c.port || 22) + (c.sessionSource === 'canvas' ? ' · ' + L('画布会话', 'Canvas session') : ''));
    var rowStatus = el('div', 'cv-row');
    var pill = el('span', 'cv-pill' + (c.connected ? ' ok' : ' warn'), c.connected ? L('已连接', 'Connected') : L('未连接', 'Disconnected'));
    rowStatus.append(pill);
    if (c.receive) rowStatus.appendChild(el('span', 'cv-pill ok', L('接收点', 'Receiver')));
    var rowDir = el('div', 'cv-row');
    rowDir.append(el('span', 'k', L('当前', 'Dir')), el('span', 'v', c.dir || c.home || '/'));
    rowDir.title = c.dir || c.home || '/';
    var rowDst = el('div', 'cv-row');
    rowDst.append(el('span', 'k', L('目标', 'To')), el('span', 'v', c.dstDir || '/'));
    rowDst.title = c.dstDir || '/';
    var rowFiles = el('div', 'cv-row');
    rowFiles.append(el('span', 'k', L('文件', 'Files')), el('span', 'v', c.paths.length ? (c.paths.length + ' ' + L('项', 'item(s)') + ' · ' + c.paths.slice(0, 1).map(basename).join(', ') + (c.paths.length > 1 ? ' …' : '')) : L('未选择', 'None')));
    rowFiles.title = c.paths.join('\n');
    body.append(addr, rowStatus, rowDir, rowDst, rowFiles);

    var jobLine = el('div', 'cv-jobline'); jobLine.dataset.jobline = '1';
    var prog = el('div', 'cv-progress'); var bar = el('i'); prog.appendChild(bar); prog.dataset.jobprog = '1'; prog.style.display = 'none';
    card.append(body, prog, jobLine);

    var actions = el('div', 'cv-actions');
    var btnSrc = el('button', 'cv-chip' + (c.id === S.sourceId ? ' on' : ''), L('起点', 'Source')); btnSrc.type = 'button';
    btnSrc.onclick = function (ev) {
      ev.stopPropagation();
      S.sourceId = (S.sourceId === c.id) ? null : c.id;
      if (S.sourceId === c.id) c.isTarget = false;
      persist(); renderAll();
    };
    var btnTgt = el('button', 'cv-chip' + (c.isTarget ? ' on' : ''), L('终点', 'Target')); btnTgt.type = 'button';
    btnTgt.onclick = function (ev) {
      ev.stopPropagation();
      if (c.id === S.sourceId) { setHint(L('起点不能同时设为终点', 'Source cannot be a destination')); return; }
      c.isTarget = !c.isTarget;
      persist(); renderAll();
    };
    var btnRecv = el('button', 'cv-chip recv' + (c.receive ? ' on' : ''), L('接收', 'Receive')); btnRecv.type = 'button';
    btnRecv.title = L('「指定接收点」模式下，路径上开启接收的中间机器也会保存文件', 'In Selected Recipients mode, intermediate machines marked Receive also save files');
    btnRecv.onclick = function (ev) {
      ev.stopPropagation();
      c.receive = !c.receive;
      persist(); renderAll();
    };
    var btnFiles = el('button', 'cv-chip', L('选文件', 'Files')); btnFiles.type = 'button';
    btnFiles.disabled = !c.connected;
    btnFiles.onclick = function (ev) { ev.stopPropagation(); openFileModal(c); };
    var btnDst = el('button', 'cv-chip', L('目标目录', 'Target Dir')); btnDst.type = 'button';
    btnDst.onclick = function (ev) { ev.stopPropagation(); openDstModal(c); };
    var btnGroup = el('button', 'cv-chip', c.group ? L('分组·', 'Group·') + c.group : L('分组', 'Group')); btnGroup.type = 'button';
    btnGroup.onclick = function (ev) { ev.stopPropagation(); openGroupEditModal(c); };
    var btnLink = el('button', 'cv-chip', S.linkFrom === c.id ? L('取消连线', 'Cancel') : L('连线', 'Link')); btnLink.type = 'button';
    btnLink.onclick = function (ev) {
      ev.stopPropagation();
      S.linkFrom = (S.linkFrom === c.id) ? null : c.id;
      renderAll();
      updateHint();
    };
    var btnReconn = el('button', 'cv-chip', c.connected ? L('断开', 'Disconnect') : L('连接', 'Connect')); btnReconn.type = 'button';
    btnReconn.onclick = function (ev) {
      ev.stopPropagation();
      if (c.connected) {
        if (c.sessionSource === 'canvas' && c.sid) {
          api('/api/disconnect', { method: 'POST', body: JSON.stringify({ id: c.sid }) }).catch(function () {});
          c.sid = ''; c.connected = false; c.sessionSource = 'saved'; persist(); renderAll();
        } else {
          setHint(L('该机器来自双栏会话，请在双栏中断开连接', 'This machine comes from a pane session; disconnect it from the pane'));
        }
      } else {
        openConnectModal(c);
      }
    };
    var btnDel = el('button', 'cv-chip danger', L('移除', 'Remove')); btnDel.type = 'button';
    btnDel.onclick = async function (ev) {
      ev.stopPropagation();
      var delMsg = L('从画布移除「', 'Remove "') + c.name + L('」吗？不会删除服务器文件。', '" from canvas? Server files are not deleted.');
      var delOk = window.FBUI ? await FBUI.confirm(delMsg) : window.confirm(delMsg);
      if (!delOk) return;
      S.cards = S.cards.filter(function (x) { return x.id !== c.id; });
      S.edges = S.edges.filter(function (e) { return e.from !== c.id && e.to !== c.id; });
      if (S.sourceId === c.id) S.sourceId = null;
      persist(); renderAll();
    };
    actions.append(btnSrc, btnTgt, btnRecv, btnFiles, btnDst, btnGroup, btnLink, btnReconn, btnDel);
    card.appendChild(actions);

    var port = el('div', 'cv-port');
    port.title = L('拖动到另一台机器建立连接', 'Drag to another machine to connect');
    port.addEventListener('pointerdown', function (ev) {
      ev.stopPropagation(); ev.preventDefault();
      startLinkDrag(ev, c.id);
    });
    card.appendChild(port);

    // 头部拖动位置
    head.addEventListener('pointerdown', function (ev) {
      if (ev.button !== 0) return;
      if (S.linkFrom) {
        ev.stopPropagation();
        addEdge(S.linkFrom, c.id);
        return;
      }
      ev.stopPropagation();
      startCardDrag(ev, c, card);
    });
    card.addEventListener('click', function (ev) {
      if (S.linkFrom && S.linkFrom !== c.id && !ev.target.closest('.cv-actions')) {
        ev.stopPropagation();
        addEdge(S.linkFrom, c.id);
      }
    });
    return card;
  }

  function startCardDrag(ev, c, cardEl) {
    var start = evToWorld(ev);
    var ox = c.x, oy = c.y;
    var moved = false;
    function move(e) {
      var p = evToWorld(e);
      var dx = p.x - start.x, dy = p.y - start.y;
      if (Math.abs(dx) + Math.abs(dy) > 2) moved = true;
      c.x = Math.max(0, Math.round(ox + dx));
      c.y = Math.max(0, Math.round(oy + dy));
      cardEl.style.left = c.x + 'px';
      cardEl.style.top = c.y + 'px';
      redrawEdges();
    }
    function up() {
      window.removeEventListener('pointermove', move);
      window.removeEventListener('pointerup', up);
      if (moved) persist();
      else if (S.linkFrom) { /* handled by click */ }
    }
    window.addEventListener('pointermove', move);
    window.addEventListener('pointerup', up);
  }

  function startLinkDrag(ev, fromId) {
    var ghost = document.createElementNS('http://www.w3.org/2000/svg', 'path');
    ghost.setAttribute('class', 'cv-edge-ghost');
    dom.svg.appendChild(ghost);
    dom.viewport.classList.add('cv-linking');
    var srcEl = dom.cardsLayer.querySelector('.cv-card[data-id="' + fromId + '"]');
    function pointFromId() {
      var c = cardById(fromId);
      var w = srcEl ? srcEl.offsetWidth : 240;
      var h = srcEl ? srcEl.offsetHeight : 160;
      return { x: c.x + w, y: c.y + h / 2 };
    }
    var a = pointFromId();
    function move(e) {
      var p = evToWorld(e);
      var dx = Math.max(40, Math.abs(p.x - a.x) * 0.5);
      ghost.setAttribute('d', 'M' + a.x + ' ' + a.y + ' C' + (a.x + dx) + ' ' + a.y + ' ' + (p.x - dx) + ' ' + p.y + ' ' + p.x + ' ' + p.y);
    }
    function up(e) {
      window.removeEventListener('pointermove', move);
      window.removeEventListener('pointerup', up);
      dom.viewport.classList.remove('cv-linking');
      ghost.remove();
      var under = document.elementFromPoint(e.clientX, e.clientY);
      var targetEl = under && under.closest ? under.closest('.cv-card') : null;
      if (targetEl && targetEl.dataset.id) addEdge(fromId, targetEl.dataset.id);
    }
    window.addEventListener('pointermove', move);
    window.addEventListener('pointerup', up);
  }

  // ---------- 连线渲染 ----------
  function edgeStatus(from, to) {
    var rank = { running: 4, error: 3, queued: 3, done: 1 };
    var best = '';
    var bestRank = 0;
    S.jobs.forEach(function (j) {
      if (!j.routes || !j.routes.length) return;
      var uses = false;
      for (var r = 0; r < j.routes.length && !uses; r++) {
        var p = j.routes[r];
        for (var i = 0; i < p.length - 1; i++) {
          if (p[i] === from && p[i + 1] === to) { uses = true; break; }
        }
      }
      if (!uses) return;
      var st = j.status;
      var key = (st === 'running' || st === 'scanning' || st === 'paused') ? 'running' : (st === 'queued' ? 'queued' : (st === 'done' ? 'done' : 'error'));
      var rk = rank[key] || 0;
      if (rk >= bestRank) { bestRank = rk; best = key; }
    });
    return best;
  }

  function cardBox(id) {
    var card = cardById(id);
    var node = dom.cardsLayer ? dom.cardsLayer.querySelector('.cv-card[data-id="' + id + '"]') : null;
    if (!card) return null;
    return { x: card.x, y: card.y, w: node ? node.offsetWidth : 240, h: node ? node.offsetHeight : 160 };
  }

  function roundEdgePath(a, b) {
    var ax = a.x + a.w, ay = a.y + a.h / 2;
    var bx = b.x, by = b.y + b.h / 2;
    if (bx < ax - 10) {
      var lift = 80 + Math.min(100, Math.abs(by - ay) * 0.25);
      var up = ay < by ? -lift : lift;
      return { d: 'M' + ax + ' ' + ay + ' C' + (ax + 70) + ' ' + (ay + up) + ' ' + (bx - 70) + ' ' + (by + up) + ' ' + bx + ' ' + by, ax: ax, ay: ay, bx: bx, by: by };
    }
    var gap = Math.abs(bx - ax);
    var dx = gap > 24 ? gap * 0.5 : 60;
    return { d: 'M' + ax + ' ' + ay + ' C' + (ax + dx) + ' ' + ay + ' ' + (bx - dx) + ' ' + by + ' ' + bx + ' ' + by, ax: ax, ay: ay, bx: bx, by: by };
  }

  function redrawEdges() {
    if (!dom.svg) return;
    var keepDefs = dom.svg.querySelector('defs');
    dom.svg.replaceChildren();
    if (keepDefs) dom.svg.appendChild(keepDefs);
    S.edges.forEach(function (e) {
      var a = cardBox(e.from), b = cardBox(e.to);
      if (!a || !b) return;
      var geo = roundEdgePath(a, b);
      var status = edgeStatus(e.from, e.to);
      var enabled = e.enabled !== false;
      var cls = 'cv-edge';
      var marker = 'cvArrowG';
      if (enabled) {
        cls += ' on'; marker = 'cvArrowB';
        if (status === 'running') { cls += ' active'; marker = 'cvArrowA'; }
        else if (status === 'done') { cls += ' done'; marker = 'cvArrowD'; }
        else if (status === 'error') { cls += ' error'; marker = 'cvArrowE'; }
        else if (status === 'queued') { marker = 'cvArrowB'; }
      }
      var hit = document.createElementNS('http://www.w3.org/2000/svg', 'path');
      hit.setAttribute('class', 'cv-edge-hit');
      hit.setAttribute('d', geo.d);
      hit.dataset.edge = e.id;
      hit.addEventListener('click', function (ev) {
        ev.stopPropagation();
        e.enabled = e.enabled === false;
        persist(); renderAll();
        setHint(e.enabled === false ? L('连线已停用', 'Link disabled') : L('连线已启用', 'Link enabled'));
      });
      hit.addEventListener('contextmenu', function (ev) {
        ev.preventDefault(); ev.stopPropagation();
        S.edges = S.edges.filter(function (x) { return x.id !== e.id; });
        persist(); renderAll();
      });
      var path = document.createElementNS('http://www.w3.org/2000/svg', 'path');
      path.setAttribute('class', cls);
      path.setAttribute('d', geo.d);
      path.setAttribute('marker-end', 'url(#' + marker + ')');
      dom.svg.append(hit, path);
    });
    if (S.dragEdge) dom.svg.appendChild(S.dragEdge);
  }

  // ---------- 卡片任务状态 ----------
  function latestJobFor(cardId) {
    for (var i = S.jobs.length - 1; i >= 0; i--) {
      if (S.jobs[i].cardId === cardId && S.jobs[i].jobId) return S.jobs[i];
    }
    return null;
  }

  function jobVisualState(j) {
    if (!j) return '';
    if (j.status === 'done') return 'done';
    if (j.status === 'error' || j.status === 'canceled') return 'error';
    if (j.status === 'queued') return 'queued';
    return 'running';
  }

  function applyCardJobs() {
    if (!dom.cardsLayer) return;
    S.cards.forEach(function (c) {
      var node = dom.cardsLayer.querySelector('.cv-card[data-id="' + c.id + '"]');
      if (!node) return;
      node.classList.remove('cv-active', 'cv-done', 'cv-error');
      var line = node.querySelector('[data-jobline]');
      var prog = node.querySelector('[data-jobprog]');
      var bar = prog ? prog.querySelector('i') : null;
      var j = latestJobFor(c.id);
      if (!j) {
        if (line) { line.textContent = ''; line.className = 'cv-jobline'; }
        if (prog) prog.style.display = 'none';
        return;
      }
      var vs = jobVisualState(j);
      var label = jobStatusLabel(j.status);
      var pct = Math.round(j.pct || 0);
      if (vs === 'running') node.classList.add('cv-active');
      else if (vs === 'done') node.classList.add('cv-done');
      else if (vs === 'error') node.classList.add('cv-error');
      if (line) {
        line.className = 'cv-jobline' + (vs === 'done' ? ' ok' : (vs === 'error' ? ' err' : ''));
        if (vs === 'done') line.textContent = L('已完成 · ', 'Done · ') + fmtBytes(j.totalBytes || j.doneBytes || 0);
        else if (vs === 'error') line.textContent = (j.status === 'canceled' ? L('已取消', 'Cancelled') : L('失败：', 'Failed: ')) + (j.message || '');
        else if (vs === 'queued') line.textContent = L('排队等待传输', 'Queued');
        else line.textContent = label + ' · ' + pct + '%' + (j.speed ? ' · ' + fmtSpeed(j.speed) : '');
      }
      if (prog) {
        prog.style.display = vs === 'done' ? 'none' : '';
        if (bar) bar.style.width = pct + '%';
      }
    });
    // 起点卡片发送态
    var srcNode = S.cards.length && S.sourceId ? dom.cardsLayer.querySelector('.cv-card[data-id="' + S.sourceId + '"]') : null;
    if (srcNode) {
      var activeSend = S.jobs.some(function (j) { return !TERMINAL[j.status] && j.jobId; });
      srcNode.classList.toggle('cv-active', activeSend);
      if (activeSend && !srcNode.querySelector('[data-jobline]').textContent) {
        var line = srcNode.querySelector('[data-jobline]');
        if (line) line.textContent = L('正在向外分发…', 'Sending…');
      }
    }
  }

  function jobStatusLabel(st) {
    var map = {
      queued: [L('排队中', 'Queued'), 'Queued'],
      scanning: [L('扫描中', 'Scanning'), 'Scanning'],
      running: [L('传输中', 'Transferring'), 'Transferring'],
      paused: [L('已暂停', 'Paused'), 'Paused'],
      done: [L('已完成', 'Done'), 'Done'],
      canceled: [L('已取消', 'Cancelled'), 'Cancelled'],
      error: [L('失败', 'Failed'), 'Failed'],
    };
    return map[st] ? map[st][0] : st;
  }

  function renderJobsPanel() {
    if (!dom.jobsPanel) return;
    dom.jobsPanel.replaceChildren();
    if (!S.jobs.length) return;
    var head = el('div', 'cv-jobs-head');
    var running = S.jobs.filter(function (j) { return !TERMINAL[j.status]; }).length;
    head.appendChild(el('b', null, L('多机传输任务 ', 'Multi-host Jobs ') + '(' + running + '/' + S.jobs.length + ')'));
    var clear = el('button', null, L('清除已完成', 'Clear done'));
    clear.type = 'button';
    clear.onclick = function () {
      S.jobs = S.jobs.filter(function (j) { return !TERMINAL[j.status]; });
      renderJobsPanel(); applyCardJobs(); redrawEdges();
    };
    head.appendChild(clear);
    dom.jobsPanel.appendChild(head);
    S.jobs.slice().reverse().forEach(function (j) {
      var row = el('div', 'cv-job ' + jobVisualState(j));
      var top = el('div', 'cv-job-top');
      top.appendChild(el('span', 'name', j.cardName || basename(j.dstDir || '')));
      top.appendChild(el('span', 'st', jobStatusLabel(j.status) + (j.status === 'running' || j.status === 'paused' ? ' ' + Math.round(j.pct || 0) + '%' : '')));
      if (j.status === 'done' && j.jobId && !j.undone) {
        var undoBtn = el('button', null, L('撤销', 'Undo'));
        undoBtn.type = 'button';
        undoBtn.style.cssText = 'border:0;background:transparent;color:var(--primary);cursor:pointer;font-size:11px;padding:0 3px';
        undoBtn.onclick = function () { openUndoModal(j); };
        top.appendChild(undoBtn);
      }
      if (!TERMINAL[j.status] && j.jobId) {
        var cancel = el('button', null, L('取消', 'Cancel'));
        cancel.type = 'button';
        cancel.style.border = '0'; cancel.style.background = 'transparent'; cancel.style.color = 'var(--danger)'; cancel.style.cursor = 'pointer'; cancel.style.fontSize = '11px';
        cancel.onclick = function () {
          api('/api/transfer/cancel', { method: 'POST', body: JSON.stringify({ jobId: j.jobId }) })
            .then(function () { j.status = 'canceled'; updateJobUi(); })
            .catch(function (e) { j.message = e.message; updateJobUi(); });
        };
        top.appendChild(cancel);
      }
      row.appendChild(top);
      var barWrap = el('div', 'bar'); var bar = el('i'); bar.style.width = Math.round(j.pct || 0) + '%'; barWrap.appendChild(bar);
      row.appendChild(barWrap);
      var msg = j.message || ((j.dstDir || '') + (j.status === 'running' && j.speed ? ' · ' + fmtSpeed(j.speed) : ''));
      if (msg) row.appendChild(el('div', 'muted', msg));
      dom.jobsPanel.appendChild(row);
    });
  }

  function updateJobUi() {
    applyCardJobs();
    redrawEdges();
    renderJobsPanel();
  }

  // ---------- 执行与轮询 ----------
  function executePlan(selected, flags) {
    var plan = computePlan();
    var src = plan.src;
    if (!src || !src.sid) { setHint(L('起点未连接，无法执行', 'Source is not connected')); return; }
    flags = flags || {};
    var submitted = 0;
    var chain = Promise.resolve();
    selected.forEach(function (job) {
      chain = chain.then(function () {
        var body = {
          srcSid: src.sid,
          dstSid: (cardById(job.cardId) || {}).sid,
          paths: src.paths.slice(),
          dstDir: job.dstDir,
          conflict: 'overwrite',
          concurrency: 4,
          resume: true,
          incremental: !!flags.incremental,
          verify: !!flags.verify,
        };
        return api('/api/transfer', { method: 'POST', body: JSON.stringify(body) }).then(function (data) {
          S.jobs.push({
            jobId: data.jobId,
            cardId: job.cardId,
            cardName: job.name,
            dstDir: job.dstDir,
            routes: job.routes,
            status: 'queued',
            pct: 0,
            speed: 0,
            doneBytes: 0,
            totalBytes: 0,
            message: '',
          });
          submitted += 1;
        }).catch(function (e) {
          S.jobs.push({
            jobId: '',
            cardId: job.cardId,
            cardName: job.name,
            dstDir: job.dstDir,
            routes: job.routes,
            status: 'error',
            pct: 0,
            speed: 0,
            message: e.message || L('提交失败', 'Submit failed'),
          });
        });
      });
    });
    chain.then(function () {
      renderAll();
      if (submitted > 0) {
        updateJobUi();
        ensurePoll();
        setHint(L('已提交 ' + submitted + ' 个接收端任务；穿过中间节点的连接会按当前策略转发', 'Submitted ' + submitted + ' recipient job(s)'));
      } else {
        updateJobUi();
      }
      persist();
    });
  }

  function ensurePoll() {
    if (S.pollTimer) return;
    S.pollTimer = setTimeout(pollTick, 500);
  }

  function pollTick() {
    S.pollTimer = null;
    var pending = S.jobs.filter(function (j) { return j.jobId && !TERMINAL[j.status]; });
    if (!pending.length) { updateJobUi(); return; }
    Promise.all(pending.map(function (j) {
      return api('/api/transfer/status?id=' + encodeURIComponent(j.jobId)).then(function (st) {
        if (!st) return;
        j.status = st.status || j.status;
        j.doneBytes = st.doneBytes || 0;
        j.totalBytes = st.totalBytes || 0;
        j.speed = st.speed || 0;
        j.message = st.message || '';
        if (st.errors && st.errors.length) j.message = st.errors[0];
        var pct = 0;
        if (st.totalBytes > 0) pct = (st.doneBytes / st.totalBytes) * 100;
        else if (st.totalFiles > 0) pct = (st.doneFiles / st.totalFiles) * 100;
        else if (st.status === 'done') pct = 100;
        j.pct = Math.max(0, Math.min(100, pct));
      }).catch(function (e) {
        if (e.status === 400) {
          j.status = 'error';
          j.message = e.message;
        }
      });
    })).then(function () {
      updateJobUi();
      if (S.jobs.some(function (j) { return j.jobId && !TERMINAL[j.status]; })) {
        S.pollTimer = setTimeout(pollTick, 700);
      }
    });
  }

  function basenameRemote(p) {
    p = String(p || '').replace(/\/+$/, '');
    var arr = p.split('/').filter(Boolean);
    return arr.length ? arr[arr.length - 1] : '';
  }

  function applyStatusFields(j, st) {
    if (!st) return;
    j.status = st.status || j.status;
    j.doneBytes = st.doneBytes || 0;
    j.totalBytes = st.totalBytes || 0;
    j.speed = st.speed || 0;
    j.message = st.message || '';
    if (st.errors && st.errors.length) j.message = st.errors[0];
    var pct = 0;
    if (st.totalBytes > 0) pct = (st.doneBytes / st.totalBytes) * 100;
    else if (st.totalFiles > 0) pct = (st.doneFiles / st.totalFiles) * 100;
    else if (st.status === 'done') pct = 100;
    j.pct = Math.max(0, Math.min(100, pct));
  }

  function waitJobTerminal(j) {
    return new Promise(function (resolve) {
      if (!j.jobId || TERMINAL[j.status]) return resolve(j);
      function tick() {
        api('/api/transfer/status?id=' + encodeURIComponent(j.jobId)).then(function (st) {
          applyStatusFields(j, st);
          updateJobUi();
          if (TERMINAL[j.status]) resolve(j);
          else setTimeout(tick, 400);
        }).catch(function (e) {
          if (e.status === 400) {
            j.status = 'error';
            j.message = e.message;
          }
          updateJobUi();
          resolve(j);
        });
      }
      tick();
    });
  }

  // 逐级接力：沿路径相邻节点依次转发；未全部勾选接收的路径回退为起点直传
  async function executeRelayPlan(selected, flags) {
    var plan = computePlan();
    var src = plan.src;
    if (!src || !src.sid) { setHint(L('起点未连接，无法执行接力', 'Source is not connected')); return; }
    flags = flags || {};
    var originalPaths = (src.paths || []).slice();
    if (!originalPaths.length) { setHint(L('起点未选择文件', 'Source has no selected files')); return; }
    var selectedSet = {};
    selected.forEach(function (j) { selectedSet[j.cardId] = true; });
    var steps = [], seen = {};
    function addStep(u, v, fallback) {
      var key = u + '>' + v;
      if (seen[key]) return;
      seen[key] = true;
      steps.push({ u: u, v: v, fallback: !!fallback });
    }
    selected.forEach(function (job) {
      var paths = findPaths(src.id, job.cardId);
      if (!paths.length) return;
      var chosen = paths.filter(function (p) {
        return p.slice(1).every(function (id) { return selectedSet[id]; });
      }).sort(function (a, b) { return b.length - a.length; })[0];
      if (chosen) {
        for (var i = 0; i < chosen.length - 1; i++) addStep(chosen[i], chosen[i + 1], false);
      } else {
        addStep(src.id, job.cardId, true);
      }
    });
    if (!steps.length) { setHint(L('没有可接力的路径', 'No relay path available')); return; }
    setHint(L('逐级接力开始：共 ' + steps.length + ' 跳', 'Relay started: ' + steps.length + ' hop(s)'));
    renderAll();
    var failedNodes = {}, failedCount = 0;
    for (var s = 0; s < steps.length; s++) {
      var step = steps[s];
      var u = cardById(step.u), v = cardById(step.v);
      // 上游失败的节点不再继续转发，但独立分支继续执行
      if (failedNodes[step.u]) {
        failedNodes[step.v] = true; failedCount += 1;
        continue;
      }
      if (!u || !v || !u.connected || !u.sid || !v.connected || !v.sid) {
        S.jobs.push({
          jobId: '', cardId: v ? v.id : step.v, cardName: (u ? u.name : step.u) + ' → ' + (v ? v.name : step.v),
          dstDir: v ? (v.dstDir || '') : '', routes: [[step.u, step.v]], status: 'error',
          pct: 0, speed: 0, message: L('接力节点未连接', 'Relay node disconnected'),
        });
        failedNodes[step.v] = true; failedCount += 1;
        updateJobUi();
        continue;
      }
      var paths;
      if (step.u === src.id) paths = originalPaths.slice();
      else paths = originalPaths.map(function (p) {
        return joinRemotePath(u.dstDir || u.home || '/', basenameRemote(p));
      }).filter(Boolean);
      var j = await submitRawJobObject({
        srcSid: u.sid, dstSid: v.sid, paths: paths, dstDir: v.dstDir || v.home || '/',
        cardId: v.id, cardName: u.name + ' → ' + v.name, routes: [[step.u, step.v]],
        flags: { incremental: !!flags.incremental, verify: !!flags.verify },
      });
      updateJobUi();
      if (!j.jobId) {
        failedNodes[step.v] = true; failedCount += 1;
        continue;
      }
      await waitJobTerminal(j);
      if (j.status !== 'done') {
        failedNodes[step.v] = true; failedCount += 1;
        updateJobUi();
        continue;
      }
      setHint(L('逐级接力进度：' + (s + 1) + '/' + steps.length + ' 跳已完成', 'Relay progress: hop ' + (s + 1) + '/' + steps.length + ' done'));
    }
    setHint(failedCount
      ? L('逐级接力部分完成：' + (steps.length - failedCount) + '/' + steps.length + ' 跳成功，其余分支未执行或失败', 'Relay partially completed: ' + (steps.length - failedCount) + '/' + steps.length + ' hop(s) succeeded; dependent branches skipped')
      : L('逐级接力完成：共 ' + steps.length + ' 跳', 'Relay completed: ' + steps.length + ' hop(s)'));
  }

  // ---------- 弹窗通用 ----------
  function openModal(box, wide) {
    closeModal();
    var overlay = el('div', 'cv-modal');
    overlay.addEventListener('pointerdown', function (ev) {
      if (ev.target === overlay) closeModal();
    });
    overlay.appendChild(box);
    dom.modalHost.appendChild(overlay);
    S.modal = overlay;
    return overlay;
  }

  function closeModal() {
    if (S.modal && S.modal.parentNode) S.modal.parentNode.removeChild(S.modal);
    S.modal = null;
  }

  function boxShell(title, wide) {
    var box = el('div', 'cv-box' + (wide ? ' wide' : ''));
    var head = el('div', 'cv-box-head');
    var strong = el('strong', null, title);
    var close = el('button', 'btn small', L('关闭', 'Close'));
    close.type = 'button';
    close.onclick = closeModal;
    head.append(strong, close);
    var body = el('div', 'cv-box-body');
    var foot = el('div', 'cv-box-foot');
    box.append(head, body, foot);
    return { box: box, body: body, foot: foot };
  }

  function field(label, input, hint) {
    var wrap = el('label', 'cv-field');
    wrap.appendChild(el('span', null, label));
    wrap.appendChild(input);
    if (hint) {
      var h = el('small', 'muted', hint);
      h.style.fontSize = '11px';
      wrap.appendChild(h);
    }
    return wrap;
  }

  // ---------- 导入已连接会话 ----------
  function openImportModal() {
    refreshLinks();
    var list = bridgeSessions();
    var sh = boxShell(L('导入已连接的机器', 'Import Connected Machines'), true);
    if (!list.length) {
      sh.body.appendChild(el('div', 'cv-plan-warn', L('当前没有已连接的会话。请先在双栏中连接机器，或使用「新建机器」。', 'No connected sessions. Connect a machine in dual-pane mode first, or use New Machine.')));
      sh.foot.appendChild(el('button', 'btn small', L('知道了', 'OK')));
      sh.foot.lastChild.onclick = closeModal;
      openModal(sh.box, true);
      return;
    }
    sh.body.appendChild(el('div', 'muted', L('勾选要放到画布上的机器；同一台机器已存在卡片时会自动复用并恢复连接。', 'Choose machines to place on the canvas; existing cards for the same host are reused and reconnected.')));
    var rows = [];
    list.forEach(function (s) {
      var row = el('label', 'cv-frow');
      var cb = document.createElement('input'); cb.type = 'checkbox'; cb.checked = true;
      row.appendChild(cb);
      row.appendChild(el('span', 'ic', '🖥'));
      var nm = el('span', 'nm', s.label + ' · ' + (s.path || s.home || '/'));
      row.appendChild(nm);
      row.appendChild(el('span', 'sz', L('已连接', 'connected')));
      rows.push({ cb: cb, s: s });
      sh.body.appendChild(row);
    });
    var cancel = el('button', 'btn small', L('取消', 'Cancel')); cancel.type = 'button'; cancel.onclick = closeModal;
    var ok = el('button', 'btn small primary', L('导入画布', 'Import')); ok.type = 'button';
    ok.onclick = function () {
      var added = 0;
      rows.forEach(function (r) {
        if (!r.cb.checked) return;
        var s = r.s;
        var existing = S.cards.filter(function (c) { return c.host === s.host && Number(c.port) === Number(s.port) && c.user === s.user; })[0];
        if (existing) {
          existing.sid = s.sid; existing.connected = true; existing.sessionSource = 'pane';
          existing.home = existing.home && existing.home !== '/' ? existing.home : (s.home || '/');
          if (!existing.dir || existing.dir === '/') existing.dir = s.path || s.home || '/';
          if (!existing.dstDir || existing.dstDir === '/') existing.dstDir = s.home || '/';
        } else {
          S.cards.push(newCard(s, { sessionSource: 'pane' }));
        }
        added += 1;
      });
      persist(); closeModal(); renderAll();
      setHint(L('已导入 ' + added + ' 台机器', 'Imported ' + added + ' machine(s)'));
    };
    sh.foot.append(cancel, ok);
    openModal(sh.box, true);
  }

  // ---------- 新建 / 重连机器 ----------
  function openConnectModal(existing) {
    refreshLinks();
    var sh = boxShell(existing ? (L('重新连接 ', 'Reconnect ') + existing.name) : L('新建机器', 'New Machine'), true);
    var grid = el('div', 'cv-grid2');
    var fName = document.createElement('input'); fName.placeholder = L('例如：生产应用服务器', 'e.g. Production App Server');
    if (existing) fName.value = existing.name;
    var fHost = document.createElement('input'); fHost.placeholder = '10.0.0.8'; fHost.value = existing ? existing.host : '';
    var fPort = document.createElement('input'); fPort.type = 'number'; fPort.value = existing ? existing.port : 22;
    var fUser = document.createElement('input'); fUser.placeholder = 'root'; fUser.value = existing ? existing.user : '';
    var fAuth = document.createElement('select');
    [['password', L('密码', 'Password')], ['key', L('私钥', 'Private Key')]].forEach(function (x) {
      var o = document.createElement('option'); o.value = x[0]; o.textContent = x[1]; fAuth.appendChild(o);
    });
    var fPwd = document.createElement('input'); fPwd.type = 'password'; fPwd.placeholder = L('SSH 密码', 'SSH password');
    var fKey = document.createElement('textarea'); fKey.placeholder = L('粘贴私钥内容（-----BEGIN ...）', 'Paste private key (-----BEGIN ...)');
    var fPass = document.createElement('input'); fPass.type = 'password'; fPass.placeholder = L('私钥口令（未加密可留空）', 'Passphrase (blank if unencrypted)');
    var fVia = document.createElement('select');
    var none = document.createElement('option'); none.value = ''; none.textContent = L('直连（不使用跳板）', 'Direct (no jump host)');
    fVia.appendChild(none);
    S.cards.forEach(function (c) {
      if (existing && c.id === existing.id) return;
      if (!c.connected || !c.sid) return;
      var o = document.createElement('option'); o.value = c.sid; o.textContent = c.name + ' · ' + c.host + ':' + c.port;
      fVia.appendChild(o);
    });
    var fPassWrap = field(L('密码', 'Password'), fPwd);
    var fKeyWrap = field(L('私钥', 'Private Key'), fKey);
    var fPassphraseWrap = field(L('私钥口令（可选）', 'Passphrase (optional)'), fPass);
    var msg = el('div', 'cv-msg');
    grid.append(field(L('机器名称', 'Name'), fName), field(L('主机', 'Host'), fHost));
    grid.append(field(L('端口', 'Port'), fPort), field(L('用户名', 'User'), fUser));
    grid.append(field(L('认证方式', 'Authentication'), fAuth), field(L('经由跳板', 'Via Jump Host'), fVia));
    sh.body.append(grid, fPassWrap, fKeyWrap, fPassphraseWrap, msg);
    function syncAuth() {
      var isKey = fAuth.value === 'key';
      fPassWrap.style.display = isKey ? 'none' : '';
      fKeyWrap.style.display = isKey ? '' : 'none';
      fPassphraseWrap.style.display = isKey ? '' : 'none';
    }
    fAuth.addEventListener('change', syncAuth);
    syncAuth();

    var cancel = el('button', 'btn small', L('取消', 'Cancel')); cancel.type = 'button'; cancel.onclick = closeModal;
    var submit = el('button', 'btn small primary', existing ? L('连接', 'Connect') : L('连接并添加到画布', 'Connect & Add')); submit.type = 'button';
    async function doConnect() {
      msg.className = 'cv-msg';
      var host = fHost.value.trim(), user = fUser.value.trim();
      var port = parseInt(fPort.value || '22', 10);
      if (!host || !user) { msg.textContent = L('请填写主机和用户名', 'Host and username are required'); return; }
      if (!port || port < 1 || port > 65535) { msg.textContent = L('端口不合法', 'Invalid port'); return; }
      var payload = {
        host: host, port: port, user: user, auth: fAuth.value,
        password: fPwd.value, privateKey: fKey.value, passphrase: fPass.value,
        viaSid: fVia.value || '',
      };
      if (fAuth.value === 'key' && !fKey.value.trim()) { msg.textContent = L('请粘贴私钥内容', 'Paste private key content'); return; }
      submit.disabled = true; submit.textContent = L('连接中…', 'Connecting…');
      try {
        var data;
        try {
          data = await api('/api/connect', { method: 'POST', body: JSON.stringify(payload) });
        } catch (firstErr) {
          var d = firstErr && firstErr.data;
          if (firstErr.status === 409 && d && (d.hostKeyUnknown || d.hostKeyChanged)) {
            var m = (d.hostKeyChanged ? L('主机密钥已变化，确认信任新指纹？', 'Host key changed. Trust the new fingerprint?') : L('首次连接该主机，确认信任指纹？', 'First connection. Trust this fingerprint?')) +
              '\n' + d.host + ':' + d.port + '\n' + d.fingerprint;
            var trustOk = window.FBUI ? await FBUI.confirm(m, { okText: L('信任并继续', 'Trust & continue') }) : window.confirm(m);
            if (!trustOk) throw new Error(L('已取消连接', 'Connection cancelled'));
            data = await api('/api/connect', { method: 'POST', body: JSON.stringify(Object.assign({}, payload, { trustFingerprint: d.fingerprint })) });
          } else throw firstErr;
        }
        if (existing) {
          existing.sid = data.id; existing.connected = true; existing.sessionSource = 'canvas';
          existing.name = fName.value.trim() || existing.name;
          existing.host = data.host; existing.port = data.port; existing.user = data.user;
          existing.home = data.home || '/';
          if (!existing.dir || existing.dir === '/') existing.dir = existing.home;
          if (!existing.dstDir || existing.dstDir === '/') existing.dstDir = existing.home;
          existing.viaSid = payload.viaSid;
        } else {
          var card = newCard({
            sid: data.id, host: data.host, port: data.port, user: data.user,
            home: data.home || '/', dir: data.home || '/', path: data.home || '/',
            label: fName.value.trim() || (data.user + '@' + data.host + ':' + data.port),
          }, { sessionSource: 'canvas', dstDir: data.home || '/' });
          card.viaSid = payload.viaSid;
          S.cards.push(card);
        }
        persist(); closeModal(); renderAll();
        setHint(L('机器已连接', 'Machine connected'));
      } catch (e) {
        msg.textContent = e.message || L('连接失败', 'Connection failed');
        submit.disabled = false; submit.textContent = existing ? L('连接', 'Connect') : L('连接并添加到画布', 'Connect & Add');
      }
    }
    submit.onclick = doConnect;
    sh.foot.append(cancel, submit);
    openModal(sh.box, true);
    setTimeout(function () { fHost.focus(); }, 30);
  }

  // ---------- 选择文件 ----------
  function openFileModal(card) {
    if (!card.sid) { setHint(L('机器未连接', 'Machine is not connected')); return; }
    var sh = boxShell(L('选择要传输的文件 · ', 'Select Files · ') + card.name, true);
    var browse = { path: card.dir || card.home || '/', selected: {}, busy: false };
    card.paths.forEach(function (p) { browse.selected[p] = true; });

    var manual = document.createElement('textarea');
    manual.placeholder = L('也可直接输入绝对路径，每行一个，例如：\n/opt/app/release.tar.gz\n/var/log/app.log', 'Or enter absolute paths, one per line, e.g.\n/opt/app/release.tar.gz');
    manual.style.minHeight = '52px';
    var manualWrap = field(L('手动输入路径（可选）', 'Manual paths (optional)'), manual);

    var pathbar = el('div', 'cv-pathbar');
    var pathInput = document.createElement('input');
    pathInput.value = browse.path;
    var upBtn = el('button', 'btn small', L('上一级', 'Up')); upBtn.type = 'button';
    var goBtn = el('button', 'btn small', L('前往', 'Go')); goBtn.type = 'button';
    pathbar.append(pathInput, upBtn, goBtn);

    var listBox = el('div', 'cv-filelist');
    var selInfo = el('div', 'muted');
    var msg = el('div', 'cv-msg');
    sh.body.append(manualWrap, pathbar, listBox, selInfo, msg);

    function setSelInfo() {
      var n = Object.keys(browse.selected).length;
      selInfo.textContent = L('当前已选择 ' + n + ' 项', n + ' item(s) selected');
    }

    function loadDir(path) {
      if (browse.busy) return;
      browse.busy = true;
      msg.textContent = '';
      listBox.replaceChildren(el('div', 'cv-frow', L('加载中…', 'Loading…')));
      api('/api/list?sid=' + encodeURIComponent(card.sid) + '&path=' + encodeURIComponent(path)).then(function (data) {
        browse.busy = false;
        browse.path = data.path || path;
        pathInput.value = browse.path;
        card.dir = browse.path;
        listBox.replaceChildren();
        var entries = data.entries || [];
        if (!entries.length) {
          listBox.appendChild(el('div', 'cv-frow', L('空目录', 'Empty directory')));
        }
        entries.forEach(function (en) {
          var row = el('label', 'cv-frow' + (en.isDir ? ' dir' : ''));
          var cb = document.createElement('input'); cb.type = 'checkbox';
          cb.checked = !!browse.selected[en.path];
          cb.dataset.path = en.path;
          cb.addEventListener('change', function () {
            if (cb.checked) browse.selected[en.path] = true;
            else delete browse.selected[en.path];
            setSelInfo();
          });
          var ic = el('span', 'ic', en.isDir ? '📁' : '📄');
          var nm = el('span', 'nm', en.name);
          if (en.isDir) {
            nm.addEventListener('click', function (ev) {
              ev.preventDefault();
              loadDir(en.path);
            });
          } else {
            nm.addEventListener('click', function (ev) {
              ev.preventDefault();
              cb.checked = !cb.checked;
              if (cb.checked) browse.selected[en.path] = true; else delete browse.selected[en.path];
              setSelInfo();
            });
          }
          row.append(cb, ic, nm, el('span', 'sz', en.isDir ? '' : fmtBytes(en.size)));
          listBox.appendChild(row);
        });
        setSelInfo();
      }).catch(function (e) {
        browse.busy = false;
        listBox.replaceChildren();
        msg.textContent = e.message || L('读取目录失败', 'Failed to read directory');
      });
    }
    goBtn.onclick = function () { loadDir(pathInput.value.trim() || '/'); };
    pathInput.addEventListener('keydown', function (ev) { if (ev.key === 'Enter') { ev.preventDefault(); loadDir(pathInput.value.trim() || '/'); } });
    upBtn.onclick = function () {
      var p = browse.path || '/';
      if (p === '/') return;
      var idx = p.replace(/\/+$/, '').lastIndexOf('/');
      loadDir(idx <= 0 ? '/' : p.slice(0, idx));
    };

    var cancel = el('button', 'btn small', L('取消', 'Cancel')); cancel.type = 'button'; cancel.onclick = closeModal;
    var clearSel = el('button', 'btn small', L('清空选择', 'Clear')); clearSel.type = 'button';
    clearSel.onclick = function () {
      browse.selected = {};
      listBox.querySelectorAll('input[type=checkbox]').forEach(function (x) { x.checked = false; });
      setSelInfo();
    };
    var apply = el('button', 'btn small primary', L('应用选择', 'Apply')); apply.type = 'button';
    apply.onclick = function () {
      var paths = Object.keys(browse.selected);
      manual.value.split('\n').forEach(function (line) {
        var p = line.trim();
        if (!p) return;
        if (p.charAt(0) !== '/') { msg.textContent = L('手动路径必须以 / 开头：', 'Manual path must start with /: ') + p; paths.push(null); return; }
        if (paths.indexOf(p) < 0) paths.push(p);
      });
      if (paths.indexOf(null) >= 0) return;
      card.paths = paths.filter(Boolean);
      card.dir = browse.path;
      persist(); closeModal(); renderAll();
      setHint(card.paths.length ? L('已选择 ' + card.paths.length + ' 项', card.paths.length + ' item(s) selected') : L('未选择文件', 'No files selected'));
    };
    sh.foot.append(clearSel, cancel, apply);
    openModal(sh.box, true);
    loadDir(browse.path);
  }

  // ---------- 目标目录 ----------
  function openDstModal(card) {
    var sh = boxShell(L('目标目录 · ', 'Target Directory · ') + card.name);
    var inp = document.createElement('input');
    inp.value = card.dstDir || card.home || '/';
    inp.placeholder = '/data/incoming';
    sh.body.appendChild(field(L('将文件写入这台机器的目录', 'Directory to write files on this machine'), inp));
    var quick = el('button', 'btn small', L('使用当前目录', 'Use current dir')); quick.type = 'button';
    quick.onclick = function () { inp.value = card.dir || card.home || '/'; };
    sh.body.appendChild(quick);
    var msg = el('div', 'cv-msg');
    sh.body.appendChild(msg);
    var cancel = el('button', 'btn small', L('取消', 'Cancel')); cancel.type = 'button'; cancel.onclick = closeModal;
    var ok = el('button', 'btn small primary', L('保存', 'Save')); ok.type = 'button';
    ok.onclick = function () {
      var p = inp.value.trim();
      if (!p || p.charAt(0) !== '/') { msg.textContent = L('请输入以 / 开头的绝对路径', 'Enter an absolute path starting with /'); return; }
      card.dstDir = p;
      persist(); closeModal(); renderAll();
    };
    sh.foot.append(cancel, ok);
    openModal(sh.box);
    setTimeout(function () { inp.focus(); inp.select(); }, 30);
  }

  // ---------- 传输计划与演练 ----------
  function openPlanModal() {
    var plan = computePlan();
    if (plan.error) { setHint(plan.error); return; }
    var src = plan.src;
    var sh = boxShell(L('多机传输计划与演练', 'Multi-host Transfer Plan'), true);
    var warn = el('div', 'cv-plan-warn');
    var modeLine = {
      endpoint: L('仅终点接收：中间节点只作为转发/跳板，不写入文件。每个接收端均由起点直接传输。', 'Destinations only: intermediates act as relay/jump without writing files. Each recipient receives directly from the source.'),
      all: L('沿途全部接收：路径上的每个中间节点和终点都会各保存一份文件。', 'All along route: every intermediate node and destination saves a copy.'),
      selected: L('指定接收点：终点必定接收；路径上标记「接收点」的中间机器也会保存文件，其余仅转发。', 'Selected recipients: destinations always save; intermediates marked Receive also save; others only relay.'),
    }[S.mode] || '';
    warn.textContent = modeLine + ' ' + L('实际数据统一由起点分发到各接收端；跳板关系在建立连接时通过「经由跳板」生效。', 'Data is distributed from the source to each recipient; jump relationships work through Via Jump Host when connecting.');
    sh.body.appendChild(warn);

    if (plan.errors.length) {
      var errBox = el('div', 'cv-msg');
      errBox.textContent = plan.errors.join('；');
      sh.body.appendChild(errBox);
    }

    var routesDiv = el('div');
    routesDiv.appendChild(el('strong', null, L('路径', 'Routes')));
    var routeSet = {};
    plan.routes.forEach(function (r) {
      var names = r.map(function (id) { var c = cardById(id); return c ? c.name : id; }).join(' → ');
      if (routeSet[names]) return;
      routeSet[names] = true;
      routesDiv.appendChild(el('div', 'cv-route', names));
    });
    if (plan.transit.length) {
      routesDiv.appendChild(el('div', 'muted', L('仅转发/跳板：', 'Transit only: ') + plan.transit.map(function (c) { return c.name; }).join('、')));
    }
    sh.body.appendChild(routesDiv);

    var table = el('table', 'cv-plan-table');
    var thead = document.createElement('thead');
    var htr = document.createElement('tr');
    [L('选择', 'Use'), L('接收端', 'Recipient'), L('角色', 'Role'), L('路径', 'Route'), L('目标目录', 'Target Dir'), L('状态', 'Status')].forEach(function (t) { htr.appendChild(el('th', null, t)); });
    thead.appendChild(htr);
    var tbody = document.createElement('tbody');
    var rowChecks = [];
    plan.jobs.forEach(function (job) {
      var tr = document.createElement('tr');
      var tdCheck = el('td');
      var cb = document.createElement('input'); cb.type = 'checkbox'; cb.checked = job.ok; cb.disabled = !job.ok;
      tdCheck.appendChild(cb);
      tr.appendChild(tdCheck);
      tr.appendChild(el('td', null, job.name));
      var role = el('span', 'role recv', L('接收', 'Receive'));
      var tdRole = el('td'); tdRole.appendChild(role); tr.appendChild(tdRole);
      var routeTexts = job.routes.map(function (r) {
        return r.map(function (id) { var c = cardById(id); return c ? c.name : id; }).join(' → ');
      });
      tr.appendChild(el('td', 'cv-route', Array.from(new Set(routeTexts)).join('  |  ')));
      tr.appendChild(el('td', null, job.dstDir));
      var tdState = el('td');
      tdState.textContent = job.ok ? L('检查中…', 'Checking…') : job.reason;
      if (!job.ok) { tdState.style.color = 'var(--danger)'; }
      tr.appendChild(tdState);
      tbody.appendChild(tr);
      rowChecks.push({ job: job, cb: cb, stateEl: tdState });
    });
    table.append(thead, tbody);
    sh.body.appendChild(table);

    var optRow = el('div', 'cv-grid2');
    var chkWrap1 = el('label', 'check-label');
    var chkVerify = document.createElement('input'); chkVerify.type = 'checkbox';
    chkWrap1.append(chkVerify, document.createTextNode(L(' 完成后校验 SHA-256', ' Verify SHA-256 after transfer')));
    var chkWrap2 = el('label', 'check-label');
    var chkIncremental = document.createElement('input'); chkIncremental.type = 'checkbox';
    chkWrap2.append(chkIncremental, document.createTextNode(L(' 增量同步（跳过未变化文件）', ' Incremental (skip unchanged)')));
    optRow.append(chkWrap1, chkWrap2);
    sh.body.appendChild(optRow);
    var strategyWrap = el('label', 'cv-field');
    strategyWrap.appendChild(el('span', null, L('执行方式', 'Execution Strategy')));
    var strategySel = document.createElement('select');
    [['unified', L('统一分发（各接收端均由起点直接传输）', 'Unified (source sends to every recipient)')],
     ['relay', L('逐级接力（前跳完成后由接收节点转发到下一跳）', 'Relay (each recipient forwards to the next hop)')]].forEach(function (x) {
      var o = document.createElement('option'); o.value = x[0]; o.textContent = x[1]; strategySel.appendChild(o);
    });
    strategyWrap.appendChild(strategySel);
    sh.body.appendChild(strategyWrap);
    var strategyNote = el('div', 'muted', L('逐级接力仅在路径上的中间节点都勾选接收时生效；未全部接收的路径会自动回退为起点直传。', 'Relay works only when every intermediate node on the route is selected to receive; otherwise that route falls back to direct transfer from the source.'));
    strategyNote.style.fontSize = '11px';
    strategyNote.style.lineHeight = '1.5';
    sh.body.appendChild(strategyNote);

    var preMsg = el('div', 'cv-msg');
    sh.body.appendChild(preMsg);
    var validCount = 0;
    function updatePlanNote() {
      if (!validCount) return;
      preMsg.textContent = strategySel.value === 'relay'
        ? L('预计生成 ' + validCount + ' 个接收端任务；将按路径逐级接力，必要时回退为直传。', validCount + ' recipient(s); relay hop by hop when possible, otherwise direct.')
        : L('预计生成 ' + validCount + ' 个子任务，统一由起点分发。', validCount + ' sub-task(s) will be created from the source.');
    }
    strategySel.addEventListener('change', updatePlanNote);

    async function preflight() {
      await Promise.all(rowChecks.map(function (r) {
        if (!r.job.ok) return Promise.resolve();
        var card = cardById(r.job.cardId);
        return api('/api/list?sid=' + encodeURIComponent(card.sid) + '&path=' + encodeURIComponent(r.job.dstDir)).then(function () {
          r.stateEl.textContent = L('目标目录可读，将覆盖同名文件', 'Directory reachable; same-name files overwritten');
        }).catch(function (e) {
          r.job.ok = false;
          r.cb.checked = false; r.cb.disabled = true;
          r.stateEl.textContent = L('目标目录不可用：', 'Target unavailable: ') + e.message;
          r.stateEl.style.color = 'var(--danger)';
        });
      }));
      validCount = rowChecks.filter(function (r) { return r.job.ok; }).length;
      if (!validCount) preMsg.textContent = L('没有可执行的接收端任务，请先处理上面的问题。', 'No executable recipient job. Fix the issues above.');
      else updatePlanNote();
    }
    preflight();

    var cancel = el('button', 'btn small', L('关闭', 'Close')); cancel.type = 'button'; cancel.onclick = closeModal;
    var exec = el('button', 'btn small primary', L('确认并执行传输', 'Execute Transfer')); exec.type = 'button';
    exec.onclick = function () {
      var selected = rowChecks.filter(function (r) { return r.job.ok && r.cb.checked; }).map(function (r) { return r.job; });
      if (!selected.length) { preMsg.textContent = L('请至少勾选一个可用的接收端', 'Select at least one valid recipient'); return; }
      var isRelay = strategySel.value === 'relay';
      closeModal();
      if (isRelay) executeRelayPlan(selected, { verify: chkVerify.checked, incremental: chkIncremental.checked });
      else executePlan(selected, { verify: chkVerify.checked, incremental: chkIncremental.checked });
    };
    sh.foot.append(cancel, exec);
    openModal(sh.box, true);
  }

  // ---------- 阶段 5/6：分组、模板、定时、一致性、撤销与 AI 编排 ----------
  function groupColor(name) {
    var palette = ['#0ea5e9', '#8b5cf6', '#10b981', '#f59e0b', '#ec4899', '#6366f1', '#14b8a6', '#f97316'];
    var h = 0;
    for (var i = 0; i < name.length; i++) h = (h * 31 + name.charCodeAt(i)) >>> 0;
    return palette[h % palette.length];
  }

  function openGroupEditModal(card) {
    var sh = boxShell(L('机器分组', 'Machine Group') + ' · ' + card.name);
    var inp = document.createElement('input');
    inp.value = card.group || '';
    inp.placeholder = L('例如：测试环境、武汉机房', 'e.g. Staging, DC-Wuhan');
    inp.setAttribute('list', 'cvGroupDatalist');
    var dl = document.createElement('datalist'); dl.id = 'cvGroupDatalist';
    var seen = {};
    S.cards.forEach(function (c) {
      if (!c.group || seen[c.group]) return;
      seen[c.group] = true;
      var o = document.createElement('option'); o.value = c.group; dl.appendChild(o);
    });
    sh.body.appendChild(field(L('分组名称（留空表示不分组）', 'Group name (blank = none)'), inp));
    sh.body.appendChild(dl);
    var msg = el('div', 'cv-msg'); sh.body.appendChild(msg);
    var cancel = el('button', 'btn small', L('取消', 'Cancel')); cancel.type = 'button'; cancel.onclick = closeModal;
    var ok = el('button', 'btn small primary', L('保存', 'Save')); ok.type = 'button';
    ok.onclick = function () {
      card.group = inp.value.trim().slice(0, 24);
      persist(); closeModal(); renderAll();
      setHint(card.group ? L('已归入分组：', 'Grouped into: ') + card.group : L('已取消分组', 'Group cleared'));
    };
    sh.foot.append(cancel, ok);
    openModal(sh.box);
    setTimeout(function () { inp.focus(); inp.select(); }, 30);
  }

  function openGroupsModal() {
    var groups = {};
    S.cards.forEach(function (c) {
      if (!c.group) return;
      (groups[c.group] = groups[c.group] || []).push(c);
    });
    var names = Object.keys(groups).sort();
    var sh = boxShell(L('机器分组批量操作', 'Machine Groups'), true);
    if (!names.length) {
      sh.body.appendChild(el('div', 'cv-plan-warn', L('还没有分组。点击机器卡片上的「分组」按钮可以设置分组名称。', 'No groups yet. Click "Group" on a machine card to assign one.')));
      var close0 = el('button', 'btn small', L('关闭', 'Close')); close0.type = 'button'; close0.onclick = closeModal;
      sh.foot.appendChild(close0);
      openModal(sh.box, true);
      return;
    }
    var list = el('div', 'cv-group-list');
    names.forEach(function (g) {
      var row = el('div', 'cv-group-row');
      var badge = el('span', 'cv-group-badge', g);
      badge.style.background = groupColor(g);
      badge.style.color = '#fff';
      var nm = el('span', 'gname'); nm.append(badge);
      var cardsIn = groups[g];
      row.appendChild(nm);
      row.appendChild(el('span', 'meta', cardsIn.length + L(' 台机器', ' machine(s)')));
      var allTgt = cardsIn.every(function (c) { return c.isTarget || c.id === S.sourceId; });
      var allRecv = cardsIn.every(function (c) { return c.receive; });
      function mk(label, fn) {
        var b = el('button', 'btn small', label); b.type = 'button';
        b.onclick = function () { fn(); persist(); renderAll(); openGroupsModal(); };
        return b;
      }
      row.append(
        mk(allTgt ? L('取消全组终点', 'Unset targets') : L('全组设为终点', 'Set targets'), function () {
          cardsIn.forEach(function (c) { if (c.id !== S.sourceId) c.isTarget = !allTgt; });
        }),
        mk(allRecv ? L('取消全组接收', 'Unset receive') : L('全组设为接收', 'Set receive'), function () {
          cardsIn.forEach(function (c) { c.receive = !allRecv; });
        })
      );
      list.appendChild(row);
    });
    sh.body.appendChild(list);
    sh.body.appendChild(el('div', 'muted', L('提示：终点表示该分组参与接收；接收表示在「指定接收点」模式下中间节点也保存文件。', 'Tip: Target means the group receives; Receive means intermediates also save files in Selected Recipients mode.')));
    var close = el('button', 'btn small', L('关闭', 'Close')); close.type = 'button'; close.onclick = closeModal;
    sh.foot.appendChild(close);
    openModal(sh.box, true);
  }

  // ---------- 路线模板与定时拓扑 ----------
  function snapshotTemplate(name) {
    return {
      id: uid('t'),
      name: name,
      createdAt: Date.now(),
      cards: S.cards.map(function (c) {
        return {
          id: c.id, name: c.name, host: c.host, port: c.port, user: c.user,
          home: c.home, dir: c.dir, dstDir: c.dstDir, paths: (c.paths || []).slice(),
          group: c.group || '', receive: !!c.receive, isTarget: !!c.isTarget, x: c.x, y: c.y,
        };
      }),
      edges: S.edges.map(function (e) { return { from: e.from, to: e.to, enabled: e.enabled !== false }; }),
      sourceId: S.sourceId,
      mode: S.mode,
    };
  }

  function sameMachine(a, b) {
    return a.host === b.host && Number(a.port) === Number(b.port) && a.user === b.user && a.name === b.name;
  }

  function findCurrentMatch(tc) {
    var conn = S.cards.filter(function (c) { return c.connected; });
    return conn.filter(function (c) { return sameMachine(c, tc); })[0]
      || conn.filter(function (c) { return c.host === tc.host && Number(c.port) === Number(tc.port) && c.user === tc.user; })[0]
      || S.cards.filter(function (c) { return sameMachine(c, tc); })[0]
      || null;
  }

  function applyTemplate(tpl) {
    var oldCards = S.cards.slice();
    var map = {}, nextCards = [];
    (tpl.cards || []).forEach(function (tc) {
      var nid = uid('c');
      map[tc.id] = nid;
      var match = oldCards.filter(function (c) { return c.connected && sameMachine(c, tc); })[0]
        || oldCards.filter(function (c) { return c.connected && c.host === tc.host && Number(c.port) === Number(tc.port) && c.user === tc.user; })[0]
        || null;
      nextCards.push({
        id: nid, name: tc.name, host: tc.host || '', port: tc.port || 22, user: tc.user || '',
        sid: match ? match.sid : '', connected: !!(match && match.connected),
        sessionSource: match ? match.sessionSource : 'saved',
        home: tc.home || '/', dir: tc.dir || tc.home || '/', dstDir: tc.dstDir || tc.home || '/',
        paths: (tc.paths || []).slice(), group: tc.group || '', receive: !!tc.receive,
        isTarget: !!tc.isTarget, x: tc.x || 80, y: tc.y || 70,
      });
    });
    S.cards = nextCards;
    S.edges = (tpl.edges || []).map(function (e) {
      return { id: uid('e'), from: map[e.from], to: map[e.to], enabled: e.enabled !== false };
    }).filter(function (e) { return e.from && e.to; });
    S.sourceId = map[tpl.sourceId] || null;
    S.mode = tpl.mode || 'endpoint';
    S.linkFrom = null;
    persist(); renderAll(); probeSavedSessions();
  }

  // 把模板映射到当前已连接的真实卡片上，只计算计划，不破坏用户当前画布
  function planTemplateOnCurrent(tpl) {
    if (!tpl || !tpl.cards || !tpl.cards.length) return null;
    var map = {}, mapped = [];
    for (var i = 0; i < tpl.cards.length; i++) {
      var tc = tpl.cards[i];
      var match = findCurrentMatch(tc);
      if (!match || !match.connected || !match.sid) return null;
      map[tc.id] = match.id;
      mapped.push(Object.assign({}, match, {
        receive: !!tc.receive, isTarget: !!tc.isTarget,
        dstDir: tc.dstDir || match.dstDir || match.home || '/',
        paths: (tc.paths && tc.paths.length ? tc.paths : match.paths || []).slice(),
        group: tc.group || match.group || '', x: tc.x || match.x, y: tc.y || match.y,
      }));
    }
    if (!map[tpl.sourceId]) return null;
    var edges = (tpl.edges || []).map(function (e) {
      return { id: uid('e'), from: map[e.from], to: map[e.to], enabled: e.enabled !== false };
    }).filter(function (e) { return e.from && e.to; });
    var sv = { cards: S.cards, edges: S.edges, sourceId: S.sourceId, mode: S.mode };
    var captured = null;
    try {
      S.cards = mapped;
      S.edges = edges;
      S.sourceId = map[tpl.sourceId];
      S.mode = tpl.mode || 'endpoint';
      var plan = computePlan();
      if (plan.src && plan.src.sid) {
        var okJobs = plan.jobs.filter(function (j) { return j.ok; }).map(function (j) {
          var target = mapped.filter(function (c) { return c.id === j.cardId; })[0];
          return {
            cardId: j.cardId, cardName: j.name, dstDir: j.dstDir, routes: j.routes,
            dstSid: target ? target.sid : '', paths: (plan.src.paths || []).slice(),
          };
        });
        if (okJobs.length) captured = { srcSid: plan.src.sid, jobs: okJobs };
      }
    } finally {
      S.cards = sv.cards; S.edges = sv.edges; S.sourceId = sv.sourceId; S.mode = sv.mode;
    }
    return captured;
  }

  function executeTemplateNow(tpl, manual) {
    var cap = planTemplateOnCurrent(tpl);
    if (!cap) {
      if (manual) setHint(L('模板中的机器当前未全部连接，无法执行', 'Not all machines in this template are connected'));
      return false;
    }
    var chain = Promise.resolve(), submitted = 0;
    cap.jobs.forEach(function (jc) {
      chain = chain.then(function () {
        return postRawJob({
          srcSid: cap.srcSid, dstSid: jc.dstSid, paths: jc.paths, dstDir: jc.dstDir,
          cardId: jc.cardId, cardName: jc.cardName, routes: jc.routes, flags: { incremental: true, verify: false },
        }).then(function (ok) { if (ok) submitted += 1; });
      });
    });
    chain.then(function () {
      if (submitted) {
        updateJobUi(); ensurePoll();
        setHint(L('模板任务已提交 ' + submitted + ' 个接收端', 'Template submitted to ' + submitted + ' recipient(s)'));
      } else {
        updateJobUi();
        setHint(L('模板任务提交失败，请查看任务列表', 'Template submission failed, check jobs'));
      }
    });
    return true;
  }

  function openTemplatesModal() {
    var sh = boxShell(L('路线模板与定时拓扑', 'Route Templates & Schedules'), true);
    var saveRow = el('div', 'cv-grid2');
    var nameInp = document.createElement('input');
    nameInp.placeholder = L('模板名称，例如：生产环境发布', 'Template name, e.g. Production Release');
    var saveBtn = el('button', 'btn small primary', L('保存当前画布为模板', 'Save Canvas as Template')); saveBtn.type = 'button';
    saveRow.append(field(L('模板名称', 'Template name'), nameInp), saveBtn);
    saveBtn.onclick = function () {
      var nm = nameInp.value.trim();
      if (!nm) { nm = L('路线模板 ', 'Route Template ') + (S.templates.length + 1); }
      if (!S.cards.length) { setHint(L('画布上还没有机器', 'No machines on canvas')); return; }
      S.templates.push(snapshotTemplate(nm.slice(0, 40)));
      saveTemplates(); closeModal(); openTemplatesModal();
      setHint(L('已保存模板：', 'Template saved: ') + nm);
    };
    sh.body.appendChild(saveRow);

    sh.body.appendChild(el('div', 'cv-tpl-section-title', L('已保存模板', 'Saved Templates')));
    var tplList = el('div', 'cv-tpl-list');
    if (!S.templates.length) tplList.appendChild(el('div', 'muted', L('暂无模板。保存后可以一键恢复路线，或按间隔自动提交。', 'No templates yet. Save one to restore routes or submit on a schedule.')));
    S.templates.forEach(function (tpl) {
      var row = el('div', 'cv-tpl-row');
      row.appendChild(el('span', 'tname', tpl.name));
      row.appendChild(el('span', 'meta', (tpl.cards ? tpl.cards.length : 0) + L(' 台机器 · ', ' machine(s) · ') + (tpl.edges ? tpl.edges.length : 0) + L(' 条连线', ' link(s)')));
      var applyB = el('button', 'btn small', L('应用', 'Apply')); applyB.type = 'button';
      applyB.onclick = function () { closeModal(); applyTemplate(tpl); setHint(L('已应用模板：', 'Applied template: ') + tpl.name); };
      var schedB = el('button', 'btn small', L('定时', 'Schedule')); schedB.type = 'button';
      schedB.onclick = function () { closeModal(); openScheduleModal(tpl); };
      var delB = el('button', 'btn small', L('删除', 'Delete')); delB.type = 'button';
      delB.onclick = async function () {
        var tplMsg = L('删除模板「', 'Delete template "') + tpl.name + L('」？（不影响机器与已保存的定时）', '"? (Machines and schedules remain)');
        var tplOk = window.FBUI ? await FBUI.confirm(tplMsg) : window.confirm(tplMsg);
        if (!tplOk) return;
        S.templates = S.templates.filter(function (t) { return t.id !== tpl.id; });
        saveTemplates(); closeModal(); openTemplatesModal();
      };
      row.append(applyB, schedB, delB);
      tplList.appendChild(row);
    });
    sh.body.appendChild(tplList);

    sh.body.appendChild(el('div', 'cv-tpl-section-title', L('定时拓扑任务（页面打开期间生效）', 'Scheduled Topology Jobs (while page is open)')));
    var scList = el('div', 'cv-tpl-list');
    if (!S.schedules.length) scList.appendChild(el('div', 'muted', L('暂无定时任务。点击模板行的「定时」设置间隔。执行前会检查模板机器是否都已连接。', 'No schedules yet. Click Schedule on a template row to set an interval.')));
    S.schedules.forEach(function (sc) {
      var tpl = S.templates.filter(function (t) { return t.id === sc.templateId; })[0];
      var row = el('div', 'cv-tpl-row');
      row.appendChild(el('span', 'tname', sc.name || (tpl ? tpl.name : L('已删除模板', 'Deleted template'))));
      var nextTxt = sc.enabled ? (sc.nextRun ? L('下次：', 'Next: ') + new Date(sc.nextRun).toLocaleTimeString() : '') : L('已停用', 'Disabled');
      var st = sc.lastStatus === 'skipped' ? L(' · 上次跳过', ' · last skipped') : (sc.lastRun ? L(' · 上次：', ' · last: ') + new Date(sc.lastRun).toLocaleTimeString() : '');
      row.appendChild(el('span', 'meta', L('每 ', 'Every ') + sc.intervalMin + L(' 分钟', ' min') + ' · ' + nextTxt + st));
      var runB = el('button', 'btn small', L('立即执行', 'Run Now')); runB.type = 'button';
      runB.onclick = function () {
        var ok = executeTemplateNow(tpl, true);
        if (ok) { sc.lastRun = Date.now(); sc.lastStatus = 'submitted'; if (sc.enabled) sc.nextRun = Date.now() + sc.intervalMin * 60000; }
        else sc.lastStatus = 'skipped';
        saveSchedules(); closeModal(); openTemplatesModal();
      };
      var togB = el('button', 'btn small', sc.enabled ? L('停用', 'Disable') : L('启用', 'Enable')); togB.type = 'button';
      togB.onclick = function () {
        sc.enabled = !sc.enabled;
        sc.nextRun = sc.enabled ? Date.now() + sc.intervalMin * 60000 : 0;
        saveSchedules(); closeModal(); openTemplatesModal();
      };
      var delB = el('button', 'btn small', L('删除', 'Delete')); delB.type = 'button';
      delB.onclick = function () {
        S.schedules = S.schedules.filter(function (x) { return x.id !== sc.id; });
        saveSchedules(); closeModal(); openTemplatesModal();
      };
      row.append(runB, togB, delB);
      scList.appendChild(row);
    });
    sh.body.appendChild(scList);

    var close = el('button', 'btn small', L('关闭', 'Close')); close.type = 'button'; close.onclick = closeModal;
    sh.foot.appendChild(close);
    openModal(sh.box, true);
  }

  function openScheduleModal(tpl) {
    var sh = boxShell(L('设置定时拓扑 · ', 'Schedule Topology · ') + tpl.name);
    var existing = S.schedules.filter(function (s) { return s.templateId === tpl.id; })[0] || null;
    var inp = document.createElement('input');
    inp.type = 'number'; inp.min = '1'; inp.max = '1440';
    inp.value = existing ? existing.intervalMin : 30;
    sh.body.appendChild(field(L('执行间隔（分钟）', 'Interval (minutes)'), inp));
    var chkWrap = el('label', 'check-label');
    var chk = document.createElement('input'); chk.type = 'checkbox'; chk.checked = existing ? existing.enabled !== false : true;
    chkWrap.append(chk, document.createTextNode(L(' 启用定时执行', ' Enable schedule')));
    sh.body.appendChild(chkWrap);
    sh.body.appendChild(el('div', 'cv-plan-warn', L('页面打开期间由浏览器按间隔自动执行。执行前会检查模板内所有机器是否已连接；若未连接则跳过本次，不修改当前画布。', 'Runs while this page is open. Before each run it checks all template machines are connected; otherwise the run is skipped without changing the canvas.')));
    var msg = el('div', 'cv-msg'); sh.body.appendChild(msg);
    var cancel = el('button', 'btn small', L('取消', 'Cancel')); cancel.type = 'button'; cancel.onclick = closeModal;
    var ok = el('button', 'btn small primary', L('保存定时', 'Save Schedule')); ok.type = 'button';
    ok.onclick = function () {
      var n = parseInt(inp.value, 10);
      if (!n || n < 1) { msg.textContent = L('间隔至少 1 分钟', 'At least 1 minute'); return; }
      if (n > 1440) n = 1440;
      if (existing) {
        existing.intervalMin = n; existing.enabled = chk.checked;
        existing.nextRun = chk.checked ? Date.now() + n * 60000 : 0;
      } else {
        S.schedules.push({
          id: uid('s'), templateId: tpl.id, name: tpl.name, intervalMin: n,
          enabled: chk.checked, enabledNext: undefined, nextRun: chk.checked ? Date.now() + n * 60000 : 0,
          lastRun: 0, lastStatus: '',
        });
      }
      saveSchedules(); closeModal(); openTemplatesModal();
      setHint(L('已保存定时拓扑：每 ', 'Topology schedule saved: every ') + n + L(' 分钟', ' min'));
    };
    sh.foot.append(cancel, ok);
    openModal(sh.box);
    setTimeout(function () { inp.focus(); inp.select(); }, 30);
  }

  function tickCanvasSchedules() {
    var now = Date.now();
    var changed = false;
    S.schedules.forEach(function (sc) {
      if (!sc.enabled || !sc.nextRun || sc.nextRun > now) return;
      var tpl = S.templates.filter(function (t) { return t.id === sc.templateId; })[0];
      sc.nextRun = now + sc.intervalMin * 60000;
      if (!tpl) { sc.lastStatus = 'skipped'; changed = true; return; }
      var ok = executeTemplateNow(tpl, false);
      if (ok) { sc.lastRun = now; sc.lastStatus = 'submitted'; }
      else sc.lastStatus = 'skipped';
      changed = true;
      if (S.active) setHint(ok ? L('定时拓扑已提交：', 'Scheduled topology submitted: ') + tpl.name : L('定时拓扑跳过（机器未全部连接）：', 'Schedule skipped (machines not all connected): ') + tpl.name);
    });
    if (changed) saveSchedules();
  }

  // ---------- 通用远端任务提交 ----------
  function submitRawJobObject(o) {
    var flags = o.flags || {};
    var body = {
      srcSid: o.srcSid, dstSid: o.dstSid, paths: (o.paths || []).slice(), dstDir: o.dstDir,
      conflict: 'overwrite', concurrency: 4, resume: true,
      incremental: !!flags.incremental, verify: !!flags.verify,
    };
    return api('/api/transfer', { method: 'POST', body: JSON.stringify(body) }).then(function (data) {
      var job = {
        jobId: data.jobId, cardId: o.cardId, cardName: o.cardName, dstDir: o.dstDir,
        routes: o.routes || [], status: 'queued', pct: 0, speed: 0, doneBytes: 0, totalBytes: 0, message: '',
      };
      S.jobs.push(job);
      return job;
    }).catch(function (e) {
      var job = {
        jobId: '', cardId: o.cardId, cardName: o.cardName, dstDir: o.dstDir,
        routes: o.routes || [], status: 'error', pct: 0, speed: 0, message: e.message || L('提交失败', 'Submit failed'),
      };
      S.jobs.push(job);
      return job;
    });
  }

  function postRawJob(o) {
    return submitRawJobObject(o).then(function (job) { return !!(job && job.jobId); });
  }

  // ---------- 多机一致性对比 ----------
  function joinRemotePath(base, name) {
    var b = String(base || '/').replace(/\/+$/, '');
    return (b === '' ? '' : b) + '/' + name;
  }

  function openCompareModal() {
    var connected = S.cards.filter(function (c) { return c.connected && c.sid; });
    var sh = boxShell(L('多机文件一致性对比', 'Multi-host Consistency'), true);
    if (connected.length < 2) {
      sh.body.appendChild(el('div', 'cv-plan-warn', L('至少需要两台已连接机器才能对比。请先在画布连接机器。', 'Connect at least two machines to compare.')));
      var close0 = el('button', 'btn small', L('关闭', 'Close')); close0.type = 'button'; close0.onclick = closeModal;
      sh.foot.appendChild(close0);
      openModal(sh.box, true);
      return;
    }
    var defaultPath = (cardById(S.sourceId) || connected[0]).dir || connected[0].home || '/';
    var cardsWrap = el('div', 'cv-cmp-cards');
    var checks = {};
    connected.forEach(function (c) {
      var lab = el('label');
      var cb = document.createElement('input'); cb.type = 'checkbox'; cb.checked = true;
      checks[c.id] = cb;
      lab.append(cb, document.createTextNode(' ' + c.name));
      cardsWrap.appendChild(lab);
    });
    var cfgRow = el('div', 'cv-grid2');
    var pathInp = document.createElement('input'); pathInp.value = defaultPath; pathInp.placeholder = '/opt/app';
    var baseSel = document.createElement('select');
    connected.forEach(function (c) {
      var o = document.createElement('option'); o.value = c.id;
      o.textContent = c.name + ' (' + (c.user || '') + '@' + (c.host || '') + ')';
      baseSel.appendChild(o);
    });
    if (S.sourceId && checks[S.sourceId]) baseSel.value = S.sourceId;
    cfgRow.append(field(L('对比目录（所有机器使用同一路径）', 'Compare directory (same path on every host)'), pathInp),
      field(L('基准机器', 'Baseline machine'), baseSel));
    sh.body.append(cardsWrap, cfgRow);
    var msg = el('div', 'cv-msg'); sh.body.appendChild(msg);
    var resultWrap = el('div'); sh.body.appendChild(resultWrap);
    var chkWrap = el('label', 'check-label');
    var chkVerify = document.createElement('input'); chkVerify.type = 'checkbox';
    chkWrap.append(chkVerify, document.createTextNode(L(' 补齐后校验 SHA-256', ' Verify SHA-256 after sync')));
    chkWrap.style.display = 'none';
    sh.body.appendChild(chkWrap);

    var state = { rows: [], path: '', baseId: '', targetCards: [], selected: {} };

    function cmpCell(baseEnt, ent) {
      if (!ent) return { text: L('缺失', 'Missing'), cls: 'cv-cmp-miss' };
      if (baseEnt && baseEnt.isDir !== ent.isDir) return { text: L('类型冲突', 'Type conflict'), cls: 'cv-cmp-miss' };
      if (ent.isDir) return { text: L('目录', 'Folder'), cls: 'cv-cmp-same' };
      var same = baseEnt && baseEnt.size === ent.size && Number(baseEnt.modTime) === Number(ent.modTime);
      return {
        text: fmtBytes(ent.size) + ' · ' + new Date((ent.modTime || 0) * 1000).toLocaleString(),
        cls: same ? 'cv-cmp-same' : 'cv-cmp-diff',
        diff: !same,
      };
    }

    function renderResults() {
      resultWrap.replaceChildren();
      chkWrap.style.display = 'none';
      if (!state.rows.length) {
        resultWrap.appendChild(el('div', 'cv-plan-warn', L('对比完成：所有选中机器在该目录完全一致。', 'Compare finished: all selected machines are identical in this directory.')));
        return;
      }
      resultWrap.appendChild(el('div', 'muted', L('发现 ', 'Found ') + state.rows.length + L(' 项差异（仅文件可自动补齐，目录差异需到文件管理器查看）', ' difference(s); files can be synced automatically, folders require manual review')));
      var wrap = el('div', 'cv-compare-wrap');
      var table = el('table', 'cv-compare-table');
      var thead = document.createElement('thead');
      var htr = document.createElement('tr');
      htr.appendChild(el('th', null, L('补齐', 'Sync')));
      htr.appendChild(el('th', null, L('文件/目录', 'Name')));
      state.targetCards.forEach(function (c) {
        var th = el('th', null, c.name + (c.id === state.baseId ? L('（基准）', ' (base)') : ''));
        if (c.id === state.baseId) th.classList.add('cv-cmp-base');
        htr.appendChild(th);
      });
      thead.appendChild(htr); table.appendChild(thead);
      var tbody = document.createElement('tbody');
      state.rows.slice(0, 300).forEach(function (row) {
        var tr = document.createElement('tr');
        var tdChk = el('td');
        var cb = document.createElement('input'); cb.type = 'checkbox';
        cb.disabled = !row.selectable;
        cb.checked = row.selectable && !!state.selected[row.name];
        cb.addEventListener('change', function () { state.selected[row.name] = cb.checked ? 1 : 0; });
        tdChk.appendChild(cb);
        tr.appendChild(tdChk);
        tr.appendChild(el('td', null, row.name));
        state.targetCards.forEach(function (c) {
          var cell = row.cells[c.id];
          var td = el('td', cell.cls, cell.text);
          if (c.id === state.baseId) td.classList.add('cv-cmp-base');
          tr.appendChild(td);
        });
        tbody.appendChild(tr);
      });
      table.appendChild(tbody); wrap.appendChild(table); resultWrap.appendChild(wrap);
      if (state.rows.length > 300) resultWrap.appendChild(el('div', 'muted', L('仅显示前 300 项差异（共 ', 'Showing first 300 differences (total ') + state.rows.length + '）'));
      chkWrap.style.display = '';
    }

    var compareBtn = el('button', 'btn small primary', L('开始对比', 'Compare')); compareBtn.type = 'button';
    compareBtn.onclick = async function () {
      msg.textContent = '';
      var path = pathInp.value.trim();
      if (!path || path.charAt(0) !== '/') { msg.textContent = L('请输入以 / 开头的绝对目录', 'Enter an absolute directory starting with /'); return; }
      var ids = Object.keys(checks).filter(function (id) { return checks[id].checked; });
      if (ids.length < 2) { msg.textContent = L('请至少勾选两台机器', 'Select at least two machines'); return; }
      var baseId = baseSel.value;
      if (ids.indexOf(baseId) < 0) { msg.textContent = L('基准机器必须在勾选的机器中', 'Baseline must be among checked machines'); return; }
      compareBtn.disabled = true; compareBtn.textContent = L('读取中…', 'Reading…');
      var lists = {}, errors = [];
      await Promise.all(ids.map(function (id) {
        var c = cardById(id);
        return api('/api/list?sid=' + encodeURIComponent(c.sid) + '&path=' + encodeURIComponent(path)).then(function (data) {
          var map = {};
          (data.entries || []).forEach(function (en) { if (!map[en.name]) map[en.name] = en; });
          lists[id] = map;
        }).catch(function (e) { errors.push(c.name + L('：', ': ') + e.message); });
      }));
      compareBtn.disabled = false; compareBtn.textContent = L('开始对比', 'Compare');
      if (errors.length) { msg.textContent = errors.join('；'); return; }
      var names = {};
      ids.forEach(function (id) { Object.keys(lists[id]).forEach(function (n) { names[n] = true; }); });
      var rows = [];
      Object.keys(names).sort().forEach(function (name) {
        var baseEnt = lists[baseId][name];
        var cells = {}, anyDiff = false;
        ids.forEach(function (id) {
          var ent = lists[id][name];
          var cell = cmpCell(baseEnt, ent);
          if (!ent || (baseEnt && baseEnt.isDir !== ent.isDir) || (ent && !ent.isDir && cell.diff)) anyDiff = true;
          cells[id] = cell;
        });
        if (!anyDiff) return;
        rows.push({ name: name, cells: cells, selectable: !!(baseEnt && !baseEnt.isDir) });
      });
      state.rows = rows; state.path = path; state.baseId = baseId;
      state.targetCards = ids.map(cardById);
      state.selected = {};
      rows.forEach(function (r) { if (r.selectable) state.selected[r.name] = 1; });
      renderResults();
    };

    var cancel = el('button', 'btn small', L('关闭', 'Close')); cancel.type = 'button'; cancel.onclick = closeModal;
    var fixBtn = el('button', 'btn small primary', L('以基准补齐选中差异', 'Sync Checked from Baseline')); fixBtn.type = 'button';
    fixBtn.onclick = function () {
      if (!state.rows.length) { msg.textContent = L('没有可补齐的差异', 'No differences to sync'); return; }
      var chosen = state.rows.filter(function (r) { return r.selectable && state.selected[r.name]; }).map(function (r) { return r.name; });
      if (!chosen.length) { msg.textContent = L('请勾选要补齐的文件', 'Select files to sync'); return; }
      var baseCard = cardById(state.baseId);
      if (!baseCard || !baseCard.connected || !baseCard.sid) { msg.textContent = L('基准机器已断开连接', 'Baseline machine is disconnected'); return; }
      var targets = state.targetCards.filter(function (c) {
        if (c.id === state.baseId || !c.connected || !c.sid) return false;
        return chosen.some(function (n) {
          var row = state.rows.filter(function (r) { return r.name === n; })[0];
          var cell = row && row.cells[c.id];
          return cell && cell.cls !== 'cv-cmp-same';
        });
      });
      if (!targets.length) { msg.textContent = L('选中差异在各目标上已一致，无需补齐', 'Selected files already match on every target'); return; }
      var paths = chosen.map(function (n) { return joinRemotePath(state.path, n); });
      var flags = { incremental: false, verify: chkVerify.checked };
      closeModal();
      var chain = Promise.resolve(), submitted = 0;
      targets.forEach(function (card) {
        chain = chain.then(function () {
          return postRawJob({
            srcSid: baseCard.sid, dstSid: card.sid, paths: paths, dstDir: state.path,
            cardId: card.id, cardName: card.name, routes: [], flags: flags,
          }).then(function (ok) { if (ok) submitted += 1; });
        });
      });
      chain.then(function () {
        renderAll(); updateJobUi(); ensurePoll();
        setHint(submitted ? L('已提交一致性补齐：', 'Consistency sync submitted: ') + submitted + L(' 台目标', ' target(s)') : L('一致性补齐提交失败', 'Failed to submit consistency sync'));
      });
    };
    sh.foot.append(cancel, compareBtn, fixBtn);
    openModal(sh.box, true);
  }

  // ---------- 任务级撤销 ----------
  function openUndoModal(j) {
    var card = cardById(j.cardId);
    if (!card || !card.connected || !card.sid) { setHint(L('目标机器未连接，无法撤销', 'Target machine is not connected; cannot undo')); return; }
    var sh = boxShell(L('撤销任务 · ', 'Undo Task · ') + j.cardName, true);
    var msg = el('div', 'cv-msg', L('读取可撤销项中…', 'Loading undo preview…'));
    var list = el('div'); list.style.display = 'flex'; list.style.flexDirection = 'column'; list.style.gap = '6px';
    sh.body.append(msg, list);
    var cancel = el('button', 'btn small', L('关闭', 'Close')); cancel.type = 'button'; cancel.onclick = closeModal;
    var applyBtn = el('button', 'btn small primary', L('撤销选中项', 'Undo Selected')); applyBtn.type = 'button'; applyBtn.disabled = true;
    sh.foot.append(cancel, applyBtn);
    openModal(sh.box, true);
    var items = [];
    api('/api/undo', { method: 'POST', body: JSON.stringify({ action: 'preview', jobId: j.jobId, sid: card.sid }) }).then(function (data) {
      items = data.items || [];
      list.replaceChildren();
      if (!items.length) {
        msg.className = 'cv-msg';
        msg.textContent = L('该任务没有可撤销的记录。', 'No undo records for this job.');
        return;
      }
      msg.className = 'cv-msg';
      msg.textContent = L('勾选要恢复/移除的项目；' + data.dstLabel + ' · ' + (data.dstDir || ''), 'Choose items to restore/remove; ' + data.dstLabel + ' · ' + (data.dstDir || ''));
      items.forEach(function (it) {
        var row = el('label', 'cv-undo-item');
        var cb = document.createElement('input'); cb.type = 'checkbox';
        cb.disabled = !it.selectable; cb.checked = !!(it.selectable && it.default);
        cb.dataset.dst = it.dst;
        var txt = el('div');
        txt.appendChild(el('div', 'pth', it.dst));
        txt.appendChild(el('div', 'lbl', it.label || it.status || ''));
        row.append(cb, txt);
        list.appendChild(row);
      });
      applyBtn.disabled = false;
    }).catch(function (e) {
      msg.textContent = e.message || L('读取撤销记录失败', 'Failed to load undo preview');
    });
    applyBtn.onclick = function () {
      var ids = Array.from(list.querySelectorAll('input[type=checkbox]')).filter(function (c) { return c.checked && !c.disabled; }).map(function (c) { return c.dataset.dst; });
      if (!ids.length) { msg.textContent = L('请至少勾选一项', 'Select at least one item'); return; }
      applyBtn.disabled = true; applyBtn.textContent = L('撤销中…', 'Undoing…');
      api('/api/undo', { method: 'POST', body: JSON.stringify({ action: 'apply', jobId: j.jobId, sid: card.sid, ids: ids }) }).then(function (res) {
        closeModal();
        if (res && res.remaining === 0) j.undone = true;
        updateJobUi();
        setHint(L('已撤销 ' + (res.done || 0) + ' 项，剩余 ' + (res.remaining || 0) + ' 项', 'Undone ' + (res.done || 0) + ', remaining ' + (res.remaining || 0)));
      }).catch(function (e) {
        msg.textContent = e.message || L('撤销失败', 'Undo failed');
        applyBtn.disabled = false; applyBtn.textContent = L('撤销选中项', 'Undo Selected');
      });
    };
  }

  // ---------- AI 编排 ----------
  function openAIModal() {
    var sh = boxShell(L('AI 多机路线编排', 'AI Multi-host Planning'), true);
    sh.body.appendChild(el('div', 'muted', L('用一句话描述目标，AI 只生成连线、起点/终点与接收策略，不会自动执行传输。', 'Describe the goal in one sentence; AI only plans edges, source/targets and recipients; nothing executes automatically.')));
    var ta = document.createElement('textarea');
    ta.style.minHeight = '84px';
    ta.placeholder = L('例如：把测试机1上的发布包经测试机2分发到测试机3，并让测试机2只转发不保存', 'e.g. Distribute the release package from Host 1 through Host 2 to Host 3, with Host 2 only relaying');
    sh.body.appendChild(field(L('编排指令', 'Instruction'), ta));
    var msg = el('div', 'cv-msg'); sh.body.appendChild(msg);
    var result = el('div'); sh.body.appendChild(result);
    var cancel = el('button', 'btn small', L('关闭', 'Close')); cancel.type = 'button'; cancel.onclick = closeModal;
    var runBtn = el('button', 'btn small primary', L('生成方案', 'Generate Plan')); runBtn.type = 'button';
    sh.foot.append(cancel, runBtn);
    var planRes = null;
    runBtn.onclick = function () {
      var instruction = ta.value.trim();
      if (!instruction) { msg.textContent = L('请填写编排指令', 'Enter an instruction'); return; }
      if (!S.cards.length) { msg.textContent = L('画布上还没有机器', 'No machines on canvas'); return; }
      msg.className = 'cv-msg'; msg.textContent = L('AI 生成中…', 'AI planning…');
      result.replaceChildren(); planRes = null;
      runBtn.disabled = true;
      var cards = S.cards.map(function (c) {
        return { id: c.id, name: c.name, group: c.group || '', host: c.host, user: c.user, port: c.port, dir: c.dir, dstDir: c.dstDir, connected: !!c.connected, paths: c.paths || [] };
      });
      api('/api/canvas/ai-plan', { method: 'POST', body: JSON.stringify({ instruction: instruction, cards: cards }) }).then(function (res) {
        runBtn.disabled = false;
        var ids = {};
        S.cards.forEach(function (c) { ids[c.id] = c; });
        var bad = !ids[res.sourceId] || (res.targetIds || []).some(function (id) { return !ids[id] || id === res.sourceId; }) || (res.edges || []).some(function (e) { return !ids[e.from] || !ids[e.to] || e.from === e.to; }) || !(res.edges || []).length;
        if (bad) { msg.textContent = L('AI 返回的方案与当前画布不匹配，请重试', 'AI plan does not match current canvas, please retry'); return; }
        planRes = res;
        msg.textContent = '';
        var modeNames = { endpoint: L('仅终点接收', 'Destinations only'), all: L('沿途全部接收', 'All along route'), selected: L('指定接收点', 'Selected recipients') };
        result.appendChild(el('strong', null, res.name || L('AI 方案', 'AI Plan')));
        result.appendChild(el('div', 'muted', res.reason || ''));
        result.appendChild(el('div', 'cv-route', L('起点：', 'Source: ') + ids[res.sourceId].name));
        result.appendChild(el('div', 'cv-route', L('终点：', 'Targets: ') + (res.targetIds || []).map(function (id) { return ids[id].name; }).join('、')));
        result.appendChild(el('div', 'cv-route', L('接收模式：', 'Mode: ') + (modeNames[res.mode] || res.mode) + ((res.receivers || []).length ? L('；指定接收：', '; receivers: ') + res.receivers.map(function (id) { return ids[id].name; }).join('、') : '')));
        result.appendChild(el('div', 'cv-route', L('连线：', 'Edges: ') + (res.edges || []).map(function (e) { return ids[e.from].name + ' → ' + ids[e.to].name; }).join('；')));
        var applyBtn = el('button', 'btn small primary', L('应用到画布', 'Apply to Canvas')); applyBtn.type = 'button';
        applyBtn.style.marginTop = '8px';
        applyBtn.onclick = function () {
          S.edges = (planRes.edges || []).map(function (e) { return { id: uid('e'), from: e.from, to: e.to, enabled: true }; });
          S.sourceId = planRes.sourceId;
          S.mode = planRes.mode || 'endpoint';
          var tset = {}, rset = {};
          (planRes.targetIds || []).forEach(function (id) { tset[id] = true; });
          (planRes.receivers || []).forEach(function (id) { rset[id] = true; });
          S.cards.forEach(function (c) {
            c.isTarget = !!tset[c.id] && c.id !== S.sourceId;
            c.receive = !!rset[c.id];
          });
          S.linkFrom = null;
          persist(); closeModal(); renderAll();
          setHint(L('已应用 AI 路线：', 'Applied AI plan: ') + (planRes.name || ''));
        };
        result.appendChild(applyBtn);
      }).catch(function (e) {
        runBtn.disabled = false;
        msg.textContent = e.message || L('AI 编排失败', 'AI planning failed');
      });
    };
    openModal(sh.box, true);
    setTimeout(function () { ta.focus(); }, 30);
  }

  // ---------- 开关与初始化 ----------
  function setActive(on) {
    if (!dom.root) return;
    S.active = !!on;
    if (S.active) {
      refreshLinks();
      probeSavedSessions();
      document.body.classList.add('canvas-mode');
      dom.root.classList.remove('hidden');
      renderAll();
    } else {
      closeModal();
      S.linkFrom = null;
      S.selectedEdge = null;
      dom.root.classList.add('hidden');
      document.body.classList.remove('canvas-mode');
      persist();
    }
    var btn = document.getElementById('btnCanvas');
    if (btn) btn.classList.toggle('primary', S.active);
  }

  function init() {
    if (!document.body || document.getElementById('btnCanvas') === null) return;
    loadState();
    buildShell();
    var btn = document.getElementById('btnCanvas');
    btn.addEventListener('click', function () { setActive(!S.active); });
    window.addEventListener('fb-lang-change', function () {
      if (S.active) renderAll();
    });
    // 定时执行已启用的拓扑调度（页面打开期间生效）
    setInterval(tickCanvasSchedules, 15000);
    // 定时刷新会话在线状态（画布激活时）
    setInterval(function () {
      if (!S.active) return;
      var before = S.cards.map(function (c) { return c.connected ? '1' : '0'; }).join('');
      refreshLinks();
      var after = S.cards.map(function (c) { return c.connected ? '1' : '0'; }).join('');
      if (before !== after) renderAll();
    }, 3000);
    updateToolbarText();
    applyView();
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
})();