(function () {
  'use strict';

  // ---------- 远程桌面前端：WebSocket 信令 + WebCodecs H.264 解码 + 键鼠回传 ----------
  var PRESET_LABELS = { smooth: '流畅', balanced: '均衡', sharp: '清晰', fps90: '90fps', fps120: '120fps' };
  var WIN_SIZE_KEY = 'filebridge.rd.windowSize';
  var WIN_POS_KEY = 'filebridge.rd.windowPos';
  var MINI_POS_KEY = 'filebridge.rd.minibarPos';
  var RD_STATE_KEY = 'filebridge.rd.state';
  var WIN_MIN_W = 480;
  var WIN_MIN_H = 320;
  var instances = [];
  var instanceSeq = 0;
  var topZIndex = 60;

  function newRDId() {
    instanceSeq++;
    return 'rd-' + Date.now().toString(36) + '-' + instanceSeq;
  }
  function readRDStates() {
    try {
      var raw = sessionStorage.getItem(RD_STATE_KEY);
      if (!raw) return [];
      var v = JSON.parse(raw);
      var list = Array.isArray(v) ? v : (v && typeof v === 'object' ? [v] : []);
      return list.filter(function (x) { return x && typeof x === 'object'; }).map(function (x, i) {
        if (!x.id) x.id = 'legacy-rd-' + i;
        return x;
      });
    } catch (e) { return []; }
  }
  function writeRDStates(list) {
    try { sessionStorage.setItem(RD_STATE_KEY, JSON.stringify(list)); } catch (e) { /* 忽略 */ }
  }
  function upsertRDState(rec) {
    if (!rec || !rec.id) return;
    var list = readRDStates();
    var idx = -1;
    for (var i = 0; i < list.length; i++) {
      if (list[i].id === rec.id) { idx = i; break; }
    }
    if (idx >= 0) list[idx] = rec; else list.push(rec);
    writeRDStates(list);
  }
  function removeRDState(id) {
    if (!id) return;
    var list = readRDStates().filter(function (x) { return x.id !== id; });
    if (list.length) writeRDStates(list); else clearRDState();
  }
  function clearRDState() {
    try { sessionStorage.removeItem(RD_STATE_KEY); } catch (e) { /* 忽略 */ }
  }
  function bringToFront(ctrl) {
    if (!ctrl || !ctrl.overlay) return;
    topZIndex++;
    ctrl.overlay.style.zIndex = topZIndex;
  }
  function rdInfoMatches(a, b) {
    if (!a || !b) return false;
    return String(a.host || '') === String(b.host || '') &&
      Number(a.port || 22) === Number(b.port || 22) &&
      String(a.user || '') === String(b.user || '');
  }

  function clamp(v, lo, hi) { return v < lo ? lo : v > hi ? hi : v; }

  function b64ToBytes(b64) {
    var bin = atob(b64);
    var out = new Uint8Array(bin.length);
    for (var i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
    return out;
  }

  async function apiPost(url, body) {
    var res = await fetch(url, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    });
    var data = null;
    try { data = await res.json(); } catch (e) { /* 忽略非 JSON 响应 */ }
    if (!res.ok) {
      var err = new Error((data && data.error) || ('请求失败（HTTP ' + res.status + '）'));
      err.status = res.status;
      err.data = data;
      throw err;
    }
    return data;
  }

  function createSession(ctx, restoreState) {
    var instId = (restoreState && restoreState.id) || ctx.id || newRDId();
    var overlay = document.createElement('div');
    overlay.id = 'rdModal-' + instId;
    overlay.dataset.rdId = instId;
    overlay.className = 'modal-overlay rd-overlay';
    overlay.innerHTML =
      '<div class="rd-shell" data-rd="shell">' +
      '  <div class="rd-head" data-rd="head" title="拖动标题栏可移动窗口">' +
      '    <div class="rd-title">' +
      '      <strong>远程桌面</strong>' +
      '      <span class="rd-target" data-rd="target"></span>' +
      '      <span class="rd-state rd-readonly" data-rd="state">只读画面</span>' +
      '      <span class="rd-transport" data-rd="transport">SSH 中继</span>' +
      '    </div>' +
      '    <div class="rd-tools">' +
      '      <label class="rd-field">画质' +
      '        <select data-rd="quality">' +
      '          <option value="smooth">流畅</option>' +
      '          <option value="balanced" selected>均衡</option>' +
      '          <option value="sharp">清晰</option>' +
      '          <option value="fps90">高刷 90fps（Linux）</option>' +
      '          <option value="fps120">高刷 120fps（Linux）</option>' +
      '        </select>' +
      '      </label>' +
      '      <button class="btn small" data-rd="clipBtn" title="与本机同步远端文本剪贴板（需控制权限）">剪贴板</button>' +
      '      <button class="btn small" data-rd="statsBtn" title="显示或隐藏性能指标">性能</button>' +
      '      <button class="btn small" data-rd="reconnect" title="重新建立远程桌面连接">重连</button>' +
      '      <button class="btn small" data-rd="minimize" title="最小化到右下角（保持连接与画面）">最小化</button>' +
      '      <button class="btn small" data-rd="tidy" title="将所有远程桌面统一最小化并排列到右下角">整理</button>' +
      '      <button class="btn small" data-rd="fullscreen" title="全屏显示远程桌面">全屏</button>' +
      '      <button class="btn small primary" data-rd="control" title="申请鼠标键盘控制权限">申请控制</button>' +
      '      <button class="btn small danger" data-rd="close" title="断开远程桌面">断开</button>' +
      '    </div>' +
      '  </div>' +
      '  <div class="rd-stage" data-rd="stage">' +
      '    <div class="rd-viewport" data-rd="viewport">' +
      '      <video class="rd-video hidden" data-rd="video" muted playsinline autoplay></video>' +
      '      <canvas class="rd-canvas" data-rd="canvas" tabindex="0"></canvas>' +
      '    </div>' +
      '    <div class="rd-msg" data-rd="msg">正在准备远端组件…</div>' +
      '    <div class="rd-stats hidden" data-rd="stats"></div>' +
      '    <div class="rd-toast hidden" data-rd="toast"></div>' +
      '    <div class="rd-hint" data-rd="hint">只读模式：正在查看远端画面</div>' +
      '  </div>' +
      '  <div class="rd-clip-panel hidden" data-rd="clipPanel">' +
      '    <div class="rd-clip-head"><strong>剪贴板同步</strong><span class="rd-spacer"></span><button class="btn small" data-rd="clipClose">收起</button></div>' +
      '    <label class="rd-clip-auto"><input type="checkbox" data-rd="clipAuto"> 自动双向同步（控制中生效）</label>' +
      '    <div class="rd-clip-actions">' +
      '      <button class="btn small primary" data-rd="clipSend">发送本机剪贴板</button>' +
      '      <button class="btn small" data-rd="clipGet">读取远端剪贴板</button>' +
      '    </div>' +
      '    <textarea class="rd-clip-text" data-rd="clipText" rows="3" spellcheck="false" placeholder="远端剪贴板文本会显示在这里；也可在此粘贴文本后点击发送"></textarea>' +
      '    <div class="rd-clip-status" data-rd="clipStatus">仅支持文本；需先在被控端允许控制</div>' +
      '  </div>' +
      '  <div class="rd-resize-handle" data-rd="resize" title="拖动调整窗口大小"></div>' +
      '</div>' +
      '<div class="rd-minibar hidden" data-rd="minibar" title="按住拖动可移动，点击恢复窗口">' +
      '  <span class="rd-minibar-dot" data-rd="miniDot"></span>' +
      '  <span class="rd-minibar-title" data-rd="miniTitle">远程桌面</span>' +
      '  <span class="rd-state rd-readonly rd-minibar-state" data-rd="miniState">只读画面</span>' +
      '  <span class="rd-transport" data-rd="miniTransport">SSH 中继</span>' +
      '  <button class="btn small" data-rd="miniTidy" title="将所有远程桌面状态条整齐排列到右下角">整理</button>' +
      '  <button class="btn small" data-rd="miniReconnect" title="重新建立远程桌面连接">重连</button>' +
      '  <button class="btn small primary" data-rd="miniRestore">恢复</button>' +
      '  <button class="btn small danger" data-rd="miniClose">断开</button>' +
      '</div>';
    document.body.appendChild(overlay);

    var refs = {};
    overlay.querySelectorAll('[data-rd]').forEach(function (el) { refs[el.dataset.rd] = el; });
    refs.target.textContent = (ctx.side === 'A' ? '左侧' : '右侧') +
      (ctx.info ? ' · ' + ctx.info.user + '@' + ctx.info.host + ':' + ctx.info.port : '');

    var state = {
      id: instId,
      destroyed: false,
      reconnecting: false,
      ws: null,
      decoder: null,
      lastConfig: null,
      jpegMode: false,
      jpegBusy: false,
      jpegPending: null,
      pointerMovePending: null,
      pointerMoveTimer: null,
      lastPointerMoveSent: 0,
      videoW: 0,
      videoH: 0,
      expectedW: 0,
      expectedH: 0,
      control: 'readonly',
      preset: 'balanced',
      hasFrame: false,
      fatal: false,
      rtt: 0,
      screen: null,
      agentStats: null,
      encoder: '',
      transport: 'relay',
      rtc: null,
      rtcDisabled: false,
      inputReliable: false,
      rtcGotFrame: false,
      rtcRtt: 0,
      icePath: '',
      clipAuto: false,
      clipboardSupported: false,
      p2pLastTotal: 0,
      p2pLastDrop: 0,
      p2pLastAt: 0,
      minimized: false,
      winSize: null,
      winOffX: 0,
      winOffY: 0,
      pendingQuality: '',
      pendingClipAuto: false,
      miniPos: null,
      pendingMiniPos: null,
      miniDragMovedUntil: 0,
      // 统计
      rxBytes: 0,
      drawnFrames: 0,
      rxBytesTotal: 0,
      statAt: performance.now(),
      statDrawn: 0,
      statBytes: 0,
      // 延迟统计：帧到达浏览器到绘制完成的本地耗时样本（最近 60 帧，毫秒）
      frameLat: [],
      staleDrops: 0,
      queueDrops: 0,
      recvAt: new Map(),
      rtcJitter: 0,
      rtcKbps: 0,
      rtcLastBytes: -1,
      rtcLastBytesAt: 0,
      // 交互
      mouseDown: new Set(),
      wheelAccX: 0,
      wheelAccY: 0,
      // 定时器
      pingTimer: null,
      restoreTimer: null,
      statsTimer: null,
      statsValues: null,
      toastTimer: null,
      ro: null,
      lastResync: 0,
    };

    var cx = refs.canvas.getContext('2d', { alpha: false });

    // 刷新恢复：应用上次的界面偏好（保持连接状态由外部恢复流程重建）
    if (restoreState) {
      if (restoreState.clipAuto) {
        state.clipAuto = true;
        refs.clipAuto.checked = true;
        state.pendingClipAuto = true;
      }
      if (restoreState.statsVisible) refs.stats.classList.remove('hidden');
      var savedQ = restoreState.quality || restoreState.preset || '';
      if (PRESET_LABELS[savedQ]) {
        state.preset = savedQ;
        refs.quality.value = savedQ;
        state.pendingQuality = savedQ;
      }
      if (restoreState.miniPos && typeof restoreState.miniPos.left === 'number' && typeof restoreState.miniPos.top === 'number') {
        state.pendingMiniPos = { left: restoreState.miniPos.left, top: restoreState.miniPos.top };
      }
      if (restoreState.minimized) {
        state.minimized = true;
        overlay.classList.add('rd-minimized');
        refs.minibar.classList.remove('hidden');
        restoreMiniBarPos();
      }
    }

    function persistState() {
      if (state.destroyed) return;
      upsertRDState({
        id: state.id,
        side: ctx.side,
        info: ctx.info || null,
        sid: ctx.sid || '',
        preset: state.preset,
        quality: refs.quality ? refs.quality.value : state.preset,
        clipAuto: !!state.clipAuto,
        statsVisible: !refs.stats.classList.contains('hidden'),
        minimized: !!state.minimized,
        winSize: state.winSize ? { w: state.winSize.w, h: state.winSize.h } : null,
        winPos: { x: state.winOffX || 0, y: state.winOffY || 0 },
        miniPos: state.miniPos ? { left: state.miniPos.left, top: state.miniPos.top } : null,
      });
    }

    // ---------- 基础展示 ----------
    function setMsg(text, sticky) {
      if (!text) { hideMsg(); return; }
      refs.msg.textContent = text;
      refs.msg.classList.remove('hidden');
      refs.msg.dataset.sticky = sticky ? '1' : '';
    }
    function hideMsg() {
      if (refs.msg.dataset.sticky === '1') return;
      refs.msg.classList.add('hidden');
    }
    function showToast(text) {
      if (!text) return;
      refs.toast.textContent = text;
      refs.toast.classList.remove('hidden');
      clearTimeout(state.toastTimer);
      state.toastTimer = setTimeout(function () { refs.toast.classList.add('hidden'); }, 2600);
    }
    function fitCanvas() {
      if (!state.videoW || !state.videoH) return;
      var rect = refs.stage.getBoundingClientRect();
      if (rect.width <= 0 || rect.height <= 0) return;
      var scale = Math.min(rect.width / state.videoW, rect.height / state.videoH);
      var w = Math.max(1, Math.floor(state.videoW * scale));
      var h = Math.max(1, Math.floor(state.videoH * scale));
      refs.viewport.style.width = w + 'px';
      refs.viewport.style.height = h + 'px';
    }

    function updateTransportUI() {
      var p2p = state.transport === 'p2p';
      refs.transport.textContent = p2p ? 'P2P 直连' : 'SSH 中继';
      refs.transport.classList.toggle('rd-p2p', p2p);
      updateMiniBar();
    }

    // ---------- 窗口缩放、最小化与恢复 ----------
    function clampWindowSize(w, h) {
      var maxW = Math.max(320, window.innerWidth - 24);
      var maxH = Math.max(240, window.innerHeight - 24);
      var minW = Math.min(WIN_MIN_W, maxW);
      var minH = Math.min(WIN_MIN_H, maxH);
      return {
        w: Math.round(Math.max(minW, Math.min(maxW, w))),
        h: Math.round(Math.max(minH, Math.min(maxH, h))),
      };
    }

    function applyWindowSize(w, h, save) {
      var s = clampWindowSize(w, h);
      refs.shell.style.width = s.w + 'px';
      refs.shell.style.height = s.h + 'px';
      state.winSize = s;
      if (save && instances.length <= 1) {
        try { localStorage.setItem(WIN_SIZE_KEY, JSON.stringify(s)); } catch (e) { /* 忽略 */ }
      }
      fitCanvas();
    }

    // ---------- 窗口自由拖动与最小化条拖动 ----------
    function clampWindowOffset(offX, offY) {
      var rect = refs.shell.getBoundingClientRect();
      if (!rect.width || !rect.height) return { x: offX, y: offY };
      var curX = state.winOffX || 0;
      var curY = state.winOffY || 0;
      var baseLeft = rect.left - curX;
      var baseTop = rect.top - curY;
      var pad = 8;
      var minX = pad - baseLeft;
      var maxX = window.innerWidth - pad - baseLeft - rect.width;
      if (maxX < minX) maxX = minX;
      var minY = pad - baseTop;
      var maxY = window.innerHeight - pad - baseTop - rect.height;
      if (maxY < minY) maxY = minY;
      return { x: clamp(offX, minX, maxX), y: clamp(offY, minY, maxY) };
    }

    function applyWindowOffset(offX, offY, save) {
      var c = clampWindowOffset(offX, offY);
      state.winOffX = c.x;
      state.winOffY = c.y;
      refs.shell.style.transform = 'translate(' + c.x + 'px,' + c.y + 'px)';
      if (save && instances.length <= 1) {
        try { localStorage.setItem(WIN_POS_KEY, JSON.stringify({ x: c.x, y: c.y })); } catch (e) { /* 忽略 */ }
      }
    }

    function clampMiniBarPos(left, top) {
      var rect = refs.minibar.getBoundingClientRect();
      if (!rect.width || !rect.height) return { left: left, top: top };
      var pad = 6;
      var maxL = Math.max(pad, window.innerWidth - rect.width - pad);
      var maxT = Math.max(pad, window.innerHeight - rect.height - pad);
      return { left: clamp(left, pad, maxL), top: clamp(top, pad, maxT) };
    }

    function applyMiniBarPos(left, top, save) {
      var p = clampMiniBarPos(left, top);
      state.miniPos = p;
      refs.minibar.style.left = p.left + 'px';
      refs.minibar.style.top = p.top + 'px';
      refs.minibar.style.right = 'auto';
      refs.minibar.style.bottom = 'auto';
      if (save && instances.length <= 1) {
        try { localStorage.setItem(MINI_POS_KEY, JSON.stringify(p)); } catch (e) { /* 忽略 */ }
      }
    }

    function stackDefaultMiniBar() {
      var slot = 0;
      document.querySelectorAll('.rd-overlay.rd-minimized [data-rd="minibar"]').forEach(function (el) {
        if (el !== refs.minibar && !el.classList.contains('hidden')) slot++;
      });
      if (slot === 0) return;
      var rect = refs.minibar.getBoundingClientRect();
      if (!rect.width || !rect.height) return;
      var left = window.innerWidth - 16 - rect.width;
      var top = window.innerHeight - 64 - rect.height - slot * (rect.height + 8);
      applyMiniBarPos(left, top, false);
    }

    function restoreMiniBarPos() {
      if (state.pendingMiniPos) {
        applyMiniBarPos(state.pendingMiniPos.left, state.pendingMiniPos.top, false);
        return;
      }
      if (state.miniPos) {
        applyMiniBarPos(state.miniPos.left, state.miniPos.top, false);
        return;
      }
      if (!restoreState && !instances.length) {
        try {
          var saved = JSON.parse(localStorage.getItem(MINI_POS_KEY) || 'null');
          if (saved && typeof saved.left === 'number' && typeof saved.top === 'number') {
            applyMiniBarPos(saved.left, saved.top, false);
            return;
          }
        } catch (e) { /* 忽略 */ }
      }
      stackDefaultMiniBar();
    }

    function updateMiniBar() {
      if (!refs.minibar) return;
      var side = ctx.side === 'A' ? '左侧' : '右侧';
      refs.miniTitle.textContent = '远程桌面 · ' + side +
        (ctx.info ? ' · ' + ctx.info.user + '@' + ctx.info.host : '');
      var label = '只读画面';
      var cls = 'rd-readonly';
      if (state.control === 'granted') { label = '控制中'; cls = 'rd-granted'; }
      else if (state.control === 'pending') { label = '等待确认…'; cls = 'rd-pending'; }
      else if (state.control === 'disconnected') { label = '已断开'; cls = 'rd-off'; }
      refs.miniState.textContent = label;
      refs.miniState.className = 'rd-state rd-minibar-state ' + cls;
      var p2p = state.transport === 'p2p';
      refs.miniTransport.textContent = p2p ? 'P2P 直连' : 'SSH 中继';
      refs.miniTransport.classList.toggle('rd-p2p', p2p);
      refs.miniDot.className = 'rd-minibar-dot' + (p2p ? ' rd-p2p' : '') +
        (state.control === 'granted' ? ' rd-granted' : '');
    }

    function minimizeWindow() {
      if (state.minimized || state.destroyed) return;
      if (document.fullscreenElement === refs.shell) document.exitFullscreen().catch(function () {});
      // 最小化时释放可能按住的键鼠，但保持控制授权与连接
      if (isGranted()) sendInput({ kind: 'key', action: 'release-all' });
      clearLocalInput();
      refs.clipPanel.classList.add('hidden');
      state.minimized = true;
      clearTimeout(state.restoreTimer);
      overlay.classList.add('rd-minimized');
      resync(true);
      refs.minibar.classList.remove('hidden');
      restoreMiniBarPos();
      updateMiniBar();
      persistState();
    }

    function restoreWindow() {
      if (!state.minimized || state.destroyed) return;
      state.minimized = false;
      if (state.jpegMode) drainJpeg();
      if (!state.fatal && !state.reconnecting && state.ws && state.ws.readyState === 1) {
        // 同档 quality 也会重建编码器，P2P 和中继都需要新的首帧。
        resync(true);
        var ws = state.ws;
        state.restoreTimer = setTimeout(function () {
          if (state.ws === ws && !state.destroyed && !state.minimized && !state.fatal) resync(true);
        }, 4000);
      }
      overlay.classList.remove('rd-minimized');
      refs.minibar.classList.add('hidden');
      applyWindowOffset(state.winOffX || 0, state.winOffY || 0, false);
      persistState();
      fitCanvas();
      if (state.rtc && state.rtc.active) syncRTCVideoSize();
      try {
        var p = refs.video.play();
        if (p && p.catch) p.catch(function () {});
      } catch (e) { /* 忽略 */ }
      setTimeout(fitCanvas, 50);
      setTimeout(fitCanvas, 200);
      try { refs.canvas.focus(); } catch (e) { /* 忽略 */ }
    }

    function onWindowResize() {
      if (state.winSize && !state.minimized) {
        var s = clampWindowSize(state.winSize.w, state.winSize.h);
        if (s.w !== state.winSize.w || s.h !== state.winSize.h) {
          refs.shell.style.width = s.w + 'px';
          refs.shell.style.height = s.h + 'px';
          state.winSize = s;
        }
      }
      if (!state.minimized && state.winSize) applyWindowOffset(state.winOffX || 0, state.winOffY || 0, false);
      if (refs.minibar && !refs.minibar.classList.contains('hidden') && state.miniPos) {
        applyMiniBarPos(state.miniPos.left, state.miniPos.top, false);
      }
      fitCanvas();
    }

    function paintControl(name) {
      if (name !== 'granted' && isGranted()) clearLocalInput();
      if (name === 'disconnected') {
        clearTimeout(state.restoreTimer);
        state.jpegPending = null;
      }
      state.control = name;
      refs.state.className = 'rd-state';
      refs.control.disabled = false;
      refs.control.classList.remove('danger');
      if (name === 'granted') {
        refs.state.textContent = '控制中';
        refs.state.classList.add('rd-granted');
        refs.control.textContent = '释放控制';
        refs.control.classList.add('danger');
        refs.hint.textContent = '控制中：鼠标与键盘已接管远端，点击画面后即可输入';
      } else if (name === 'pending') {
        refs.state.textContent = '等待被控端确认…';
        refs.state.classList.add('rd-pending');
        refs.control.textContent = '等待确认…';
        refs.control.disabled = true;
        refs.hint.textContent = '已发送控制申请，请在被控端电脑上点击“允许控制”';
      } else if (name === 'denied') {
        refs.state.textContent = '只读画面';
        refs.state.classList.add('rd-readonly');
        refs.control.textContent = '重新申请';
        refs.hint.textContent = '只读模式：被控端未允许控制';
      } else if (name === 'disconnected') {
        refs.state.textContent = '已断开';
        refs.state.classList.add('rd-off');
        refs.control.textContent = '申请控制';
        refs.control.disabled = true;
        refs.hint.textContent = '连接已断开';
      } else {
        refs.state.textContent = '只读画面';
        refs.state.classList.add('rd-readonly');
        refs.control.textContent = '申请控制';
        refs.hint.textContent = '只读模式：正在查看远端画面；申请控制并等待被控端确认后可操作';
      }
      updateMiniBar();
      if (name === 'disconnected' && state.minimized) restoreWindow();
    }

    // ---------- 解码 ----------
    function closeDecoder() {
      if (state.decoder) {
        try { state.decoder.close(); } catch (e) { /* 已关闭 */ }
        state.decoder = null;
      }
      if (state.recvAt) state.recvAt.clear();
    }

    function resync(force) {
      var now = Date.now();
      if (!force && now - state.lastResync < 3000) return;
      state.lastResync = now;
      var msg = { type: 'quality', preset: state.pendingQuality || refs.quality.value || state.preset };
      if (state.minimized) msg.action = 'background';
      send(msg);
    }

    function applyAgentPreset(preset) {
      if (!preset || !PRESET_LABELS[preset]) return;
      if (!state.pendingQuality) {
        state.preset = preset;
        refs.quality.value = preset;
        persistState();
      } else if (preset === state.pendingQuality) {
        // 刷新恢复的画质档位已生效
        state.preset = preset;
        refs.quality.value = preset;
        state.pendingQuality = '';
        persistState();
      }
    }

    function configureDecoder(msg) {
      if (!msg || !msg.codec) return;
      if (msg.encoder) state.encoder = msg.encoder;
      if (msg.codec === 'jpeg' || msg.codec === 'image/jpeg') {
        state.jpegMode = true;
        state.jpegBusy = false;
        state.jpegPending = null;
        state.lastConfig = { codec: 'jpeg', width: msg.width, height: msg.height, preset: msg.preset };
        if (msg.width && msg.height) {
          state.videoW = msg.width;
          state.videoH = msg.height;
          state.expectedW = msg.width;
          state.expectedH = msg.height;
          if (refs.canvas.width !== msg.width) refs.canvas.width = msg.width;
          if (refs.canvas.height !== msg.height) refs.canvas.height = msg.height;
          fitCanvas();
        }
        applyAgentPreset(msg.preset);
        closeDecoder();
        return;
      }
      if (!msg.description) return;
      state.jpegMode = false;
      state.jpegBusy = false;
      state.jpegPending = null;
      state.lastConfig = {
        codec: msg.codec,
        description: msg.description,
        width: msg.width,
        height: msg.height,
        preset: msg.preset,
      };
      if (msg.width && msg.height) {
        state.expectedW = msg.width;
        state.expectedH = msg.height;
      }
      applyAgentPreset(msg.preset);
      if (state.rtc && state.rtc.active) {
        // P2P 直连下由浏览器原生 WebRTC 解码，无需再创建 WebCodecs 解码器
        syncRTCVideoSize();
        return;
      }
      closeDecoder();
      try {
        state.decoder = new VideoDecoder({
          output: function (frame) { drawFrame(frame); frame.close(); },
          error: function () {
            if (state.destroyed) return;
            closeDecoder();
            showToast('视频解码异常，正在重新同步…');
            resync(true);
          },
        });
        state.decoder.configure({
          codec: msg.codec,
          description: b64ToBytes(msg.description),
          optimizeForLatency: true,
        });
        if (msg.width && msg.height) {
          state.videoW = msg.width;
          state.videoH = msg.height;
          if (refs.canvas.width !== msg.width) refs.canvas.width = msg.width;
          if (refs.canvas.height !== msg.height) refs.canvas.height = msg.height;
          fitCanvas();
        }
      } catch (err) {
        closeDecoder();
        setMsg('视频解码器初始化失败：' + (err && err.message ? err.message : err), true);
      }
    }

    function noteFrameLatency(t0) {
      if (!t0) return;
      var ms = performance.now() - t0;
      if (ms < 0) return;
      state.frameLat.push(ms);
      if (state.frameLat.length > 60) state.frameLat.shift();
    }

    function latencySummary() {
      var arr = state.frameLat.slice().sort(function (a, b) { return a - b; });
      if (!arr.length) return '';
      var p50 = arr[Math.floor((arr.length - 1) * 0.5)];
      var p95 = arr[Math.floor((arr.length - 1) * 0.95)];
      return 'P50 ' + p50.toFixed(1) + ' / P95 ' + p95.toFixed(1) + ' ms';
    }

    function drawFrame(frame) {
      if (!cx || state.minimized) return;
      var t0 = state.recvAt.get(frame.timestamp);
      if (t0 !== undefined) state.recvAt.delete(frame.timestamp);
      var w = state.videoW || frame.displayWidth || frame.codedWidth || 0;
      var h = state.videoH || frame.displayHeight || frame.codedHeight || 0;
      if (!w || !h) return;
      // 硬件编码器（如 VAAPI）可能把画面补齐到 16 的倍数，这里按配置的显示尺寸裁剪绘制，保证坐标映射准确
      if (state.videoW !== w || state.videoH !== h) {
        state.videoW = w;
        state.videoH = h;
      }
      if (refs.canvas.width !== w || refs.canvas.height !== h) {
        refs.canvas.width = w;
        refs.canvas.height = h;
        fitCanvas();
      }
      var sx = 0, sy = 0;
      var sw = frame.displayWidth || frame.codedWidth || w;
      var sh = frame.displayHeight || frame.codedHeight || h;
      var vr = frame.visibleRect;
      if (vr) { sx = vr.x || 0; sy = vr.y || 0; sw = vr.width || sw; sh = vr.height || sh; }
      if (sw > w) sw = w;
      if (sh > h) sh = h;
      cx.drawImage(frame, sx, sy, sw, sh, 0, 0, w, h);
      noteFrameLatency(t0);
      state.drawnFrames++;
      if (!state.hasFrame) {
        state.hasFrame = true;
        hideMsg();
      }
    }

    // JPEG 模式（Windows 被控端）：异步解码并直接绘制到画布，处理中只保留最新一帧
    function drawJpegBytes(bytes, t0) {
      if (!cx || state.destroyed) return;
      if (state.minimized || state.jpegBusy) {
        state.jpegPending = { bytes: bytes, t0: t0 };
        return;
      }
      state.jpegBusy = true;
      var blob;
      try {
        blob = new Blob([bytes], { type: 'image/jpeg' });
      } catch (err) {
        state.jpegBusy = false;
        return;
      }
      var config = state.lastConfig;
      createImageBitmap(blob).then(function (bmp) {
        if (state.destroyed || !state.jpegMode || config !== state.lastConfig || state.minimized) {
          if (state.minimized && state.jpegMode && config === state.lastConfig && !state.jpegPending) state.jpegPending = { bytes: bytes, t0: t0 };
          if (bmp && bmp.close) bmp.close();
          return;
        }
        // 解码期间已收到更新帧：跳过当前旧帧，交给待处理的最新帧。
        if (state.jpegPending) {
          state.staleDrops++;
          if (bmp && bmp.close) bmp.close();
          return;
        }
        var w = state.videoW || bmp.width;
        var h = state.videoH || bmp.height;
        if (w && h) {
          if (refs.canvas.width !== w || refs.canvas.height !== h) {
            refs.canvas.width = w;
            refs.canvas.height = h;
            fitCanvas();
          }
          cx.drawImage(bmp, 0, 0, w, h);
          noteFrameLatency(t0);
          state.drawnFrames++;
          if (!state.hasFrame) {
            state.hasFrame = true;
            hideMsg();
          }
        }
        if (bmp && bmp.close) bmp.close();
      }).catch(function () {
        if (state.jpegMode && !state.destroyed && config === state.lastConfig) resync(true);
      }).then(function () {
        if (config !== state.lastConfig) return;
        state.jpegBusy = false;
        drainJpeg();
      });
    }

    function drainJpeg() {
      if (state.minimized || state.jpegBusy || !state.jpegPending || state.destroyed) return;
      var next = state.jpegPending;
      state.jpegPending = null;
      drawJpegBytes(next.bytes, next.t0);
    }

    function handleBinary(ab) {
      if (state.rtc && state.rtc.active) return; // 已走 P2P 直连
      if (ab.byteLength < 9) return;
      var now = performance.now();
      state.rxBytesTotal += ab.byteLength;
      if (state.jpegMode) {
        drawJpegBytes(new Uint8Array(ab, 9), now);
        return;
      }
      var view = new DataView(ab);
      var flags = view.getUint8(0);
      var isKey = (flags & 1) === 1;
      var pts = Number(view.getBigUint64(1));
      if (state.minimized && !isKey) {
        // 丢帧后参考链已中断，沿用关键帧重建路径，隐藏期间不反复请求同步。
        if (state.decoder) closeDecoder();
        return;
      }
      if (!state.decoder || state.decoder.state !== 'configured') {
        if (!isKey) {
          // 解码器已重置：等待下一个关键帧再恢复解码
          resync(false);
          return;
        }
        if (!state.lastConfig) { resync(true); return; }
        configureDecoder(state.lastConfig);
        if (!state.decoder) return;
      }
      // 解码队列严重积压时才丢弃非关键帧并重置解码器；阈值过低会在软件解码时频繁重置反而卡顿
      if (state.decoder.decodeQueueSize > 12 && !isKey) {
        state.queueDrops++;
        closeDecoder();
        resync(false);
        return;
      }
      if (pts > 0) {
        state.recvAt.set(pts, now);
        if (state.recvAt.size > 120) {
          var oldest = state.recvAt.keys().next().value;
          state.recvAt.delete(oldest);
        }
      }
      var data = new Uint8Array(ab, 9);
      try {
        state.decoder.decode(new EncodedVideoChunk({
          type: isKey ? 'key' : 'delta',
          timestamp: pts,
          data: data,
        }));
      } catch (err) {
        closeDecoder();
        resync(true);
      }
    }

    // ---------- WebRTC P2P 直连（视频 UDP 直传 + DataChannel 输入） ----------
    function stopRTC(sendClose) {
      var rtc = state.rtc;
      state.rtc = null;
      if (!rtc) return;
      if (rtc.fallbackTimer) { clearTimeout(rtc.fallbackTimer); rtc.fallbackTimer = 0; }
      if (rtc.discTimer) { clearTimeout(rtc.discTimer); rtc.discTimer = 0; }
      if (sendClose) send({ type: 'rtc', action: 'close' });
      try { if (rtc.dc) rtc.dc.close(); } catch (e) { /* 忽略 */ }
      try { if (rtc.dcCtrl) rtc.dcCtrl.close(); } catch (e) { /* 忽略 */ }
      try { if (rtc.pc) rtc.pc.close(); } catch (e) { /* 忽略 */ }
      try { refs.video.pause(); } catch (e) { /* 忽略 */ }
      try { refs.video.srcObject = null; } catch (e) { /* 忽略 */ }
      refs.video.classList.add('hidden');
      refs.viewport.classList.remove('rd-rtc');
      state.transport = 'relay';
      updateTransportUI();
    }

    function fallbackFromRTC(reason) {
      if (state.destroyed || state.fatal) return;
      if (!state.rtc) return;
      stopRTC(true);
      state.rtcDisabled = true;
      state.transport = 'relay';
      updateTransportUI();
      state.hasFrame = false;
      closeDecoder();
      setMsg('正在切换 SSH 中继模式…');
      showToast(reason || 'P2P 直连不可用，已切换中继模式');
      resync(true);
    }

    // syncRTCVideoSize 按配置的显示尺寸布局，并裁掉硬件编码补齐到 16 倍数的边缘区域
    function syncRTCVideoSize() {
      var rtc = state.rtc;
      if (!rtc || !rtc.active) return;
      var vw = refs.video.videoWidth;
      var vh = refs.video.videoHeight;
      if (!vw || !vh) return;
      var ew = state.expectedW || vw;
      var eh = state.expectedH || vh;
      state.videoW = ew;
      state.videoH = eh;
      refs.canvas.width = ew;
      refs.canvas.height = eh;
      refs.video.style.width = vw > ew ? ((vw / ew) * 100) + '%' : '100%';
      refs.video.style.height = vh > eh ? ((vh / eh) * 100) + '%' : '100%';
      fitCanvas();
      state.hasFrame = true;
      hideMsg();
    }

    function startVideoFrameCounting(rtc) {
      if (!refs.video.requestVideoFrameCallback) return;
      function onFrame() {
        if (state.rtc !== rtc || !rtc.active) return;
        state.drawnFrames++;
        state.rtcGotFrame = true;
        var vw = refs.video.videoWidth;
        var vh = refs.video.videoHeight;
        if (vw && vh && (vw !== rtc.vw || vh !== rtc.vh ||
            state.expectedW !== state.videoW || state.expectedH !== state.videoH)) {
          rtc.vw = vw;
          rtc.vh = vh;
          syncRTCVideoSize();
        }
        if (!state.hasFrame) {
          state.hasFrame = true;
          hideMsg();
        }
        refs.video.requestVideoFrameCallback(onFrame);
      }
      refs.video.requestVideoFrameCallback(onFrame);
    }

    function activateRTCVideo(rtc) {
      if (state.rtc !== rtc || rtc.active) return;
      rtc.active = true;
      state.transport = 'p2p';
      updateTransportUI();
      state.hasFrame = false;
      state.rtcGotFrame = false;
      state.p2pLastTotal = 0;
      state.p2pLastDrop = 0;
      state.p2pLastAt = performance.now();
      state.rtcKbps = 0;
      state.rtcLastBytes = -1;
      state.rtcLastBytesAt = 0;
      refs.viewport.classList.add('rd-rtc');
      closeDecoder();
      startVideoFrameCounting(rtc);
      refs.video.onloadedmetadata = function () { if (state.rtc === rtc && rtc.active) syncRTCVideoSize(); };
      if (refs.video.videoWidth) syncRTCVideoSize();
      setTimeout(function () {
        if (state.rtc === rtc && rtc.active && !state.rtcGotFrame && !refs.video.videoWidth) {
          fallbackFromRTC('P2P 视频解码未就绪，已切换中继模式');
        }
      }, 1800);
      showToast('已启用 P2P 直连（UDP）');
    }

    function startRTC() {
      if (state.rtcDisabled || state.rtc || typeof RTCPeerConnection === 'undefined') return;
      var pc;
      try {
        var iceServers = (state.prep && state.prep.iceServers) || [];
        var forceRelay = /[?&]rd_relay=1/.test(location.search);
        pc = new RTCPeerConnection({
          iceServers: iceServers,
          iceTransportPolicy: forceRelay ? 'relay' : 'all',
        });
      } catch (e) {
        state.rtcDisabled = true;
        return;
      }
      var rtc = { pc: pc, dc: null, dcCtrl: null, active: false, connected: false, fallbackTimer: 0, discTimer: 0, offerSent: false, pendingCandidates: [] };
      state.rtc = rtc;
      // 被控端支持时：鼠标移动走不可靠无序通道，按键/按钮/滚轮走可靠有序通道；旧版被控端保持单通道有序。
      var inputReliable = state.inputReliable === true;
      try { rtc.dc = pc.createDataChannel('input', inputReliable ? { ordered: false, maxRetransmits: 0 } : { ordered: true }); } catch (e) { rtc.dc = null; }
      if (inputReliable) {
        try { rtc.dcCtrl = pc.createDataChannel('input-reliable', { ordered: true }); } catch (e) { rtc.dcCtrl = null; }
      }
      pc.addTransceiver('video', { direction: 'recvonly' });
      pc.onicecandidate = function (e) {
        if (state.rtc !== rtc || !e.candidate) return;
        var c = e.candidate.toJSON();
        if (!rtc.offerSent) rtc.pendingCandidates.push(c);
        else send({ type: 'rtc', action: 'candidate', candidate: c });
      };
      pc.ontrack = function (e) {
        if (state.rtc !== rtc) return;
        var stream = (e.streams && e.streams[0]) ? e.streams[0] : new MediaStream([e.track]);
        refs.video.srcObject = stream;
        refs.video.muted = true;
        refs.video.classList.remove('hidden');
        try { var p = refs.video.play(); if (p && p.catch) p.catch(function () {}); } catch (err) { /* 忽略 */ }
        try {
          var rcv = e.receiver;
          if (rcv) {
            rcv.jitterBufferTarget = 0;
            if ('playoutDelayHint' in rcv) rcv.playoutDelayHint = 0;
          }
        } catch (err) { /* 忽略 */ }
      };
      if (rtc.dc) {
        rtc.dc.onopen = function () { if (state.rtc === rtc) rtc.dcOpen = true; };
        rtc.dc.onclose = function () { if (state.rtc === rtc) rtc.dcOpen = false; };
      }
      if (rtc.dcCtrl) {
        rtc.dcCtrl.onopen = function () { if (state.rtc === rtc) rtc.dcCtrlOpen = true; };
        rtc.dcCtrl.onclose = function () { if (state.rtc === rtc) rtc.dcCtrlOpen = false; };
      }
      pc.onconnectionstatechange = function () {
        if (state.fatal || state.destroyed || state.rtc !== rtc) return;
        var st = pc.connectionState;
        if (st === 'connected') {
          rtc.connected = true;
          if (rtc.fallbackTimer) { clearTimeout(rtc.fallbackTimer); rtc.fallbackTimer = 0; }
          if (rtc.discTimer) { clearTimeout(rtc.discTimer); rtc.discTimer = 0; }
          activateRTCVideo(rtc);
        } else if (st === 'failed' || st === 'closed') {
          fallbackFromRTC('P2P 直连失败，已切换中继模式');
        } else if (st === 'disconnected') {
          if (rtc.discTimer) clearTimeout(rtc.discTimer);
          rtc.discTimer = setTimeout(function () {
            if (state.rtc === rtc && pc.connectionState !== 'connected') {
              fallbackFromRTC('P2P 连接中断，已切换中继模式');
            }
          }, 2000);
        }
      };
      rtc.fallbackTimer = setTimeout(function () {
        if (state.rtc === rtc && !rtc.connected) fallbackFromRTC('P2P 建连超时，已切换中继模式');
      }, 5000);
      pc.createOffer().then(function (offer) {
        if (state.rtc !== rtc) return null;
        return pc.setLocalDescription(offer).then(function () { return offer; });
      }).then(function (offer) {
        if (!offer || state.rtc !== rtc) return;
        rtc.offerSent = true;
        send({ type: 'rtc', action: 'offer', sdp: { type: 'offer', sdp: offer.sdp } });
        rtc.pendingCandidates.forEach(function (c) { send({ type: 'rtc', action: 'candidate', candidate: c }); });
        rtc.pendingCandidates = [];
      }).catch(function () {
        if (state.rtc === rtc) fallbackFromRTC('WebRTC 初始化失败，继续使用中继模式');
      });
    }

    function handleRTCSignal(msg) {
      var rtc = state.rtc;
      if (msg.action === 'answer') {
        if (!rtc || !msg.sdp) return;
        rtc.pc.setRemoteDescription(msg.sdp).catch(function () {
          if (state.rtc === rtc) fallbackFromRTC('WebRTC 协商失败，继续使用中继模式');
        });
      } else if (msg.action === 'candidate') {
        if (!rtc || !msg.candidate) return;
        rtc.pc.addIceCandidate(msg.candidate).catch(function () {});
      } else if (msg.action === 'state') {
        if (msg.state === 'failed' && rtc) fallbackFromRTC('被控端 WebRTC 异常，已切换中继模式');
      }
    }

    // ---------- WebSocket 收发 ----------
    function send(obj) {
      if (state.ws && state.ws.readyState === 1) {
        try { state.ws.send(JSON.stringify(obj)); } catch (e) { /* 连接已断开 */ }
      }
    }
    function sendInput(obj) {
      // 按键、滚轮和按钮事件不能越过尚未发送的移动。
      if (state.pointerMovePending) flushPointerMove();
      var msg = Object.assign({ type: 'input' }, obj);
      var rtc = state.rtc;
      if (rtc && rtc.active) {
        var dc = null;
        if (state.inputReliable) {
          var isMove = obj.kind === 'mouse' && obj.action === 'move';
          dc = isMove
            ? (rtc.dc && rtc.dc.readyState === 'open' ? rtc.dc : null)
            : (rtc.dcCtrl && rtc.dcCtrl.readyState === 'open' ? rtc.dcCtrl : null);
        } else if (rtc.dc && rtc.dc.readyState === 'open') {
          dc = rtc.dc;
        }
        if (dc) {
          try { dc.send(JSON.stringify(msg)); return; } catch (e) { /* 退回 WebSocket */ }
        }
      }
      send(msg);
    }

    function handleText(raw) {
      var msg;
      try { msg = JSON.parse(raw); } catch (e) { return; }
      if (!msg || !msg.type) return;
      switch (msg.type) {
        case 'ready':
          state.screen = { width: msg.screenWidth, height: msg.screenHeight, display: msg.display };
          if (msg.encoder) state.encoder = msg.encoder;
          if (msg.clipboard) state.clipboardSupported = true;
          state.inputReliable = msg.inputReliable === true;
          if (msg.rtcSupported) startRTC();
          else state.rtcDisabled = true;
          break;
        case 'clipboard':
          handleClipboardMsg(msg);
          break;
        case 'config':
          if (!msg.background && msg.preset === state.preset) clearTimeout(state.restoreTimer);
          configureDecoder(msg);
          break;
        case 'stats':
          state.agentStats = msg;
          if (msg.encoder) state.encoder = msg.encoder;
          break;
        case 'rtc':
          handleRTCSignal(msg);
          break;
        case 'control':
          handleControlState(msg);
          break;
        case 'notice':
          showToast(msg.message || '');
          break;
        case 'error':
          state.fatal = true;
          stopRTC(false);
          paintControl('disconnected');
          closeDecoder();
          setMsg('远端桌面错误：' + (msg.message || '未知错误'), true);
          break;
        case 'pong':
          if (typeof msg.t === 'number') state.rtt = Math.max(0, performance.now() - msg.t);
          break;
      }
    }

    function handleControlState(msg) {
      if (msg.state === 'pending') {
        paintControl('pending');
        showToast('等待被控端确认控制请求…');
      } else if (msg.state === 'granted') {
        paintControl('granted');
        showToast('已获得控制权限');
        try { refs.canvas.focus(); } catch (e) { /* 忽略 */ }
      } else if (msg.state === 'denied') {
        paintControl('denied');
        showToast(msg.message || '被控端拒绝了控制请求');
      } else if (msg.state === 'released') {
        clearLocalInput();
        paintControl('released');
        showToast(msg.message || '已释放控制');
      } else if (msg.state === 'readonly') {
        paintControl('readonly');
      }
    }

    async function reconnect() {
      if (state.destroyed || state.reconnecting) return;
      state.reconnecting = true;
      refs.reconnect.disabled = true;
      refs.reconnect.textContent = '重连中…';
      setMsg('正在重新连接远程桌面…');
      paintControl('disconnected');
      clearLocalInput();
      clearTimers();
      stopRTC(true);
      closeDecoder();
      state.fatal = false;
      state.hasFrame = false;
      state.jpegMode = false;
      state.jpegBusy = false;
      state.jpegPending = null;
      if (state.ws) {
        try { state.ws.close(); } catch (e) { /* 已断开 */ }
        state.ws = null;
      }
      try {
        var prep = await apiPost('/api/rd/prepare', { sid: ctx.sid });
        if (state.destroyed) return;
        state.prep = prep;
        state.rtcDisabled = false;
        connectWS();
        state.statsTimer = setInterval(renderStats, 1000);
        showToast('远程桌面正在重连…');
      } catch (err) {
        if (state.destroyed) return;
        paintControl('disconnected');
        setMsg('重连失败：' + (err && err.message ? err.message : err), true);
        showToast('远程桌面重连失败');
      } finally {
        if (!state.destroyed) {
          state.reconnecting = false;
          refs.reconnect.disabled = false;
          refs.reconnect.textContent = '重连';
        }
      }
    }

    function connectWS() {
      var proto = location.protocol === 'https:' ? 'wss://' : 'ws://';
      var ws;
      try {
        ws = new WebSocket(proto + location.host + '/api/rd/ws?sid=' + encodeURIComponent(ctx.sid));
      } catch (err) {
        paintControl('disconnected');
        setMsg('无法建立远程桌面连接：' + (err && err.message ? err.message : err), true);
        return;
      }
      ws.binaryType = 'arraybuffer';
      state.ws = ws;
      ws.onopen = function () {
        if (state.destroyed || state.ws !== ws) return;
        setMsg('已连接远端，等待画面…');
        // 每个窗口独享一个 Agent，重连和刷新时一次下发档位与最小化状态。
        state.pendingQuality = state.preset;
        if (state.minimized || state.preset !== 'balanced') resync(true);
        if (state.pendingClipAuto) {
          send({ type: 'clipboard', action: 'auto', enabled: true });
          state.pendingClipAuto = false;
        }
        state.pingTimer = setInterval(function () {
          if (state.ws && state.ws.readyState === 1) send({ type: 'ping', t: performance.now() });
        }, 2000);
      };
      ws.onmessage = function (ev) {
        if (state.destroyed || state.ws !== ws) return;
        if (typeof ev.data === 'string') handleText(ev.data);
        else if (ev.data instanceof ArrayBuffer) handleBinary(ev.data);
      };
      ws.onerror = function () {
        if (state.destroyed || state.ws !== ws) return;
        if (!state.hasFrame) setMsg('远程桌面连接出错，请检查网络或远端环境', false);
      };
      ws.onclose = function () {
        if (state.destroyed || state.ws !== ws) return;
        clearInterval(state.pingTimer);
        state.pingTimer = null;
        stopRTC(false);
        closeDecoder();
        paintControl('disconnected');
        if (!state.fatal) setMsg('连接已断开', true);
      };
    }

    // ---------- 输入事件 ----------
    function isGranted() { return state.control === 'granted'; }

    function normXY(e) {
      var rect = refs.canvas.getBoundingClientRect();
      if (rect.width <= 0 || rect.height <= 0) return null;
      return {
        x: clamp((e.clientX - rect.left) / rect.width, 0, 1),
        y: clamp((e.clientY - rect.top) / rect.height, 0, 1),
      };
    }

    function clearPointerMove() {
      if (state.pointerMoveTimer !== null) clearTimeout(state.pointerMoveTimer);
      state.pointerMoveTimer = null;
      state.pointerMovePending = null;
    }

    function flushPointerMove() {
      var p = state.pointerMovePending;
      clearPointerMove();
      if (p && isGranted() && !state.destroyed && !state.minimized) {
        state.lastPointerMoveSent = performance.now();
        sendInput({ kind: 'mouse', action: 'move', x: p.x, y: p.y });
      }
    }

    function clearLocalInput() {
      clearPointerMove();
      state.lastPointerMoveSent = 0;
      state.mouseDown.clear();
      state.wheelAccX = 0;
      state.wheelAccY = 0;
    }

    function onPointerMove(e) {
      e.stopPropagation();
      if (!isGranted()) return;
      var p = normXY(e);
      if (!p) return;
      // 窗口节流 + 尾部补发：首个移动立即发出，后续只保留末坐标并按窗口到期发送，避免连续移动推迟或后台 rAF 暂停。
      state.pointerMovePending = p;
      if (document.hidden) { flushPointerMove(); return; }
      if (state.pointerMoveTimer !== null) return;
      var rtc = state.rtc;
      var channel = rtc && rtc.active && rtc.dc && rtc.dc.readyState === 'open' ? rtc.dc : state.ws;
      var interval = channel && channel.bufferedAmount > 65536 ? 40 : 12;
      var elapsed = performance.now() - (state.lastPointerMoveSent || 0);
      if (elapsed >= interval) flushPointerMove();
      else state.pointerMoveTimer = setTimeout(flushPointerMove, Math.max(1, interval - elapsed));
    }

    function onPointerDown(e) {
      e.preventDefault();
      e.stopPropagation();
      try { refs.canvas.focus(); } catch (err) { /* 忽略 */ }
      if (!isGranted()) {
        showToast('只读模式：请先点击“申请控制”并等待被控端确认');
        return;
      }
      var p = normXY(e);
      if (!p) return;
      try { refs.canvas.setPointerCapture(e.pointerId); } catch (err) { /* 忽略 */ }
      state.mouseDown.add(e.button);
      sendInput({ kind: 'mouse', action: 'down', x: p.x, y: p.y, button: e.button });
    }

    function onPointerUp(e) {
      e.preventDefault();
      e.stopPropagation();
      if (!isGranted()) return;
      if (!state.mouseDown.has(e.button)) return;
      state.mouseDown.delete(e.button);
      sendInput({ kind: 'mouse', action: 'up', button: e.button });
    }

    function onWheel(e) {
      e.preventDefault();
      e.stopPropagation();
      if (!isGranted()) return;
      var p = normXY(e) || { x: 0.5, y: 0.5 };
      var unit = e.deltaMode === 1 ? 40 : (e.deltaMode === 2 ? 400 : 1);
      state.wheelAccY += e.deltaY * unit;
      state.wheelAccX += e.deltaX * unit;
      var sy = 0, sx = 0;
      if (Math.abs(state.wheelAccY) >= 60) {
        sy = Math.trunc(state.wheelAccY / 60);
        state.wheelAccY -= sy * 60;
      }
      if (Math.abs(state.wheelAccX) >= 60) {
        sx = Math.trunc(state.wheelAccX / 60);
        state.wheelAccX -= sx * 60;
      }
      if (sy || sx) {
        sendInput({ kind: 'wheel', x: p.x, y: p.y, deltaY: clamp(sy, -10, 10), deltaX: clamp(sx, -10, 10) });
      }
    }

    function onKeyDown(e) {
      if (e.code === 'Escape' && document.fullscreenElement === refs.shell) {
        e.preventDefault();
        e.stopPropagation();
        document.exitFullscreen().catch(function () {});
        return;
      }
      e.stopPropagation();
      if (!isGranted()) return;
      if (!e.code) return;
      e.preventDefault();
      if (e.repeat) return;
      sendInput({ kind: 'key', action: 'down', code: e.code });
    }

    function onKeyUp(e) {
      e.stopPropagation();
      if (!isGranted()) return;
      if (!e.code) return;
      e.preventDefault();
      sendInput({ kind: 'key', action: 'up', code: e.code });
    }

    function onBlur() {
      if (isGranted()) sendInput({ kind: 'key', action: 'release-all' });
      clearLocalInput();
    }

    refs.canvas.addEventListener('pointermove', onPointerMove);
    refs.canvas.addEventListener('pointerdown', onPointerDown);
    refs.canvas.addEventListener('pointerup', onPointerUp);
    refs.canvas.addEventListener('pointercancel', onPointerUp);
    refs.canvas.addEventListener('lostpointercapture', function (e) {
      if (isGranted() && state.mouseDown.has(e.button)) onPointerUp(e);
    });
    refs.canvas.addEventListener('contextmenu', function (e) { e.preventDefault(); e.stopPropagation(); });
    refs.canvas.addEventListener('wheel', onWheel, { passive: false });
    refs.canvas.addEventListener('keydown', onKeyDown, true);
    refs.canvas.addEventListener('keyup', onKeyUp, true);
    refs.canvas.addEventListener('dragstart', function (e) { e.preventDefault(); });
    refs.stage.addEventListener('pointerdown', function (e) {
      if (e.target === refs.stage) { try { refs.canvas.focus(); } catch (err) { /* 忽略 */ } }
    });
    window.addEventListener('blur', onBlur);
    document.addEventListener('visibilitychange', flushPointerMove);

    // ---------- 剪贴板同步（文本） ----------
    function setClipStatus(text) {
      if (text) refs.clipStatus.textContent = text;
    }

    function handleClipboardMsg(msg) {
      if (!msg || !msg.action) return;
      if (msg.action === 'ack') {
        if (msg.ok) {
          setClipStatus(msg.message || '剪贴板已同步');
        } else {
          setClipStatus(msg.message || '剪贴板操作失败');
          showToast(msg.message || '剪贴板操作失败');
        }
        return;
      }
      if (msg.action === 'data' || msg.action === 'change') {
        var text = msg.text || '';
        refs.clipText.value = text;
        var writeLocal = state.clipAuto || msg.action === 'data';
        if (writeLocal && navigator.clipboard && navigator.clipboard.writeText) {
          navigator.clipboard.writeText(text).then(function () {
            setClipStatus(msg.action === 'change' ? '已自动同步远端剪贴板到本机' : '已写入本机剪贴板');
          }).catch(function () {
            setClipStatus('已读取远端剪贴板（' + text.length + ' 字符），浏览器未能自动写入，请手动复制');
          });
        } else {
          setClipStatus('已读取远端剪贴板（' + text.length + ' 字符）');
        }
        if (msg.action === 'change') showToast('远端剪贴板已同步');
      }
    }

    refs.clipBtn.addEventListener('click', function () {
      var showing = !refs.clipPanel.classList.contains('hidden');
      refs.clipPanel.classList.toggle('hidden', showing);
      if (showing) return;
      if (!state.clipboardSupported) {
        setClipStatus('被控端未提供剪贴板组件（需要 python3-gi/GTK），暂不可同步');
      } else if (state.control !== 'granted') {
        setClipStatus('仅支持文本；需先在被控端允许控制');
      } else {
        setClipStatus('仅支持文本；' + (state.clipAuto ? '自动同步已开启' : '可发送/读取剪贴板'));
      }
    });
    refs.clipClose.addEventListener('click', function () { refs.clipPanel.classList.add('hidden'); });

    refs.clipAuto.addEventListener('change', function () {
      state.clipAuto = refs.clipAuto.checked;
      send({ type: 'clipboard', action: 'auto', enabled: state.clipAuto });
      setClipStatus(state.clipAuto ? '自动同步已开启（获得控制后生效）' : '自动同步已关闭');
      persistState();
    });

    refs.clipSend.addEventListener('click', async function () {
      if (state.control !== 'granted') {
        setClipStatus('请先获得控制权限');
        showToast('请先获得控制权限');
        return;
      }
      if (!state.clipboardSupported) {
        setClipStatus('被控端未提供剪贴板组件，无法发送');
        return;
      }
      var text = '';
      try {
        if (navigator.clipboard && navigator.clipboard.readText) text = await navigator.clipboard.readText();
      } catch (e) {
        text = '';
      }
      if (!text && refs.clipText.value) text = refs.clipText.value;
      if (!text) {
        setClipStatus('无法读取本机剪贴板，请在下框粘贴文本后再发送');
        showToast('无法读取本机剪贴板：可在文本框粘贴后发送');
        return;
      }
      setClipStatus('正在发送 ' + text.length + ' 个字符到远端…');
      send({ type: 'clipboard', action: 'set', text: text });
    });

    refs.clipGet.addEventListener('click', function () {
      if (state.control !== 'granted') {
        setClipStatus('请先获得控制权限');
        showToast('请先获得控制权限');
        return;
      }
      if (!state.clipboardSupported) {
        setClipStatus('被控端未提供剪贴板组件，无法读取');
        return;
      }
      setClipStatus('正在读取远端剪贴板…');
      send({ type: 'clipboard', action: 'get' });
    });

    // 浏览器内复制时，自动把复制的文本发送到远端（需开启自动同步且拥有控制权）
    overlay.addEventListener('copy', function (e) {
      if (!state.clipAuto || state.control !== 'granted') return;
      var text = '';
      try {
        if (e.clipboardData) text = e.clipboardData.getData('text/plain');
      } catch (err) { /* 忽略 */ }
      if (!text) {
        var sel = window.getSelection ? window.getSelection() : null;
        text = sel ? String(sel) : '';
      }
      if (text) {
        send({ type: 'clipboard', action: 'set', text: text });
        setClipStatus('已同步本机复制的文本到远端');
      }
    });

    // ---------- 工具栏 ----------
    refs.close.addEventListener('click', function () { destroy(); });
    refs.reconnect.addEventListener('click', function () { reconnect(); });

    refs.control.addEventListener('click', function () {
      if (state.control === 'granted') {
        send({ type: 'control', action: 'release' });
        clearLocalInput();
        showToast('正在释放控制…');
        return;
      }
      if (state.control === 'pending' || state.control === 'disconnected') return;
      send({ type: 'control', action: 'request' });
      paintControl('pending');
    });

    refs.quality.addEventListener('change', function () {
      var preset = refs.quality.value;
      state.preset = preset;
      state.pendingQuality = preset;
      resync(true);
      showToast('正在切换画质：' + (PRESET_LABELS[preset] || preset));
      persistState();
    });

    refs.statsBtn.addEventListener('click', function () {
      refs.stats.classList.toggle('hidden');
      renderStats();
      persistState();
    });

    refs.minimize.addEventListener('click', function () { minimizeWindow(); });
    refs.tidy.addEventListener('click', function () { tidyAllRemoteDesktops(); });
    refs.miniTidy.addEventListener('click', function (e) { e.stopPropagation(); tidyAllRemoteDesktops(); });
    refs.miniReconnect.addEventListener('click', function (e) { e.stopPropagation(); reconnect(); });
    refs.miniRestore.addEventListener('click', function (e) { e.stopPropagation(); restoreWindow(); });
    refs.miniClose.addEventListener('click', function (e) { e.stopPropagation(); destroy(); });
    refs.minibar.addEventListener('click', function (e) {
      if (e.target === refs.miniTidy || e.target === refs.miniReconnect || e.target === refs.miniRestore || e.target === refs.miniClose) return;
      if (Date.now() < (state.miniDragMovedUntil || 0)) return;
      restoreWindow();
    });

    // 拖动最小化状态条到任意位置（位置会记忆到 localStorage）
    refs.minibar.addEventListener('pointerdown', function (e) {
      if (e.button !== 0) return;
      if (e.target instanceof Element && e.target.closest('button')) return;
      var rect = refs.minibar.getBoundingClientRect();
      var startX = e.clientX;
      var startY = e.clientY;
      var startLeft = rect.left;
      var startTop = rect.top;
      var moved = false;
      try { refs.minibar.setPointerCapture(e.pointerId); } catch (err) { /* 忽略 */ }
      function onMove(ev) {
        var dx = ev.clientX - startX;
        var dy = ev.clientY - startY;
        if (!moved && Math.abs(dx) + Math.abs(dy) < 4) return;
        moved = true;
        refs.minibar.classList.add('rd-dragging');
        applyMiniBarPos(startLeft + dx, startTop + dy, false);
      }
      function onUp(ev) {
        refs.minibar.removeEventListener('pointermove', onMove);
        refs.minibar.removeEventListener('pointerup', onUp);
        refs.minibar.removeEventListener('pointercancel', onUp);
        try { refs.minibar.releasePointerCapture(ev.pointerId); } catch (err) { /* 忽略 */ }
        refs.minibar.classList.remove('rd-dragging');
        if (moved && state.miniPos) {
          state.miniDragMovedUntil = Date.now() + 350;
          applyMiniBarPos(state.miniPos.left, state.miniPos.top, true);
          persistState();
        }
      }
      refs.minibar.addEventListener('pointermove', onMove);
      refs.minibar.addEventListener('pointerup', onUp);
      refs.minibar.addEventListener('pointercancel', onUp);
    });

    // 拖动标题栏移动远程桌面窗口，可放到视口任意位置（位置会记忆到 localStorage）
    refs.head.addEventListener('pointerdown', function (e) {
      if (e.button !== 0) return;
      if (state.minimized || document.fullscreenElement === refs.shell) return;
      if (e.target instanceof Element && e.target.closest('button, select, input, textarea, label, a')) return;
      e.preventDefault();
      var startX = e.clientX;
      var startY = e.clientY;
      var startOffX = state.winOffX || 0;
      var startOffY = state.winOffY || 0;
      try { refs.head.setPointerCapture(e.pointerId); } catch (err) { /* 忽略 */ }
      refs.shell.classList.add('rd-dragging');
      function onMove(ev) {
        applyWindowOffset(startOffX + (ev.clientX - startX), startOffY + (ev.clientY - startY), false);
      }
      function onUp(ev) {
        refs.head.removeEventListener('pointermove', onMove);
        refs.head.removeEventListener('pointerup', onUp);
        refs.head.removeEventListener('pointercancel', onUp);
        try { refs.head.releasePointerCapture(ev.pointerId); } catch (err) { /* 忽略 */ }
        refs.shell.classList.remove('rd-dragging');
        applyWindowOffset(state.winOffX || 0, state.winOffY || 0, true);
        persistState();
      }
      refs.head.addEventListener('pointermove', onMove);
      refs.head.addEventListener('pointerup', onUp);
      refs.head.addEventListener('pointercancel', onUp);
    });

    // 拖动左上角手柄调整窗口大小（保持右下角固定，尺寸会记忆到 localStorage）
    refs.resize.addEventListener('pointerdown', function (e) {
      if (e.button !== 0) return;
      e.preventDefault();
      e.stopPropagation();
      var startX = e.clientX;
      var startY = e.clientY;
      var rect = refs.shell.getBoundingClientRect();
      var startW = rect.width;
      var startH = rect.height;
      var startOffX = state.winOffX || 0;
      var startOffY = state.winOffY || 0;
      try { refs.resize.setPointerCapture(e.pointerId); } catch (err) { /* 忽略 */ }
      refs.shell.classList.add('rd-resizing');
      function onMove(ev) {
        var s = clampWindowSize(startW - (ev.clientX - startX), startH - (ev.clientY - startY));
        refs.shell.style.width = s.w + 'px';
        refs.shell.style.height = s.h + 'px';
        state.winSize = s;
        // 窗口在弹窗中居中：通过偏移补偿让右下角固定，左上角手柄跟随鼠标
        applyWindowOffset(startOffX - (s.w - startW) / 2, startOffY - (s.h - startH) / 2, false);
        fitCanvas();
      }
      function onUp(ev) {
        refs.resize.removeEventListener('pointermove', onMove);
        refs.resize.removeEventListener('pointerup', onUp);
        refs.resize.removeEventListener('pointercancel', onUp);
        try { refs.resize.releasePointerCapture(ev.pointerId); } catch (err) { /* 忽略 */ }
        refs.shell.classList.remove('rd-resizing');
        if (state.winSize && instances.length <= 1) {
          try { localStorage.setItem(WIN_SIZE_KEY, JSON.stringify(state.winSize)); } catch (err) { /* 忽略 */ }
        }
        applyWindowOffset(state.winOffX || 0, state.winOffY || 0, true);
        persistState();
        setTimeout(fitCanvas, 0);
      }
      refs.resize.addEventListener('pointermove', onMove);
      refs.resize.addEventListener('pointerup', onUp);
      refs.resize.addEventListener('pointercancel', onUp);
    });

    function onFullscreenChange() {
      var isFs = document.fullscreenElement === refs.shell;
      refs.fullscreen.textContent = isFs ? '退出全屏' : '全屏';
      setTimeout(fitCanvas, 50);
      setTimeout(fitCanvas, 260);
    }
    refs.fullscreen.addEventListener('click', function () {
      if (document.fullscreenElement === refs.shell) {
        document.exitFullscreen().catch(function () {});
      } else {
        refs.shell.requestFullscreen().catch(function () { showToast('浏览器拒绝了全屏请求'); });
      }
    });
    document.addEventListener('fullscreenchange', onFullscreenChange);

    // ---------- 性能面板 ----------
    function renderStats() {
      if (state.minimized || refs.stats.classList.contains('hidden')) return;
      var now = performance.now();
      var dt = Math.max(0.1, (now - state.statAt) / 1000);
      var fps = (state.drawnFrames - state.statDrawn) / dt;
      var kbps = (state.rxBytesTotal - state.statBytes) * 8 / 1000 / dt;
      state.statAt = now;
      state.statDrawn = state.drawnFrames;
      state.statBytes = state.rxBytesTotal;

      var p2p = state.transport === 'p2p';
      if (p2p) {
        try {
          var q = refs.video.getVideoPlaybackQuality ? refs.video.getVideoPlaybackQuality() : null;
          if (q) {
            var total = q.totalVideoFrames || 0;
            var dropped = q.droppedVideoFrames || 0;
            if (!state.p2pLastTotal) {
              state.p2pLastTotal = total;
              state.p2pLastDrop = dropped;
              state.p2pLastAt = now;
              fps = 0;
            } else {
              var pdt = Math.max(0.1, (now - state.p2pLastAt) / 1000);
              // 呈现帧率 = 总解码帧 - 丢帧
              var shown = (total - state.p2pLastTotal) - (dropped - (state.p2pLastDrop || 0));
              fps = Math.max(0, shown) / pdt;
              state.p2pLastTotal = total;
              state.p2pLastDrop = dropped;
              state.p2pLastAt = now;
            }
          }
        } catch (err) { /* 回退到帧回调计数 */ }
      }
      if (p2p && state.rtc && state.rtc.pc && !state.rtc.statsBusy) {
        state.rtc.statsBusy = true;
        var pcRef = state.rtc.pc;
        pcRef.getStats().then(function (report) {
          if (!state.rtc || state.rtc.pc !== pcRef) return;
          state.rtc.statsBusy = false;
          var best = null, inbound = null;
          report.forEach(function (s) {
            if (s.type === 'candidate-pair' && s.state === 'succeeded' && typeof s.currentRoundTripTime === 'number') {
              if (!best || s.nominated) best = s;
            }
            if (s.type === 'inbound-rtp' && (s.kind === 'video' || s.mediaType === 'video') && s.jitterBufferEmittedCount > 0) {
              inbound = s;
            }
          });
          if (best) {
            state.rtcRtt = Math.round(best.currentRoundTripTime * 1000);
            var lc = best.localCandidateId ? report.get(best.localCandidateId) : null;
            var rc = best.remoteCandidateId ? report.get(best.remoteCandidateId) : null;
            if (lc && rc) state.icePath = (lc.candidateType || '?') + ' ↔ ' + (rc.candidateType || '?');
          }
          if (inbound) {
            state.rtcJitter = inbound.jitterBufferDelay / inbound.jitterBufferEmittedCount * 1000;
            if (typeof inbound.bytesReceived === 'number') {
              var tNow = performance.now();
              if (state.rtcLastBytes >= 0 && tNow > state.rtcLastBytesAt) {
                state.rtcKbps = Math.max(0, (inbound.bytesReceived - state.rtcLastBytes) * 8 / 1000 / ((tNow - state.rtcLastBytesAt) / 1000));
              }
              state.rtcLastBytes = inbound.bytesReceived;
              state.rtcLastBytesAt = tNow;
            }
          }
        }).catch(function () { if (state.rtc) state.rtc.statsBusy = false; });
      }
      var rxRow = p2p
        ? (state.rtcKbps ? Math.round(state.rtcKbps) + ' kbps (P2P)' : (state.agentStats ? state.agentStats.kbps + ' kbps (编码端)' : '—'))
        : Math.round(kbps) + ' kbps';
      var rows = [
        ['传输通道', p2p ? 'P2P 直连 (WebRTC/UDP)' : 'SSH 中继 (WebSocket/TCP)'],
        ['ICE 路径', p2p ? (state.icePath || '协商中…') : '—'],
        ['输入通道', (state.rtc && ((state.rtc.dcCtrl && state.rtc.dcCtrl.readyState === 'open') || (!state.inputReliable && state.rtc.dc && state.rtc.dc.readyState === 'open'))) ? 'DataChannel (P2P)' : 'WebSocket'],
        ['编码器', state.encoder || '—'],
        ['画质', (PRESET_LABELS[state.preset] || state.preset || '—')],
        ['分辨率', (state.videoW || '—') + ' × ' + (state.videoH || '—')],
        ['渲染帧率', fps.toFixed(1) + ' fps'],
        ['接收码率', rxRow],
        ['编码端', state.agentStats ? state.agentStats.fps + ' fps / ' + state.agentStats.kbps + ' kbps' : '—'],
        ['丢帧/丢包', state.agentStats ? String(state.agentStats.dropped || 0) + ' / ' + String(state.agentStats.loss || 0) : '—'],
        ['解码队列', p2p ? '原生 WebRTC' : (state.jpegMode ? 'JPEG 直绘' : (state.decoder ? String(state.decoder.decodeQueueSize) : '—'))],
        ['帧处理延迟', p2p ? (state.rtcJitter ? '抖动缓冲 ' + state.rtcJitter.toFixed(1) + ' ms' : '—') : (latencySummary() || '—')],
        ['丢旧帧', (state.staleDrops || state.queueDrops) ? (state.staleDrops + ' 过期 / ' + state.queueDrops + ' 积压') : '0'],
        ['网络往返', p2p ? (state.rtcRtt ? state.rtcRtt + ' ms (P2P)' : '—') : (state.rtt ? Math.round(state.rtt) + ' ms (WS)' : '—')],
        ['远端显示', state.screen ? state.screen.display + ' · ' + state.screen.width + '×' + state.screen.height : '—'],
      ];
      if (!state.statsValues) {
        refs.stats.textContent = '';
        state.statsValues = rows.map(function (r) {
          var row = document.createElement('div');
          row.className = 'rd-stat';
          var k = document.createElement('span');
          k.textContent = r[0];
          var v = document.createElement('b');
          row.appendChild(k);
          row.appendChild(v);
          refs.stats.appendChild(row);
          return { key: r[0], label: k, value: v };
        });
      }
      rows.forEach(function (r, i) {
        var entry = state.statsValues[i];
        if (entry.key !== r[0]) {
          entry.key = r[0];
          entry.label.textContent = r[0];
        }
        if (entry.value.textContent !== r[1]) entry.value.textContent = r[1];
      });
    }

    window.addEventListener('resize', onWindowResize);
    if (typeof ResizeObserver !== 'undefined') {
      state.ro = new ResizeObserver(function () { fitCanvas(); });
      state.ro.observe(refs.stage);
    }
    // 恢复上次窗口大小与位置（优先当前实例的刷新恢复记录，新窗口自动错开叠放）
    var savedWin = null;
    var savedPos = null;
    if (restoreState && restoreState.winSize && restoreState.winSize.w && restoreState.winSize.h) {
      savedWin = restoreState.winSize;
    } else if (!restoreState) {
      try { savedWin = JSON.parse(localStorage.getItem(WIN_SIZE_KEY) || 'null'); } catch (e) { savedWin = null; }
    }
    if (restoreState && restoreState.winPos && typeof restoreState.winPos.x === 'number' && typeof restoreState.winPos.y === 'number') {
      savedPos = restoreState.winPos;
    } else if (!restoreState) {
      try { savedPos = JSON.parse(localStorage.getItem(WIN_POS_KEY) || 'null'); } catch (e) { savedPos = null; }
    }
    var otherCount = instances.length;
    if (savedWin && savedWin.w && savedWin.h) {
      var rw = savedWin.w;
      var rh = savedWin.h;
      if (otherCount > 0 && !(restoreState && restoreState.winSize)) {
        rw = Math.min(rw, Math.max(WIN_MIN_W, Math.round(window.innerWidth * 0.78)));
        rh = Math.min(rh, Math.max(WIN_MIN_H, Math.round(window.innerHeight * 0.8)));
      }
      applyWindowSize(rw, rh, false);
    } else if (otherCount > 0) {
      applyWindowSize(
        Math.min(1100, Math.max(WIN_MIN_W, Math.round(window.innerWidth * 0.78))),
        Math.min(760, Math.max(WIN_MIN_H, Math.round(window.innerHeight * 0.8))),
        false
      );
    }
    if (savedPos && typeof savedPos.x === 'number' && typeof savedPos.y === 'number') {
      applyWindowOffset(savedPos.x, savedPos.y, false);
    }
    if (otherCount > 0 && !(restoreState && restoreState.winPos)) {
      var cascade = otherCount * 36;
      applyWindowOffset((state.winOffX || 0) + cascade, (state.winOffY || 0) + cascade, false);
    }

    function clearTimers() {
      clearTimeout(state.restoreTimer);
      if (state.pingTimer) { clearInterval(state.pingTimer); state.pingTimer = null; }
      if (state.statsTimer) { clearInterval(state.statsTimer); state.statsTimer = null; }
      if (state.toastTimer) { clearTimeout(state.toastTimer); state.toastTimer = null; }
    }

    function destroy(clearSaved) {
      if (state.destroyed) return;
      state.destroyed = true;
      clearTimers();
      clearLocalInput();
      stopRTC(true);
      if (state.ws) {
        try {
          if (state.ws.readyState === 1) state.ws.send(JSON.stringify({ type: 'control', action: 'release' }));
        } catch (e) { /* 忽略 */ }
        try { state.ws.close(); } catch (e) { /* 忽略 */ }
        state.ws = null;
      }
      closeDecoder();
      state.jpegMode = false;
      state.jpegBusy = false;
      state.jpegPending = null;
      window.removeEventListener('blur', onBlur);
      document.removeEventListener('visibilitychange', flushPointerMove);
      window.removeEventListener('resize', onWindowResize);
      document.removeEventListener('fullscreenchange', onFullscreenChange);
      if (state.ro) { try { state.ro.disconnect(); } catch (e) { /* 忽略 */ } state.ro = null; }
      if (document.fullscreenElement === refs.shell) document.exitFullscreen().catch(function () {});
      overlay.remove();
      instances = instances.filter(function (c) { return c !== controller; });
      if (clearSaved !== false) removeRDState(state.id);
    }

    async function start() {
      paintControl('readonly');
      setMsg('正在检查远端桌面环境…');
      try {
        var prep = await apiPost('/api/rd/prepare', { sid: ctx.sid });
        if (state.destroyed) return;
        state.prep = prep;
        setMsg('正在启动远端桌面组件…');
        connectWS();
        state.statsTimer = setInterval(renderStats, 1000);
      } catch (err) {
        if (state.destroyed) return;
        paintControl('disconnected');
        setMsg('无法打开远程桌面：' + (err && err.message ? err.message : err), true);
        if (ctx.restored) removeRDState(state.id);
      }
    }

    function placeMiniBar(left, top) {
      if (!state.minimized) minimizeWindow();
      applyMiniBarPos(left, top, true);
      persistState();
    }

    var controller = {
      id: instId,
      overlay: overlay,
      destroy: destroy,
      start: start,
      minimize: minimizeWindow,
      placeMiniBar: placeMiniBar,
    };
    paintControl('readonly');
    updateTransportUI();
    updateMiniBar();
    persistState();
    instances.push(controller);
    bringToFront(controller);
    overlay.addEventListener('pointerdown', function () { bringToFront(controller); }, true);
    return controller;
  }

  // 一键整理：将所有远程桌面统一最小化为状态条，并从右下角向上紧凑排列
  function tidyAllRemoteDesktops() {
    if (!instances.length) return;
    instances.forEach(function (c) { if (c.minimize) c.minimize(); });
    var rightGap = 16;
    var bottomGap = 64;
    var gap = 8;
    var bottomY = window.innerHeight - bottomGap;
    for (var i = instances.length - 1; i >= 0; i--) {
      var ctrl = instances[i];
      var bar = ctrl.overlay ? ctrl.overlay.querySelector('[data-rd="minibar"]') : null;
      var rect = bar ? bar.getBoundingClientRect() : null;
      var w = rect && rect.width ? rect.width : 0;
      var h = rect && rect.height ? rect.height : 38;
      var left = window.innerWidth - rightGap - w;
      var top = bottomY - h;
      if (ctrl.placeMiniBar) ctrl.placeMiniBar(left, top);
      bottomY = top - gap;
    }
  }

  // 页面刷新后自动恢复所有远程桌面窗口：等待 app.js 恢复 SSH 会话，再用当前有效的 sid 重开
  var restorePending = null;

  function matchSessionForRecord(saved) {
    var list = [];
    if (typeof window.FBListSideStates === 'function') {
      list = window.FBListSideStates(saved.side) || [];
    } else if (typeof window.FBGetSideState === 'function') {
      var one = window.FBGetSideState(saved.side);
      if (one) list = [one];
    }
    if (saved.sid) {
      for (var i = 0; i < list.length; i++) {
        if (list[i] && list[i].sid === saved.sid) return list[i];
      }
    }
    for (var j = 0; j < list.length; j++) {
      if (list[j] && list[j].sid && rdInfoMatches(list[j].info, saved.info)) return list[j];
    }
    return null;
  }

  function tryRestoreRemoteDesktop(attempt) {
    if (restorePending === null) restorePending = readRDStates();
    if (!restorePending.length) return;
    if (typeof window.FBListSideStates !== 'function' && typeof window.FBGetSideState !== 'function') {
      if (attempt < 100) setTimeout(function () { tryRestoreRemoteDesktop(attempt + 1); }, 150);
      else { restorePending = []; clearRDState(); }
      return;
    }
    var remain = [];
    restorePending.forEach(function (saved) {
      if (!saved || !saved.side || !saved.info) return;
      var hit = matchSessionForRecord(saved);
      if (!hit) { remain.push(saved); return; }
      var exists = instances.some(function (c) { return c.id === saved.id; });
      if (exists) return;
      var ctrl = createSession({ id: saved.id, sid: hit.sid, side: saved.side, info: hit.info, restored: true }, saved);
      ctrl.start();
    });
    restorePending = remain;
    if (remain.length) {
      if (attempt < 100) {
        setTimeout(function () { tryRestoreRemoteDesktop(attempt + 1); }, 150);
      } else {
        remain.forEach(function (r) { removeRDState(r.id); });
        restorePending = [];
      }
    }
  }

  window.FBRemoteDesktop = {
    open: function (ctx) {
      if (!ctx || !ctx.sid) return null;
      var ctrl = createSession(ctx, null);
      ctrl.start();
      return ctrl;
    },
    close: function () {
      instances.slice().forEach(function (c) { c.destroy(); });
    },
    list: function () {
      return instances.map(function (c) { return c.id; });
    },
  };

  try { tryRestoreRemoteDesktop(0); } catch (e) { /* 忽略 */ }
})();
