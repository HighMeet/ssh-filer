(function () {
  'use strict';

  // ---------- 远程桌面前端：WebSocket 信令 + WebCodecs H.264 解码 + 键鼠回传 ----------
  var PRESET_LABELS = { smooth: '流畅', balanced: '均衡', sharp: '清晰' };
  var current = null;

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

  function createSession(ctx) {
    var overlay = document.createElement('div');
    overlay.id = 'rdModal';
    overlay.className = 'modal-overlay rd-overlay';
    overlay.innerHTML =
      '<div class="rd-shell" data-rd="shell">' +
      '  <div class="rd-head">' +
      '    <div class="rd-title">' +
      '      <strong>远程桌面</strong>' +
      '      <span class="rd-target" data-rd="target"></span>' +
      '      <span class="rd-state rd-readonly" data-rd="state">只读画面</span>' +
      '    </div>' +
      '    <div class="rd-tools">' +
      '      <label class="rd-field">画质' +
      '        <select data-rd="quality">' +
      '          <option value="smooth">流畅</option>' +
      '          <option value="balanced" selected>均衡</option>' +
      '          <option value="sharp">清晰</option>' +
      '        </select>' +
      '      </label>' +
      '      <button class="btn small" data-rd="statsBtn" title="显示或隐藏性能指标">性能</button>' +
      '      <button class="btn small" data-rd="fullscreen" title="全屏显示远程桌面">全屏</button>' +
      '      <button class="btn small primary" data-rd="control" title="申请鼠标键盘控制权限">申请控制</button>' +
      '      <button class="btn small danger" data-rd="close" title="断开远程桌面">断开</button>' +
      '    </div>' +
      '  </div>' +
      '  <div class="rd-stage" data-rd="stage">' +
      '    <canvas class="rd-canvas" data-rd="canvas" tabindex="0"></canvas>' +
      '    <div class="rd-msg" data-rd="msg">正在准备远端组件…</div>' +
      '    <div class="rd-stats hidden" data-rd="stats"></div>' +
      '    <div class="rd-toast hidden" data-rd="toast"></div>' +
      '    <div class="rd-hint" data-rd="hint">只读模式：正在查看远端画面</div>' +
      '  </div>' +
      '</div>';
    document.body.appendChild(overlay);

    var refs = {};
    overlay.querySelectorAll('[data-rd]').forEach(function (el) { refs[el.dataset.rd] = el; });
    refs.target.textContent = (ctx.side === 'A' ? '左侧' : '右侧') +
      (ctx.info ? ' · ' + ctx.info.user + '@' + ctx.info.host + ':' + ctx.info.port : '');

    var state = {
      destroyed: false,
      ws: null,
      decoder: null,
      lastConfig: null,
      videoW: 0,
      videoH: 0,
      control: 'readonly',
      preset: 'balanced',
      hasFrame: false,
      fatal: false,
      rtt: 0,
      screen: null,
      agentStats: null,
      // 统计
      rxBytes: 0,
      drawnFrames: 0,
      rxBytesTotal: 0,
      statAt: performance.now(),
      statDrawn: 0,
      statBytes: 0,
      // 交互
      mouseDown: new Set(),
      wheelAccX: 0,
      wheelAccY: 0,
      // 定时器
      pingTimer: null,
      statsTimer: null,
      toastTimer: null,
      ro: null,
      lastResync: 0,
    };

    var cx = refs.canvas.getContext('2d', { alpha: false });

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
      refs.canvas.style.width = w + 'px';
      refs.canvas.style.height = h + 'px';
    }

    function paintControl(name) {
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
    }

    // ---------- 解码 ----------
    function closeDecoder() {
      if (state.decoder) {
        try { state.decoder.close(); } catch (e) { /* 已关闭 */ }
        state.decoder = null;
      }
    }

    function resync(force) {
      var now = Date.now();
      if (!force && now - state.lastResync < 3000) return;
      state.lastResync = now;
      send({ type: 'quality', preset: refs.quality.value || state.preset });
    }

    function configureDecoder(msg) {
      if (!msg || !msg.codec || !msg.description) return;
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
        state.lastConfig = {
          codec: msg.codec,
          description: msg.description,
          width: msg.width,
          height: msg.height,
          preset: msg.preset,
        };
        if (msg.width && msg.height) {
          state.videoW = msg.width;
          state.videoH = msg.height;
          if (refs.canvas.width !== msg.width) refs.canvas.width = msg.width;
          if (refs.canvas.height !== msg.height) refs.canvas.height = msg.height;
          fitCanvas();
        }
        if (msg.preset && PRESET_LABELS[msg.preset]) {
          state.preset = msg.preset;
          refs.quality.value = msg.preset;
        }
      } catch (err) {
        closeDecoder();
        setMsg('视频解码器初始化失败：' + (err && err.message ? err.message : err), true);
      }
    }

    function drawFrame(frame) {
      if (!cx) return;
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
      state.drawnFrames++;
      if (!state.hasFrame) {
        state.hasFrame = true;
        hideMsg();
      }
    }

    function handleBinary(ab) {
      if (ab.byteLength < 9) return;
      state.rxBytesTotal += ab.byteLength;
      var view = new DataView(ab);
      var flags = view.getUint8(0);
      var isKey = (flags & 1) === 1;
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
      // 解码队列积压时丢弃当前非关键帧并重置解码器，等下一个关键帧重新同步，避免延迟持续累积
      if (state.decoder.decodeQueueSize > 12 && !isKey) {
        closeDecoder();
        resync(false);
        return;
      }
      var pts = Number(view.getBigUint64(1));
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

    // ---------- WebSocket 收发 ----------
    function send(obj) {
      if (state.ws && state.ws.readyState === 1) {
        try { state.ws.send(JSON.stringify(obj)); } catch (e) { /* 连接已断开 */ }
      }
    }
    function sendInput(obj) {
      send(Object.assign({ type: 'input' }, obj));
    }

    function handleText(raw) {
      var msg;
      try { msg = JSON.parse(raw); } catch (e) { return; }
      if (!msg || !msg.type) return;
      switch (msg.type) {
        case 'ready':
          state.screen = { width: msg.screenWidth, height: msg.screenHeight, display: msg.display };
          break;
        case 'config':
          configureDecoder(msg);
          break;
        case 'stats':
          state.agentStats = msg;
          break;
        case 'control':
          handleControlState(msg);
          break;
        case 'notice':
          showToast(msg.message || '');
          break;
        case 'error':
          state.fatal = true;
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
        showToast('已释放控制');
      } else if (msg.state === 'readonly') {
        paintControl('readonly');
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
        if (state.destroyed) return;
        setMsg('已连接远端，等待画面…');
        state.pingTimer = setInterval(function () {
          if (state.ws && state.ws.readyState === 1) send({ type: 'ping', t: performance.now() });
        }, 2000);
      };
      ws.onmessage = function (ev) {
        if (state.destroyed) return;
        if (typeof ev.data === 'string') handleText(ev.data);
        else if (ev.data instanceof ArrayBuffer) handleBinary(ev.data);
      };
      ws.onerror = function () {
        if (state.destroyed) return;
        if (!state.hasFrame) setMsg('远程桌面连接出错，请检查网络或远端环境', false);
      };
      ws.onclose = function () {
        if (state.destroyed) return;
        clearInterval(state.pingTimer);
        state.pingTimer = null;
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

    function clearLocalInput() {
      state.mouseDown.clear();
      state.wheelAccX = 0;
      state.wheelAccY = 0;
    }

    function onPointerMove(e) {
      e.stopPropagation();
      if (!isGranted()) return;
      var p = normXY(e);
      if (!p) return;
      // 直接发送（不做 rAF 合并，避免后台标签或低帧率下鼠标移动被延迟）
      sendInput({ kind: 'mouse', action: 'move', x: p.x, y: p.y });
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

    // ---------- 工具栏 ----------
    refs.close.addEventListener('click', function () { destroy(); });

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
      send({ type: 'quality', preset: preset });
      showToast('正在切换画质：' + (PRESET_LABELS[preset] || preset));
    });

    refs.statsBtn.addEventListener('click', function () {
      refs.stats.classList.toggle('hidden');
      renderStats();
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
      if (refs.stats.classList.contains('hidden')) return;
      var now = performance.now();
      var dt = Math.max(0.1, (now - state.statAt) / 1000);
      var fps = (state.drawnFrames - state.statDrawn) / dt;
      var kbps = (state.rxBytesTotal - state.statBytes) * 8 / 1000 / dt;
      state.statAt = now;
      state.statDrawn = state.drawnFrames;
      state.statBytes = state.rxBytesTotal;
      var rows = [
        ['画质', PRESET_LABELS[state.preset] || state.preset || '—'],
        ['分辨率', (state.videoW || '—') + ' × ' + (state.videoH || '—')],
        ['渲染帧率', fps.toFixed(1) + ' fps'],
        ['接收码率', Math.round(kbps) + ' kbps'],
        ['编码端', state.agentStats ? state.agentStats.fps + ' fps / ' + state.agentStats.kbps + ' kbps' : '—'],
        ['解码队列', state.decoder ? String(state.decoder.decodeQueueSize) : '—'],
        ['网络往返', state.rtt ? Math.round(state.rtt) + ' ms' : '—'],
        ['远端显示', state.screen ? state.screen.display + ' · ' + state.screen.width + '×' + state.screen.height : '—'],
      ];
      refs.stats.textContent = '';
      rows.forEach(function (r) {
        var row = document.createElement('div');
        row.className = 'rd-stat';
        var k = document.createElement('span');
        k.textContent = r[0];
        var v = document.createElement('b');
        v.textContent = r[1];
        row.appendChild(k);
        row.appendChild(v);
        refs.stats.appendChild(row);
      });
    }

    window.addEventListener('resize', fitCanvas);
    if (typeof ResizeObserver !== 'undefined') {
      state.ro = new ResizeObserver(function () { fitCanvas(); });
      state.ro.observe(refs.stage);
    }

    function clearTimers() {
      if (state.pingTimer) { clearInterval(state.pingTimer); state.pingTimer = null; }
      if (state.statsTimer) { clearInterval(state.statsTimer); state.statsTimer = null; }
      if (state.toastTimer) { clearTimeout(state.toastTimer); state.toastTimer = null; }
    }

    function destroy() {
      if (state.destroyed) return;
      state.destroyed = true;
      clearTimers();
      clearLocalInput();
      if (state.ws) {
        try {
          if (state.ws.readyState === 1) state.ws.send(JSON.stringify({ type: 'control', action: 'release' }));
        } catch (e) { /* 忽略 */ }
        try { state.ws.close(); } catch (e) { /* 忽略 */ }
        state.ws = null;
      }
      closeDecoder();
      window.removeEventListener('blur', onBlur);
      window.removeEventListener('resize', fitCanvas);
      document.removeEventListener('fullscreenchange', onFullscreenChange);
      if (state.ro) { try { state.ro.disconnect(); } catch (e) { /* 忽略 */ } state.ro = null; }
      if (document.fullscreenElement === refs.shell) document.exitFullscreen().catch(function () {});
      overlay.remove();
      if (current === controller) current = null;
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
        state.statsTimer = setInterval(renderStats, 500);
      } catch (err) {
        if (state.destroyed) return;
        paintControl('disconnected');
        setMsg('无法打开远程桌面：' + (err && err.message ? err.message : err), true);
      }
    }

    var controller = { destroy: destroy, start: start };
    paintControl('readonly');
    return controller;
  }

  window.FBRemoteDesktop = {
    open: function (ctx) {
      if (current) current.destroy();
      if (!ctx || !ctx.sid) return;
      current = createSession(ctx);
      current.start();
    },
    close: function () {
      if (current) current.destroy();
    },
  };
})();
