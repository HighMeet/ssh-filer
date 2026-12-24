/* 侠客百宝袋：传输航道与回放、双端空间雷达、失败自愈、快传口袋、Ctrl+K 命令面板、侠客成就与主题 */
(function () {
  'use strict';

  function E(tag, opts, ...children) {
    const el = document.createElement(tag);
    opts = opts || {};
    Object.keys(opts).forEach(function (k) {
      const v = opts[k];
      if (v === undefined || v === null) return;
      if (k === 'class') el.className = v;
      else if (k === 'text') el.textContent = v;
      else if (k === 'dataset') Object.assign(el.dataset, v);
      else if (k === 'style') Object.assign(el.style, v);
      else if (k.startsWith('on') && typeof v === 'function') el.addEventListener(k.slice(2), v);
      else el[k] = v;
    });
    children.forEach(function (c) {
      if (c === null || c === undefined) return;
      el.append(c.nodeType ? c : document.createTextNode(String(c)));
    });
    return el;
  }
  function $(sel, root) { return (root || document).querySelector(sel); }
  function api(url, opts) {
    if (window.FBHero && window.FBHero.api) return window.FBHero.api(url, opts);
    const o = Object.assign({ headers: { 'Content-Type': 'application/json' } }, opts || {});
    return fetch(url, o).then(async function (res) {
      let data = null;
      try { data = await res.json(); } catch (e) { /* ignore */ }
      if (!res.ok) throw new Error((data && data.error) || ('请求失败（HTTP ' + res.status + '）'));
      return data;
    });
  }
  function toast(msg) {
    if (window.FBHero && window.FBHero.toast) window.FBHero.toast(msg);
    else { const t = $('#toast'); if (t) { t.textContent = msg; t.classList.remove('hidden'); setTimeout(function () { t.classList.add('hidden'); }, 2600); } }
  }
  function fmtBytes(n) {
    n = Number(n) || 0;
    if (n < 1024) return n + ' B';
    const u = ['KB', 'MB', 'GB', 'TB']; let v = n, i = -1;
    do { v /= 1024; i++; } while (v >= 1024 && i < u.length - 1);
    return v.toFixed(v >= 100 ? 0 : v >= 10 ? 1 : 2) + ' ' + u[i];
  }
  function fmtSpeed(n) { return fmtBytes(Math.max(0, Number(n) || 0)) + '/s'; }
  function fmtTime(unix) {
    if (!unix) return '—';
    const d = new Date(unix * 1000), p = function (x) { return x < 10 ? '0' + x : '' + x; };
    return (d.getMonth() + 1) + '-' + p(d.getDate()) + ' ' + p(d.getHours()) + ':' + p(d.getMinutes());
  }
  function basename(p) { const a = String(p || '').split('/'); return a[a.length - 1] || p || '/'; }
  function copyText(txt) {
    if (!txt) return;
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(txt).then(function () { toast('已复制到剪贴板'); }).catch(function () { fallbackCopy(txt); });
    } else fallbackCopy(txt);
  }
  function fallbackCopy(txt) {
    const ta = E('textarea', { value: txt, style: { position: 'fixed', left: '-9999px' } });
    document.body.append(ta); ta.select();
    try { document.execCommand('copy'); toast('已复制到剪贴板'); } catch (e) { toast('复制失败'); }
    ta.remove();
  }
  function confirmBox(msg, opts) {
    if (window.FBUI && window.FBUI.confirm) return window.FBUI.confirm(msg, opts);
    return Promise.resolve(window.confirm(msg));
  }
  function heroAPI() { return window.FBHero || null; }
  function panes() { const h = heroAPI(); return h && h.getPanes ? h.getPanes().filter(function (p) { return p.connected && p.sid; }) : []; }
  function findPaneByLabel(label) {
    const ps = panes();
    const norm = function (s) { return String(s || '').trim(); };
    for (const p of ps) {
      const lab = norm(p.label);
      if (lab && (lab === norm(label) || norm(label).indexOf(lab) === 0 || lab.indexOf(norm(label)) === 0)) return p;
    }
    const h = heroAPI(), sessions = h && h.getSessions ? h.getSessions() : [];
    for (const s of sessions) if (s.label === label) return { side: s.side, sid: s.sid, label: s.label, path: s.path };
    return null;
  }

  // ---------- 成就 / 主题 / 音效 ----------
  const ACH_KEY = 'filebridge.hero.ach.v1';
  const ACH_DEFS = [
    { id: 'first_transfer', icon: '⚔', title: '初出茅庐', desc: '完成第一次文件传输', metric: 'transfers', target: 1 },
    { id: 'five_transfers', icon: '🗡', title: '连战连捷', desc: '累计完成 5 次传输', metric: 'transfers', target: 5 },
    { id: 'long_road', icon: '🐎', title: '日行千里', desc: '累计传输数据达到 1 GB', metric: 'bytes', target: 1073741824, bytes: true },
    { id: 'hundred_files', icon: '🎯', title: '百步穿杨', desc: '累计传输 100 个文件', metric: 'files', target: 100 },
    { id: 'retry_win', icon: '🔁', title: '百折不挠', desc: '仅重传失败项后成功完成', metric: 'retryWins', target: 1 },
    { id: 'radar', icon: '📡', title: '天眼通', desc: '完成一次空间雷达扫描', metric: 'radarScans', target: 1 },
    { id: 'clean', icon: '🧹', title: '断舍离大师', desc: '用空间雷达清理重复文件', metric: 'cleanups', target: 1 },
    { id: 'pocket', icon: '🎒', title: '快传信使', desc: '使用快传口袋传递内容', metric: 'pocketUses', target: 1 },
    { id: 'replay', icon: '⏪', title: '时光回溯', desc: '回放一次传输航道', metric: 'replays', target: 1 },
    { id: 'palette', icon: '💨', title: '御剑飞行', desc: '用 Ctrl+K 命令面板执行指令', metric: 'paletteUses', target: 1 },
    { id: 'night', icon: '🌙', title: '夜行侠', desc: '深夜 0:00-6:00 完成一次传输', metric: 'nightTransfers', target: 1 },
    { id: 'theme', icon: '🎨', title: '百变侠衣', desc: '更换一次侠客主题配色', metric: 'themes', target: 1 }
  ];
  const THEMES = [
    { id: 'star', name: '星夜', color: 'linear-gradient(135deg,#0ea5e9,#6366f1,#d946ef)' },
    { id: 'frost', name: '青霜', color: 'linear-gradient(135deg,#06b6d4,#3b82f6)' },
    { id: 'violet', name: '紫电', color: 'linear-gradient(135deg,#7c3aed,#d946ef)' },
    { id: 'ink', name: '墨金', color: 'linear-gradient(135deg,#92400e,#f59e0b)' },
    { id: 'twilight', name: '绯霞', color: 'linear-gradient(135deg,#ec4899,#818cf8)' },
    { id: 'emerald', name: '青岚', color: 'linear-gradient(135deg,#059669,#0ea5e9)' },
    { id: 'inkwash', name: '水墨江湖', decor: true, color: 'linear-gradient(135deg,#2b241b,#a52f26)', desc: '宣纸山水、朱砂印章、卷轴边框与落墨飞叶；整套界面切换为水墨画卷视觉。' },
    { id: 'xingyu', name: '星域剑阵', decor: true, color: 'linear-gradient(135deg,#050816,#38bdf8 55%,#a855f7)', desc: '深空星域、旋转剑阵轨道、霓虹星尘与星空玻璃面板；暗色科幻视觉。' },
    { id: 'sakura', name: '绯樱侠影', decor: true, color: 'linear-gradient(135deg,#fff1f5,#fb7185 55%,#be123c)', desc: '绯樱枝影、飘落樱瓣、粉霞宣纸窗格与朱红印章按钮。' },
    { id: 'cyber', name: '赛博江湖', decor: true, color: 'linear-gradient(135deg,#030712,#22d3ee 50%,#e879f9)', desc: '霓虹透视网格、扫描线、故障光柱、HUD 切角与等宽字体；暗色赛博视觉。' },
    { id: 'bamboo', name: '竹林听风', decor: true, color: 'linear-gradient(135deg,#ecfdf5,#10b981 55%,#166534)', desc: '青竹剪影、随风竹叶、青玉窗格与竹节金线顶栏。' },
    { id: 'snow', name: '雪夜孤侠', decor: true, color: 'linear-gradient(135deg,#f8fbff,#93c5fd 55%,#334155)', desc: '雪山寒夜、飘雪冰晶、霜花边角与冰蓝剑气面板。' }
  ];
  let achState = loadAchState();
  function loadAchState() {
    let st = null;
    try { st = JSON.parse(localStorage.getItem(ACH_KEY) || 'null'); } catch (e) { st = null; }
    if (!st || typeof st !== 'object') st = {};
    st.unlocked = st.unlocked && typeof st.unlocked === 'object' ? st.unlocked : {};
    st.counters = st.counters && typeof st.counters === 'object' ? st.counters : {};
    st.theme = st.theme || 'star';
    st.sound = !!st.sound;
    return st;
  }
  function saveAchState() { try { localStorage.setItem(ACH_KEY, JSON.stringify(achState)); } catch (e) { /* ignore */ } }
  function ensureInkFx() {
    if (document.getElementById('heroInkFx')) return;
    const fx = E('div', { id: 'heroInkFx', attrs: { 'aria-hidden': 'true' } });
    fx.innerHTML = `
      <svg class="ink-svg" viewBox="0 0 1440 900" preserveAspectRatio="xMidYMax slice" xmlns="http://www.w3.org/2000/svg">
        <defs>
          <radialGradient id="inkSunG" cx=".5" cy=".5" r=".5">
            <stop offset="0" stop-color="#c94936" stop-opacity=".72"/>
            <stop offset=".62" stop-color="#b23a2d" stop-opacity=".5"/>
            <stop offset="1" stop-color="#b23a2d" stop-opacity="0"/>
          </radialGradient>
          <linearGradient id="inkFar" x1="0" y1="0" x2="0" y2="1">
            <stop offset="0" stop-color="#7d786c" stop-opacity=".32"/>
            <stop offset="1" stop-color="#8f8675" stop-opacity=".06"/>
          </linearGradient>
          <linearGradient id="inkMid" x1="0" y1="0" x2="0" y2="1">
            <stop offset="0" stop-color="#575349" stop-opacity=".5"/>
            <stop offset="1" stop-color="#6d6457" stop-opacity=".16"/>
          </linearGradient>
          <linearGradient id="inkNear" x1="0" y1="0" x2="0" y2="1">
            <stop offset="0" stop-color="#2f2a22" stop-opacity=".8"/>
            <stop offset="1" stop-color="#3d352a" stop-opacity=".62"/>
          </linearGradient>
          <filter id="inkSoft"><feGaussianBlur stdDeviation="10"/></filter>
        </defs>
        <circle cx="1170" cy="148" r="128" fill="url(#inkSunG)"/>
        <circle cx="1170" cy="148" r="58" fill="#b43a2c" opacity=".62"/>
        <g fill="none" stroke="#3c3327" stroke-width="2.2" stroke-linecap="round" opacity=".55">
          <path d="M360 150q10-10 20 0M385 142q10-9 19 0"/>
          <path d="M470 112q8-8 16 0M492 118q7-7 14 0"/>
          <path d="M610 170q9-9 18 0"/>
        </g>
        <g opacity=".55">
          <path d="M0 470q60-60 120-30t110-30 130 10 120-50 150 30 150-42 170 24 160-36 210 28 180-16 160 36V900H0Z" fill="url(#inkFar)" filter="url(#inkSoft)"/>
        </g>
        <g opacity=".72">
          <path d="M0 570q80-70 150-30t130-48 150 28 140-52 150 28 160-34 170 38 160-22 150 18 180-14 160 38V900H0Z" fill="url(#inkMid)"/>
        </g>
        <g opacity=".9">
          <path d="M0 710q90-86 170-42t150-54 170 36 150-58 180 44 160-34 170 42 160-20 170 26 180-24 160 42V900H0Z" fill="url(#inkNear)"/>
          <path d="M0 812q120-46 220-18t190-28 210 22 200-24 230 26 210-18 180 20V900H0Z" fill="#29241d" opacity=".72"/>
        </g>
        <g fill="none" stroke="#f7eedc" stroke-width="3" opacity=".5" stroke-linecap="round">
          <path d="M80 660q60-26 140-14M260 690q80-20 160-6M1080 648q90-22 190-4M1220 690q70-18 150-2"/>
        </g>
        <g stroke="#3b3328" fill="none" stroke-width="2.4" opacity=".5" stroke-linecap="round">
          <path d="M110 250q34-34 68 0M120 274q22-20 48 0"/>
          <path d="M1320 226q30-28 60 0M1336 250q18-16 40 0"/>
        </g>
      </svg>
      <div class="ink-mist m1" style="top:54%"></div>
      <div class="ink-mist m2" style="top:34%"></div>`;
    const glyphs = ['❦', '❧', '✦', '·', '❦', '╱', '❧', '✦', '·', '❦', '❧', '✦'];
    for (let i = 0; i < 12; i++) {
      const leaf = E('span', { class: 'ink-leaf', text: glyphs[i % glyphs.length] });
      leaf.style.left = (4 + (i * 8.1) % 92) + '%';
      leaf.style.fontSize = (10 + (i % 4) * 3) + 'px';
      leaf.style.animationDuration = (14 + (i * 3.7) % 16) + 's';
      leaf.style.animationDelay = (-(i * 2.3) % 18) + 's';
      leaf.style.opacity = String(0.28 + (i % 3) * 0.12);
      fx.append(leaf);
    }
    const bird = E('span', { class: 'ink-bird', text: '⌁' });
    bird.style.top = '16%'; bird.style.animationDelay = '-6s'; bird.style.animationDuration = '30s';
    fx.append(bird);
    // 把水墨场景收进独立场景层，再追加其它装饰主题场景
    const inkScene = E('div', { class: 'fx-scene scene-inkwash' });
    Array.from(fx.childNodes).forEach(function (n) { inkScene.append(n); });
    fx.append(inkScene);
    const holder = E('div');
    holder.innerHTML = `
      <div class="fx-scene scene-xingyu">
        <div class="fx-nebula neb1"></div><div class="fx-nebula neb2"></div>
        <div class="fx-orbit orbit-a"></div><div class="fx-orbit orbit-b"></div>
      </div>
      <div class="fx-scene scene-sakura">
        <svg class="fx-branch bl" viewBox="0 0 360 250" xmlns="http://www.w3.org/2000/svg">
          <path d="M-10 10q90 14 150 74t110 92" fill="none" stroke="#5b2634" stroke-width="9" stroke-linecap="round"/>
          <path d="M74 42q46-10 84 2M112 78q40 0 72 24M168 122q30 2 52 26" fill="none" stroke="#6d2f3f" stroke-width="4.5" stroke-linecap="round"/>
          <g fill="#fda4af" opacity=".9"><circle cx="150" cy="44" r="11"/><circle cx="176" cy="58" r="8"/><circle cx="210" cy="40" r="9"/><circle cx="112" cy="86" r="10"/><circle cx="148" cy="100" r="7"/><circle cx="224" cy="116" r="10"/><circle cx="252" cy="102" r="6"/><circle cx="66" cy="30" r="8"/></g>
          <g fill="#fb7185" opacity=".75"><circle cx="152" cy="45" r="3"/><circle cx="114" cy="87" r="3"/><circle cx="226" cy="117" r="3"/><circle cx="212" cy="41" r="2.6"/></g>
        </svg>
        <svg class="fx-branch tr" viewBox="0 0 330 240" xmlns="http://www.w3.org/2000/svg">
          <path d="M340 6q-86 16-140 72t-104 96" fill="none" stroke="#5b2634" stroke-width="8" stroke-linecap="round"/>
          <path d="M254 40q-42-8-78 4M214 78q-36 2-64 26" fill="none" stroke="#6d2f3f" stroke-width="4" stroke-linecap="round"/>
          <g fill="#fda4af" opacity=".88"><circle cx="180" cy="44" r="9"/><circle cx="144" cy="62" r="7"/><circle cx="222" cy="78" r="9"/><circle cx="244" cy="102" r="7"/><circle cx="146" cy="96" r="8"/></g>
        </svg>
      </div>
      <div class="fx-scene scene-cyber">
        <div class="cyber-sun"></div><div class="cyber-grid"></div><div class="cyber-scan"></div>
      </div>
      <div class="fx-scene scene-bamboo">
        <svg class="bamboo-svg" viewBox="0 0 1440 900" preserveAspectRatio="xMidYMax slice" xmlns="http://www.w3.org/2000/svg">
          <defs><linearGradient id="bbG" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#15803d" stop-opacity=".28"/><stop offset="1" stop-color="#14532d" stop-opacity=".55"/></linearGradient></defs>
          <g fill="url(#bbG)">
            <rect x="52" y="0" width="18" height="900" rx="6"/><rect x="128" y="0" width="12" height="900" rx="5" opacity=".75"/><rect x="212" y="70" width="15" height="830" rx="5" opacity=".6"/>
            <rect x="1280" y="0" width="18" height="900" rx="6"/><rect x="1206" y="40" width="12" height="860" rx="5" opacity=".75"/><rect x="1352" y="110" width="14" height="790" rx="5" opacity=".6"/>
          </g>
          <g stroke="#0f5132" stroke-width="2.4" opacity=".28">
            <path d="M50 160h22M50 330h22M50 520h22M50 720h22M126 220h16M126 460h16M126 690h16M210 260h19M210 520h19M210 760h19M1278 180h22M1278 380h22M1278 590h22M1278 790h22M1204 170h16M1204 420h16M1204 670h16"/>
          </g>
          <g fill="#166534" opacity=".4">
            <path d="M70 190q54-18 84-4-36 24-84 4ZM130 300q50 12 74 44-42-4-74-44ZM42 420q48-22 78-10-30 26-78 10ZM1320 230q-56-16-84 0 38 22 84 0ZM1214 380q-48 14-70 48 42-6 70-48ZM1360 520q-46-20-74-8 30 24 74 8Z"/>
            <path d="M96 610q36-28 72-24-24 32-72 24ZM1290 650q-40-26-76-20 26 30 76 20Z"/>
          </g>
        </svg>
      </div>
      <div class="fx-scene scene-snow">
        <svg class="snow-svg" viewBox="0 0 1440 560" preserveAspectRatio="xMidYMax slice" xmlns="http://www.w3.org/2000/svg">
          <defs>
            <linearGradient id="snFar" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#bfdbfe" stop-opacity=".55"/><stop offset="1" stop-color="#eff6ff" stop-opacity=".1"/></linearGradient>
            <linearGradient id="snNear" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#e2ecf9" stop-opacity=".95"/><stop offset="1" stop-color="#cbd9ec" stop-opacity=".35"/></linearGradient>
          </defs>
          <path d="M0 380 160 220l90 80 130-170 140 170 90-60 160 160 140-90 170 140 170-110 190 130V560H0Z" fill="url(#snFar)"/>
          <path d="M0 470 120 360l90 50 120-100 130 110 100-40 150 100 140-64 160 106 180-82 160 88 180-76 130 68V560H0Z" fill="url(#snNear)"/>
          <path d="M0 500q180-36 360-10t360-6 360 12 360-16v80H0Z" fill="#f8fbff" opacity=".75"/>
        </svg>
        <div class="fx-frost tl"></div><div class="fx-frost br"></div>
      </div>`;
    while (holder.firstChild) fx.append(holder.firstChild);
    // 星域：星尘
    const sx = fx.querySelector('.scene-xingyu');
    for (let i = 0; i < 46; i++) {
      const st = E('span', { class: 'fx-star' });
      st.style.left = ((i * 23.17) % 100) + '%';
      st.style.top = ((i * 37.7) % 100) + '%';
      const sz = 1 + (i % 3) * 0.8;
      st.style.width = sz + 'px'; st.style.height = sz + 'px';
      st.style.animationDelay = (-(i * 0.37) % 4) + 's';
      st.style.animationDuration = (2.4 + (i % 5) * 0.5) + 's';
      sx.append(st);
    }
    // 樱瓣
    const sk = fx.querySelector('.scene-sakura');
    for (let i = 0; i < 18; i++) {
      const pt = E('span', { class: 'fx-petal' });
      pt.style.left = ((i * 11.3 + 3) % 96) + '%';
      const w = 8 + (i % 4) * 2.4; pt.style.width = w + 'px'; pt.style.height = (w * 0.78) + 'px';
      pt.style.animationDuration = (12 + (i * 3.1) % 12) + 's';
      pt.style.animationDelay = (-(i * 1.9) % 16) + 's';
      pt.style.opacity = String(0.55 + (i % 3) * 0.13);
      sk.append(pt);
    }
    // 赛博光柱
    const cb = fx.querySelector('.scene-cyber');
    for (let i = 0; i < 8; i++) {
      const ln = E('span', { class: 'cyber-streak' });
      ln.style.left = ((i * 13.3 + 5) % 94) + '%';
      ln.style.height = (90 + (i % 4) * 50) + 'px';
      ln.style.animationDuration = (4.5 + (i % 5) * 1.4) + 's';
      ln.style.animationDelay = (-(i * 1.7) % 7) + 's';
      if (i % 3 === 1) ln.style.background = 'linear-gradient(180deg, transparent, #e879f9, transparent)';
      cb.append(ln);
    }
    // 竹叶
    const bm = fx.querySelector('.scene-bamboo');
    for (let i = 0; i < 16; i++) {
      const lf = E('span', { class: 'fx-bamboo-leaf' });
      lf.style.left = ((i * 9.4 + 2) % 96) + '%';
      lf.style.width = (11 + (i % 3) * 4) + 'px';
      lf.style.animationDuration = (13 + (i * 2.9) % 13) + 's';
      lf.style.animationDelay = (-(i * 2.1) % 18) + 's';
      bm.append(lf);
    }
    // 雪花
    const sn = fx.querySelector('.scene-snow');
    for (let i = 0; i < 28; i++) {
      const fl = E('span', { class: 'fx-snow' });
      fl.style.left = ((i * 17.7 + 1) % 100) + '%';
      const sz = 3 + (i % 5) * 1.25; fl.style.width = sz + 'px'; fl.style.height = sz + 'px';
      fl.style.animationDuration = (10 + (i * 3.3) % 14) + 's';
      fl.style.animationDelay = (-(i * 2.4) % 20) + 's';
      sn.append(fl);
    }
    document.body.append(fx);
  }
  function applyTheme(id) {
    if (!THEMES.some(function (t) { return t.id === id; })) id = 'star';
    ensureInkFx();
    document.documentElement.setAttribute('data-hero-theme', id);
    achState.theme = id; saveAchState();
  }
  function playSound(kind) {
    if (!achState.sound) return;
    try {
      const Ctx = window.AudioContext || window.webkitAudioContext;
      if (!Ctx) return;
      window.__fbHeroCtx = window.__fbHeroCtx || new Ctx();
      const ctx = window.__fbHeroCtx;
      if (ctx.state === 'suspended') ctx.resume();
      const now = ctx.currentTime, osc = ctx.createOscillator(), g = ctx.createGain();
      osc.type = kind === 'chime' ? 'sine' : 'triangle';
      osc.frequency.setValueAtTime(kind === 'chime' ? 880 : 1500, now);
      osc.frequency.exponentialRampToValueAtTime(kind === 'chime' ? 1320 : 420, now + 0.26);
      g.gain.setValueAtTime(0.0001, now);
      g.gain.exponentialRampToValueAtTime(0.06, now + 0.02);
      g.gain.exponentialRampToValueAtTime(0.0001, now + 0.34);
      osc.connect(g); g.connect(ctx.destination);
      osc.start(now); osc.stop(now + 0.36);
    } catch (e) { /* ignore */ }
  }
  let achToastTimer = null;
  function achToast(def) {
    const old = $('.hero-ach-toast'); if (old) old.remove();
    const node = E('div', { class: 'hero-ach-toast' },
      E('div', { class: 'medal', text: def.icon }),
      E('div', null, E('strong', { text: '成就解锁 · ' + def.title }), E('span', { text: def.desc })));
    document.body.append(node);
    playSound('chime');
    clearTimeout(achToastTimer);
    achToastTimer = setTimeout(function () { node.classList.add('out'); setTimeout(function () { node.remove(); }, 260); }, 3600);
  }
  function unlockAch(id) {
    const def = ACH_DEFS.find(function (a) { return a.id === id; });
    if (!def || achState.unlocked[id]) return false;
    achState.unlocked[id] = Date.now(); saveAchState(); achToast(def);
    if (hub && !hub.classList.contains('hidden') && tab === 'ach') renderAch();
    return true;
  }
  function addMetric(metric, delta) {
    delta = delta === undefined ? 1 : delta;
    if (!delta) return;
    achState.counters[metric] = (Number(achState.counters[metric]) || 0) + delta;
    saveAchState();
    ACH_DEFS.forEach(function (a) {
      if (a.metric === metric && !achState.unlocked[a.id] && (Number(achState.counters[metric]) || 0) >= a.target) unlockAch(a.id);
    });
  }
  function playSheath() {
    const b = $('.brand'); if (!b) return;
    b.classList.remove('hero-sheath'); void b.offsetWidth; b.classList.add('hero-sheath');
    playSound('swish');
    setTimeout(function () { b.classList.remove('hero-sheath'); }, 900);
  }

  // ---------- 实时传输航道 HUD ----------
  const lane = { hud: null, canvas: null, ctx: null, raf: 0, active: null, lastId: null, wasActive: false, burstAt: 0, particles: [], els: null };
  function ensureLane() {
    if (lane.hud) return;
    const cv = E('canvas');
    const route = E('div', { class: 'route', text: '传输航道' });
    const speed = E('div', { class: 'speed' });
    const file = E('div', { class: 'hero-lane-file' });
    const queue = E('div', { class: 'hero-lane-queue' });
    const text = E('div', { class: 'hero-lane-text' },
      E('div', { class: 'hero-lane-row' }, E('span', { text: '⚔' }), route, speed),
      E('div', { class: 'hero-lane-row' }, file, queue));
    const hud = E('div', { id: 'heroLaneHud', attrs: { 'aria-hidden': 'true' } }, cv, text);
    document.body.append(hud);
    lane.hud = hud; lane.canvas = cv; lane.ctx = cv.getContext('2d');
    lane.els = { route: route, speed: speed, file: file, queue: queue };
    for (let i = 0; i < 8; i++) lane.particles.push({ phase: i / 8, speed: 0.24 + (i % 3) * 0.07, oy: (i % 4) * 3 - 4.5, size: 1.8 + (i % 3) * 0.7, hue: i % 2 });
    positionLane();
  }
  function positionLane() {
    if (!lane.hud) return;
    const r = $('.panes') ? $('.panes').getBoundingClientRect() : null;
    if (!r) return;
    lane.hud.style.left = Math.round(r.left + r.width / 2) + 'px';
    lane.hud.style.top = Math.round(Math.max(56, r.top + 8)) + 'px';
  }
  function sizeLane() {
    if (!lane.canvas) return;
    const w = lane.hud.clientWidth || 540, h = lane.hud.clientHeight || 82, dpr = Math.min(2, window.devicePixelRatio || 1);
    if (lane.canvas.width !== Math.round(w * dpr) || lane.canvas.height !== Math.round(h * dpr)) {
      lane.canvas.width = Math.round(w * dpr); lane.canvas.height = Math.round(h * dpr);
    }
    lane.ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  }
  function lanePt(t, w, h) {
    const x0 = 34, y0 = h - 15, x1 = w - 34, y1 = h - 15, cx = w / 2, cy = 10, mt = 1 - t;
    return { x: mt * mt * x0 + 2 * mt * t * cx + t * t * x1, y: mt * mt * y0 + 2 * mt * t * cy + t * t * y1 };
  }
  function drawLane(ts) {
    if (!lane.hud) return;
    const w = lane.hud.clientWidth || 540, h = lane.hud.clientHeight || 82, ctx = lane.ctx;
    ctx.clearRect(0, 0, w, h);
    ctx.save(); ctx.strokeStyle = 'rgba(125,211,252,.08)'; ctx.lineWidth = 1;
    for (let x = 18; x < w; x += 34) { ctx.beginPath(); ctx.moveTo(x, 0); ctx.lineTo(x, h); ctx.stroke(); }
    ctx.restore();
    const x0 = 34, y0 = h - 15, x1 = w - 34, y1 = h - 15, cx = w / 2, cy = 10;
    ctx.save(); ctx.lineWidth = 2; ctx.strokeStyle = 'rgba(125,211,252,.22)';
    ctx.beginPath(); ctx.moveTo(x0, y0); ctx.quadraticCurveTo(cx, cy, x1, y1); ctx.stroke(); ctx.restore();
    const ac = lane.active;
    const pct = ac ? (ac.totalBytes > 0 ? Math.min(1, ac.doneBytes / ac.totalBytes) : ac.totalFiles > 0 ? Math.min(1, ac.doneFiles / ac.totalFiles) : 0) : 1;
    if (pct > 0 && (ac || lane.burstAt)) {
      const n = Math.max(2, Math.round(pct * 60));
      const grad = ctx.createLinearGradient(x0, 0, x1, 0);
      grad.addColorStop(0, '#22d3ee'); grad.addColorStop(0.55, '#818cf8'); grad.addColorStop(1, '#e879f9');
      ctx.save(); ctx.strokeStyle = grad; ctx.lineWidth = 3; ctx.shadowColor = '#38bdf8'; ctx.shadowBlur = 10;
      ctx.beginPath();
      for (let i = 0; i <= n; i++) { const pt = lanePt((i / n) * pct, w, h); if (i === 0) ctx.moveTo(pt.x, pt.y); else ctx.lineTo(pt.x, pt.y); }
      ctx.stroke(); ctx.restore();
    }
    [[x0, '#22d3ee'], [x1, '#e879f9']].forEach(function (pair) {
      ctx.save(); ctx.fillStyle = pair[1]; ctx.shadowColor = pair[1]; ctx.shadowBlur = 12;
      ctx.beginPath(); ctx.arc(pair[0], y0, 3.2, 0, Math.PI * 2); ctx.fill(); ctx.restore();
    });
    const paused = ac && ac.status === 'paused';
    const burst = lane.burstAt && !ac;
    lane.particles.forEach(function (p, i) {
      if (!ac && !burst) return;
      const col = p.hue === 0 ? '125,211,252' : '232,121,249';
      if (burst) {
        const bt = Math.min(1, (ts - lane.burstAt) / 620);
        const ang = (Math.PI * 2 * i) / lane.particles.length + bt * 2.2, rad = 6 + bt * 46;
        ctx.save(); ctx.globalAlpha = 1 - bt; ctx.fillStyle = 'rgba(' + col + ',.95)'; ctx.shadowColor = 'rgba(' + col + ',.95)'; ctx.shadowBlur = 12;
        ctx.beginPath(); ctx.arc(w / 2 + Math.cos(ang) * rad, h * 0.52 + Math.sin(ang) * rad * 0.5, p.size + 1, 0, Math.PI * 2); ctx.fill(); ctx.restore();
        return;
      }
      const t = (p.phase + ts * 0.001 * p.speed * (paused ? 0.07 : 1)) % 1;
      const pt = lanePt(t, w, h), y = pt.y + p.oy, alpha = 0.32 + 0.55 * Math.sin(Math.PI * t);
      const gr = ctx.createRadialGradient(pt.x, y, 0, pt.x, y, p.size * 3.4);
      gr.addColorStop(0, 'rgba(255,255,255,' + alpha + ')'); gr.addColorStop(0.35, 'rgba(' + col + ',' + (alpha * 0.8) + ')'); gr.addColorStop(1, 'rgba(' + col + ',0)');
      ctx.fillStyle = gr; ctx.beginPath(); ctx.arc(pt.x, y, p.size * 3.4, 0, Math.PI * 2); ctx.fill();
    });
    if (burst) {
      const bt = Math.min(1, (ts - lane.burstAt) / 620);
      ctx.save(); ctx.globalAlpha = (1 - bt) * 0.85;
      const rg = ctx.createRadialGradient(w / 2, h * 0.52, 0, w / 2, h * 0.52, 18 + bt * 58);
      rg.addColorStop(0, 'rgba(255,255,255,.95)'); rg.addColorStop(0.4, 'rgba(125,211,252,.55)'); rg.addColorStop(1, 'rgba(168,85,247,0)');
      ctx.fillStyle = rg; ctx.beginPath(); ctx.arc(w / 2, h * 0.52, 18 + bt * 58, 0, Math.PI * 2); ctx.fill(); ctx.restore();
      if (bt >= 1) { lane.burstAt = 0; hideLane(); return; }
    }
    lane.raf = requestAnimationFrame(drawLane);
  }
  function showLane() {
    ensureLane(); positionLane();
    if (!lane.hud.classList.contains('show')) { lane.hud.classList.add('show'); sizeLane(); }
    if (!lane.raf) lane.raf = requestAnimationFrame(drawLane);
  }
  function hideLane() {
    if (lane.hud) lane.hud.classList.remove('show');
    if (lane.raf) { cancelAnimationFrame(lane.raf); lane.raf = 0; }
    lane.active = null;
  }
  function updateLane(st, queued) {
    if (!st) return;
    lane.active = st; lane.burstAt = 0; ensureLane(); positionLane(); sizeLane();
    const pct = st.totalBytes > 0 ? Math.min(100, Math.floor(st.doneBytes / st.totalBytes * 100))
      : st.totalFiles > 0 ? Math.min(100, Math.floor(st.doneFiles / st.totalFiles * 100)) : 0;
    lane.els.route.textContent = (st.status === 'paused' ? '已暂停 · ' : '传输航道 · ') + (st.srcLabel || '源') + ' → ' + (st.dstLabel || '目标');
    lane.els.speed.textContent = (st.status === 'paused' ? '暂停' : fmtSpeed(st.speed)) + ' · ' + pct + '%';
    let f = '';
    if (st.status === 'scanning') f = '正在扫描文件…';
    else if (st.active && st.active.length) {
      f = '当前：' + st.active.slice(0, 2).map(function (a) { return basename(a.path) + ' ' + (a.size > 0 ? Math.floor(a.done / a.size * 100) : 100) + '%'; }).join(' · ') +
        (st.active.length > 2 ? ' 等 ' + st.active.length + ' 个文件' : '');
    } else f = st.status === 'paused' ? '已暂停，等待继续传输' : '准备传输文件…';
    lane.els.file.textContent = f; lane.els.file.title = (st.active || []).map(function (a) { return a.path; }).join('\n');
    lane.els.queue.textContent = queued > 0 ? '排队 ' + queued : '';
    showLane();
  }
  async function pollLane() {
    let q; try { q = await api('/api/queue'); } catch (e) { return; }
    const active = q.active || null, queued = (q.queued || []).length;
    if (active) { lane.lastId = active.id; lane.wasActive = true; updateLane(active, queued); return; }
    if (lane.active || (lane.wasActive && lane.lastId)) {
      if (!lane.burstAt) {
        lane.burstAt = performance.now(); lane.active = null;
        if (lane.els) {
          lane.els.route.textContent = '收剑 · 传输完成'; lane.els.speed.textContent = '100%';
          lane.els.file.textContent = '航道已收束，成果已抵达目标端'; lane.els.queue.textContent = '';
        }
        if (!lane.raf) lane.raf = requestAnimationFrame(drawLane);
        setTimeout(function () { if (!lane.active && lane.burstAt) { lane.burstAt = 0; hideLane(); } }, 900);
        pollHistoryWatch();
      }
      lane.wasActive = false;
    } else hideLane();
  }

  // ---------- 历史监听与成就统计 ----------
  const seenHist = new Set();
  let histSeeded = false;
  async function seedHistory() {
    try { const d = await api('/api/history'); (d.items || []).forEach(function (r) { seenHist.add(r.id); }); } catch (e) { /* ignore */ }
    histSeeded = true;
  }
  async function pollHistoryWatch() {
    let d; try { d = await api('/api/history'); } catch (e) { return; }
    const items = d.items || [];
    if (!histSeeded) { items.forEach(function (r) { seenHist.add(r.id); }); histSeeded = true; return; }
    const fresh = items.filter(function (r) { return !seenHist.has(r.id); });
    if (!fresh.length) return;
    fresh.forEach(function (r) { seenHist.add(r.id); });
    const rec = fresh[0];
    if (rec.status === 'done') {
      addMetric('transfers', 1); addMetric('bytes', rec.doneBytes || 0); addMetric('files', rec.doneFiles || 0);
      if (rec.request && rec.request.presetFiles && rec.request.presetFiles.length) addMetric('retryWins', 1);
      const hr = new Date((rec.finishedAt || 0) * 1000).getHours();
      if (hr >= 0 && hr < 6) addMetric('nightTransfers', 1);
      playSheath();
      if (rec.errors && rec.errors.length) toast('传输完成但有 ' + rec.errors.length + ' 个错误，可在「侠客百宝袋 → 失败自愈」查看归因');
    } else if (rec.errors && rec.errors.length) {
      toast('传输失败，可在「侠客百宝袋 → 失败自愈」查看原因与一键修复');
    }
    if (hub && !hub.classList.contains('hidden')) {
      if (tab === 'failure') renderFailure();
      if (tab === 'replay') loadReplayList();
    }
  }

  // ---------- 百宝袋弹窗 ----------
  let hub = null, tab = 'radar';
  let radarData = null, radarScanning = false;
  let pocketItems = [], pocketOffset = 0, pocketTick = null, pocketPoll = null;
  const pocketCache = {};
  let failRecords = [], failDiag = {}, failPending = {};
  let replayRecords = [], replaySelection = null, replayState = null;
  let replayCanvas = null;
  const TABS = [
    { id: 'radar', icon: '📡', label: '空间雷达' },
    { id: 'pocket', icon: '🎒', label: '快传口袋' },
    { id: 'failure', icon: '🛠', label: '失败自愈' },
    { id: 'replay', icon: '⏪', label: '传输回放' },
    { id: 'ach', icon: '🏅', label: '成就堂' }
  ];
  function ensureHub() {
    if (hub) return;
    hub = E('div', { id: 'heroHubModal', class: 'modal-overlay hidden' });
    const box = E('div', { class: 'modal' });
    const head = E('div', { class: 'modal-head' },
      E('div', { class: 'hero-brand-title' }, E('span', { class: 'hero-spark', text: '侠' }), E('strong', { text: '侠客百宝袋' })),
      E('span', { class: 'muted hero-tip', text: '空间雷达 · 快传口袋 · 失败自愈 · 传输回放 · 成就堂' }),
      E('span', { class: 'spacer' }),
      E('button', { class: 'btn small', text: '关闭', onclick: closeHub }));
    const tabs = E('div', { class: 'hero-tabs' });
    TABS.forEach(function (t) {
      const b = E('button', { class: 'hero-tab', dataset: { htab: t.id } }, E('span', { text: t.icon }), E('span', { text: t.label }));
      b.addEventListener('click', function () { switchTab(t.id); }); tabs.append(b);
    });
    const panels = E('div', { class: 'hero-panels' });
    TABS.forEach(function (t) { panels.append(E('section', { class: 'hero-panel', dataset: { hpanel: t.id } })); });
    box.append(head, tabs, panels); hub.append(box); document.body.append(hub);
    hub.addEventListener('click', function (ev) { if (ev.target === hub) closeHub(); });
  }
  function openHub(which, opts) {
    ensureHub(); hub.classList.remove('hidden');
    switchTab(which || 'radar');
    if (opts && opts.replayId) setTimeout(function () { selectReplay(opts.replayId); }, 180);
    if (opts && opts.radarAuto) setTimeout(runRadar, 80);
  }
  function closeHub() {
    if (!hub) return;
    stopPocketTimers(); stopReplay(); hub.classList.add('hidden');
  }
  function switchTab(id) {
    tab = id;
    if (!hub) return;
    hub.querySelectorAll('.hero-tab').forEach(function (b) { b.classList.toggle('active', b.dataset.htab === id); });
    hub.querySelectorAll('.hero-panel').forEach(function (p) { p.classList.toggle('active', p.dataset.hpanel === id); });
    stopPocketTimers(); stopReplay();
    if (id === 'radar') renderRadar();
    else if (id === 'pocket') renderPocket();
    else if (id === 'failure') renderFailure();
    else if (id === 'replay') renderReplay();
    else if (id === 'ach') renderAch();
  }
  function panel(id) { return hub ? hub.querySelector('[data-hpanel="' + id + '"]') : null; }
  function headBar(title, tip, btns) {
    const b = E('div', { class: 'hero-toolbar' }, E('strong', { text: title }));
    if (tip) b.append(E('span', { class: 'hero-tip', text: tip }));
    b.append(E('span', { class: 'spacer' }));
    (btns || []).forEach(function (x) { b.append(x); });
    return b;
  }

  // ---------- 空间雷达 ----------
  function renderRadar() {
    const p = panel('radar'); if (!p) return;
    const ps = panes(); p.replaceChildren();
    const btn = E('button', { class: 'btn primary small', text: radarScanning ? '扫描中…' : '开始扫描双端', disabled: radarScanning || !ps.length });
    btn.addEventListener('click', runRadar);
    p.append(headBar('双端空间雷达',
      ps.length ? ('扫描范围：' + ps.map(function (x) { return (x.side === 'A' ? '左侧 ' : '右侧 ') + x.path; }).join('  |  ')) : '请先连接至少一侧机器', [btn]));
    if (!ps.length) { p.append(E('div', { class: 'hero-empty', text: '连接左侧或右侧机器后，点击“开始扫描双端”即可查看目录热力图、大文件和重复文件。' })); return; }
    if (!radarData) {
      p.append(E('div', { class: 'hero-note', text: '空间雷达会统计当前目录占用，按子目录生成热力条，并跨两端按 SHA-256 校验查找重复文件，支持一键把多余副本移入回收站。' }));
      p.append(E('div', { class: 'hero-empty', text: '尚未扫描。点击“开始扫描双端”生成双端空间占用雷达与重复文件清单。' }));
      return;
    }
    const root = E('div', { class: radarScanning ? 'hero-scanning' : '' });
    const waste = (radarData.duplicateGroups || []).reduce(function (a, g) { return a + (g.waste || 0); }, 0);
    root.append(E('div', { class: 'hero-toolbar' },
      E('span', { class: 'hero-pill cyan', text: '扫描文件 ' + (radarData.scannedFiles || 0) }),
      E('span', { class: 'hero-pill violet', text: '重复组 ' + (radarData.duplicateGroups || []).length }),
      E('span', { class: 'hero-pill orange', text: '可释放 ' + fmtBytes(waste) }),
      radarData.hashTruncated ? E('span', { class: 'hero-pill red', text: '重复校验达到上限，结果部分截断' }) : null));
    const grid = E('div', { class: 'hero-radar-grid' });
    (radarData.targets || []).forEach(function (t) {
      const card = E('div', { class: 'hero-card hero-radar-side side-' + (t.side || 'A') });
      card.append(E('div', { class: 'hero-radar-sweep' }), E('div', { class: 'hero-card-head' },
        E('strong', { text: (t.side === 'A' ? '左侧 · ' : '右侧 · ') + (t.label || '') }),
        E('span', { class: 'hero-pill', text: basename(t.dir || '/') || '/' }),
        t.truncated ? E('span', { class: 'hero-pill orange', text: '扫描已截断' }) : null));
      card.append(E('div', { class: 'hero-radar-stats' },
        E('span', null, '占用 ', E('b', { text: fmtBytes(t.bytes) })),
        E('span', null, '文件 ', E('b', { text: String(t.files || 0) })),
        E('span', null, '子目录 ', E('b', { text: String((t.dirs || []).length) }))));
      const max = Math.max(1, ...(t.dirs || []).map(function (d) { return d.bytes; }));
      (t.dirs || []).slice(0, 8).forEach(function (d) {
        card.append(E('div', { class: 'hero-heat-row' },
          E('div', { class: 'hero-heat-label' }, E('span', { text: d.name || basename(d.path), title: d.path }), E('span', { text: fmtBytes(d.bytes) + ' · ' + d.files + ' 文件' })),
          E('div', { class: 'hero-heat-track' }, E('div', { class: 'hero-heat-bar', style: { width: Math.max(2, Math.round(d.bytes / max * 100)) + '%' } }))));
      });
      if (!(t.dirs || []).length) card.append(E('div', { class: 'hero-tip', text: '该目录下没有可统计的文件' }));
      grid.append(card);
    });
    root.append(grid);
    const large = radarData.largeFiles || [];
    const lc = E('div', { class: 'hero-card' });
    lc.append(E('div', { class: 'hero-card-head' }, E('strong', { text: '大文件 Top ' + Math.min(12, large.length) }), E('span', { class: 'hero-pill', text: '全局' })));
    if (!large.length) lc.append(E('div', { class: 'hero-tip', text: '没有发现文件' }));
    else {
      const ul = E('ul', { class: 'hero-large-list' });
      large.slice(0, 12).forEach(function (f) {
        ul.append(E('li', null, E('span', { class: 'hero-pill ' + (f.side === 'A' ? 'cyan' : 'violet'), text: f.side === 'A' ? '左' : '右' }),
          E('span', { class: 'name', text: f.name, title: f.path }), E('span', { class: 'path', text: f.path, title: f.path }), E('strong', { text: fmtBytes(f.size) })));
      });
      lc.append(ul);
    }
    root.append(lc);
    const dc = E('div', { class: 'hero-card' });
    const dups = radarData.duplicateGroups || [];
    dc.append(E('div', { class: 'hero-card-head' }, E('strong', { text: '重复文件探测' }), E('span', { class: 'hero-pill orange', text: dups.length + ' 组' }), E('span', { class: 'hero-tip', text: '默认保留每组第一份，勾选其余副本可批量移入回收站' })));
    if (!dups.length) dc.append(E('div', { class: 'hero-tip', text: '没有发现内容相同的重复文件（已按 SHA-256 校验）' }));
    dups.forEach(function (g, gi) {
      const gEl = E('div', { class: 'hero-dup-group' });
      const sides = new Set((g.files || []).map(function (f) { return f.side; }));
      gEl.append(E('div', { class: 'hero-card-head' }, E('strong', { text: basename((g.files[0] || {}).name || '重复组') }),
        E('span', { class: 'hero-pill orange', text: '可省 ' + fmtBytes(g.waste) }), E('span', { class: 'hero-pill', text: '单份 ' + fmtBytes(g.size) }),
        sides.size > 1 ? E('span', { class: 'hero-pill red', text: '跨端重复' }) : null));
      const checks = [];
      (g.files || []).forEach(function (f, fi) {
        let cb = null;
        if (fi > 0) {
          cb = E('input', { type: 'checkbox', checked: true, attrs: { 'aria-label': '选择清理 ' + f.path } });
          cb.dataset.sid = f.sid; cb.dataset.path = f.path; cb.dataset.side = f.side; cb.dataset.group = String(gi);
          checks.push(cb);
        }
        gEl.append(E('div', { class: 'hero-dup-file' + (fi === 0 ? ' keep' : '') },
          fi === 0 ? E('span', { class: 'hero-keep-tag', text: '保留' }) : cb,
          E('span', { class: 'hero-pill ' + (f.side === 'A' ? 'cyan' : 'violet'), text: (f.side === 'A' ? '左' : '右') + ' · ' + (f.label || '') }),
          E('span', { class: 'name', text: f.name }), E('span', { class: 'path', text: f.path, title: f.path }), E('span', { class: 'hero-tip', text: fmtBytes(f.size) })));
      });
      gEl.append(E('div', { class: 'hero-fail-actions' }, E('button', { class: 'btn small danger', text: '清理本组勾选项', onclick: function () { cleanupDups(checks); } })));
      dc.append(gEl);
    });
    if (dups.length) {
      dc.append(E('div', { class: 'hero-fail-actions' }, E('button', { class: 'btn small danger', text: '清理全部组勾选项', onclick: function () {
        cleanupDups(Array.from(dc.querySelectorAll('.hero-dup-file input[type=checkbox]')).filter(function (c) { return c.checked; }));
      } })));
    }
    root.append(dc);
    p.append(root);
  }
  async function runRadar() {
    if (radarScanning) return;
    const ps = panes();
    if (!ps.length) { toast('请先连接至少一侧机器'); return; }
    radarScanning = true; renderRadar();
    try {
      radarData = await api('/api/hero/radar', { method: 'POST', body: JSON.stringify({ targets: ps.map(function (p) { return { sid: p.sid, side: p.side, label: p.label || '', dir: p.path || '/' }; }) }) });
      addMetric('radarScans', 1); toast('空间雷达扫描完成');
    } catch (e) { toast('扫描失败：' + e.message); }
    radarScanning = false; if (tab === 'radar') renderRadar();
  }
  async function cleanupDups(checks) {
    const picked = checks.filter(function (c) { return c.checked; });
    if (!picked.length) { toast('请先勾选要清理的副本'); return; }
    if (!(await confirmBox('确定将选中的 ' + picked.length + ' 个重复副本移入回收站吗？（可在“回收站与版本”中恢复）', { okText: '移入回收站' }))) return;
    const bySid = {};
    picked.forEach(function (c) {
      const sid = c.dataset.sid;
      if (!bySid[sid]) bySid[sid] = { side: c.dataset.side, paths: [] };
      bySid[sid].paths.push(c.dataset.path);
    });
    let deleted = 0; const errs = [];
    for (const sid of Object.keys(bySid)) {
      try {
        const res = await api('/api/hero/failure/fix', { method: 'POST', body: JSON.stringify({ action: 'trash_paths', sid: sid, paths: bySid[sid].paths }) });
        deleted += res.deleted || 0; (res.errors || []).forEach(function (x) { errs.push(x); });
        if (heroAPI() && heroAPI().refreshPane) heroAPI().refreshPane(bySid[sid].side);
      } catch (e) { errs.push(e.message); }
    }
    if (deleted > 0) {
      addMetric('cleanups', 1); toast('已清理 ' + deleted + ' 个重复副本' + (errs.length ? '，' + errs.length + ' 项失败' : ''));
      radarScanning = true; renderRadar();
      try {
        const ps = panes();
        radarData = await api('/api/hero/radar', { method: 'POST', body: JSON.stringify({ targets: ps.map(function (p) { return { sid: p.sid, side: p.side, label: p.label || '', dir: p.path || '/' }; }) }) });
      } catch (e) { /* ignore */ }
      radarScanning = false; if (tab === 'radar') renderRadar();
    } else toast('未能清理：' + (errs[0] || '未知错误'));
  }

  // ---------- 快传口袋 ----------
  function b64Blob(b64, mime) {
    const bin = atob(b64 || ''); const arr = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) arr[i] = bin.charCodeAt(i);
    return new Blob([arr], { type: mime || 'application/octet-stream' });
  }
  function stopPocketTimers() {
    if (pocketTick) { clearInterval(pocketTick); pocketTick = null; }
    if (pocketPoll) { clearInterval(pocketPoll); pocketPoll = null; }
  }
  function renderPocket() {
    const p = panel('pocket'); if (!p) return;
    p.replaceChildren();
    p.append(E('div', { class: 'hero-note', text: '把文本、截图或小文件放进口袋，同一服务上的其他设备打开「快传口袋」或输入 6 位提取码即可取走；非一次性内容也可直接存到左侧/右侧当前目录。' }));
    const grid = E('div', { class: 'hero-pocket-grid' });
    const drop = E('div', { class: 'hero-pocket-drop' });
    const ta = E('textarea', { class: 'hero-pocket-text', placeholder: '输入或粘贴文本；也可以直接粘贴截图，或把文件拖到这里' });
    const fileInput = E('input', { type: 'file', class: 'hidden' });
    const ttl = E('select', null, E('option', { value: '300', text: '5 分钟' }), E('option', { value: '900', text: '15 分钟' }), E('option', { value: '1800', text: '30 分钟', selected: true }), E('option', { value: '3600', text: '1 小时' }), E('option', { value: '21600', text: '6 小时' }));
    const sender = E('input', { type: 'text', placeholder: '署名（可选）', style: { width: '104px' } });
    const one = E('input', { type: 'checkbox' });
    const sendText = E('button', { class: 'btn primary small', text: '放进快传口袋' });
    const pick = E('button', { class: 'btn small', text: '选择文件/图片' });
    const hint = E('span', { class: 'hero-pocket-meta' });
    const codeIn = E('input', { class: 'hero-pocket-code-input', placeholder: '6 位提取码', style: { width: '120px' }, maxlength: '8', autocomplete: 'off' });
    const takeBtn = E('button', { class: 'btn small', text: '凭口令提取' });
    const taken = E('div');
    drop.append(ta, E('div', { class: 'hero-pocket-opts' },
      E('label', null, '有效期 ', ttl), sender, E('label', { class: 'check-label' }, one, ' 一次性提取'), sendText, pick, fileInput));
    drop.append(E('div', { class: 'hero-pocket-opts' }, hint, codeIn, takeBtn));
    grid.append(E('div', null, drop, taken));
    grid.append(E('div', null,
      E('div', { class: 'hero-toolbar' }, E('strong', { text: '口袋里的内容' }), E('span', { class: 'hero-tip', text: '可存到对应面板当前目录' }), E('span', { class: 'spacer' }),
        E('button', { class: 'btn small', text: '刷新', onclick: function () { refreshPocket(true); } })),
      E('div', { id: 'heroPocketList' }, E('div', { class: 'hero-empty', text: '口袋空空如也，先放点东西进来吧' }))));
    p.append(grid);
    async function sendFile(file) {
      if (!file) return;
      if (file.size > 12 * 1024 * 1024) { toast('快传文件不能超过 12MB'); return; }
      hint.textContent = '正在读取 ' + file.name + '…';
      try {
        const dataUrl = await new Promise(function (resolve, reject) {
          const fr = new FileReader();
          fr.onload = function () { resolve(fr.result); };
          fr.onerror = function () { reject(new Error('读取文件失败')); };
          fr.readAsDataURL(file);
        });
        const kind = (file.type || '').indexOf('image/') === 0 ? 'image' : 'file';
        const full = await api('/api/hero/pocket', { method: 'POST', body: JSON.stringify({ kind: kind, name: file.name || '文件', mime: file.type || '', data: dataUrl, sender: sender.value.trim(), oneTime: one.checked, ttlSeconds: parseInt(ttl.value, 10) || 1800 }) });
        hint.textContent = ''; toast('已放进快传口袋，提取码 ' + full.code);
        addMetric('pocketUses', 1); try { navigator.clipboard && navigator.clipboard.writeText(full.code).catch(function () {}); } catch (e) { /* ignore */ }
        refreshPocket(true);
      } catch (e) { hint.textContent = ''; toast('放入口袋失败：' + e.message); }
    }
    pick.addEventListener('click', function () { fileInput.click(); });
    fileInput.addEventListener('change', function () { if (fileInput.files && fileInput.files[0]) sendFile(fileInput.files[0]); fileInput.value = ''; });
    drop.addEventListener('dragover', function (ev) { ev.preventDefault(); drop.classList.add('dragging'); });
    drop.addEventListener('dragleave', function () { drop.classList.remove('dragging'); });
    drop.addEventListener('drop', function (ev) {
      ev.preventDefault(); drop.classList.remove('dragging');
      const fs = ev.dataTransfer && ev.dataTransfer.files;
      if (fs && fs.length) Array.from(fs).slice(0, 8).forEach(sendFile);
    });
    ta.addEventListener('paste', function (ev) {
      const items = ev.clipboardData && ev.clipboardData.items;
      if (!items) return;
      for (const it of Array.from(items)) if (it.kind === 'file') { const f = it.getAsFile(); if (f) { ev.preventDefault(); sendFile(f); break; } }
    });
    sendText.addEventListener('click', async function () {
      const text = ta.value.trim();
      if (!text) { toast('请输入要放进快传口袋的文本'); return; }
      try {
        const full = await api('/api/hero/pocket', { method: 'POST', body: JSON.stringify({ kind: 'text', text: text, name: '文本片段', sender: sender.value.trim(), oneTime: one.checked, ttlSeconds: parseInt(ttl.value, 10) || 1800 }) });
        ta.value = ''; toast('已放进快传口袋，提取码 ' + full.code); addMetric('pocketUses', 1);
        try { navigator.clipboard && navigator.clipboard.writeText(full.code).catch(function () {}); } catch (e) { /* ignore */ }
        refreshPocket(true);
      } catch (e) { toast('保存失败：' + e.message); }
    });
    takeBtn.addEventListener('click', async function () {
      const code = codeIn.value.trim().toUpperCase();
      if (!code) { toast('请输入提取码'); return; }
      try {
        const full = await api('/api/hero/pocket/take', { method: 'POST', body: JSON.stringify({ code: code }) });
        codeIn.value = ''; addMetric('pocketUses', 1); showTaken(taken, full, true); refreshPocket(true);
      } catch (e) { toast(e.message); }
    });
    refreshPocket(true);
    pocketTick = setInterval(updatePocketTTL, 1000);
    pocketPoll = setInterval(function () { if (tab === 'pocket' && hub && !hub.classList.contains('hidden')) refreshPocket(false); }, 4000);
    setTimeout(function () { ta.focus(); }, 30);
  }
  function updatePocketTTL() {
    if (!hub || hub.classList.contains('hidden') || tab !== 'pocket') return;
    const now = Date.now() + pocketOffset;
    document.querySelectorAll('.hero-pocket-ttl').forEach(function (el) {
      const exp = Number(el.dataset.exp); if (!exp) return;
      const left = Math.max(0, Math.round((exp * 1000 - now) / 1000));
      el.textContent = left > 0 ? ('剩余 ' + Math.floor(left / 60) + ':' + String(left % 60).padStart(2, '0')) : '已过期';
    });
  }
  async function refreshPocket(force) {
    if (!hub || hub.classList.contains('hidden') || tab !== 'pocket') return;
    try {
      const d = await api('/api/hero/pocket');
      pocketOffset = (d.serverTime || Date.now()) - Date.now();
      pocketItems = d.items || []; renderPocketList();
    } catch (e) { /* ignore */ }
  }
  function renderPocketList() {
    const host = $('#heroPocketList'); if (!host) return;
    host.replaceChildren();
    if (!pocketItems.length) { host.append(E('div', { class: 'hero-empty', text: '口袋空空如也，先放点东西进来吧' })); return; }
    const ps = panes();
    pocketItems.forEach(function (it) {
      const card = E('div', { class: 'hero-pocket-item' });
      card.append(E('div', { class: 'head' },
        E('span', { text: it.kind === 'text' ? '📝' : it.kind === 'image' ? '🖼' : '📦' }),
        E('strong', { text: it.name || '内容', title: it.name || '' }),
        it.oneTime ? E('span', { class: 'hero-pill red', text: '一次性' }) : E('span', { class: 'hero-pill green', text: '可重复取' }),
        E('span', { class: 'code', text: it.code, title: '提取码' })));
      card.append(E('div', { class: 'hero-pocket-meta' }, fmtBytes(it.size) + (it.sender ? ' · 来自 ' + it.sender : '') + ' · ' + fmtTime(it.createdAt) + ' · ',
        E('span', { class: 'hero-pocket-ttl', dataset: { exp: String(it.expiresAt) }, text: '剩余 —' })));
      if (it.kind === 'text') card.append(E('div', { class: 'hero-pocket-preview', text: it.preview || '' }));
      else if (it.kind === 'image') {
        if (pocketCache[it.id]) card.append(E('img', { class: 'hero-pocket-thumb', src: 'data:' + (it.mime || 'image/png') + ';base64,' + pocketCache[it.id], alt: it.name || '图片', onclick: function () { window.open(this.src, '_blank'); } }));
        else api('/api/hero/pocket/item?id=' + encodeURIComponent(it.id)).then(function (full) {
          if (full && full.data) { pocketCache[it.id] = full.data; if (tab === 'pocket') renderPocketList(); }
        }).catch(function () {});
      }
      const acts = E('div', { class: 'actions' });
      if (it.kind === 'text') acts.append(E('button', { class: 'btn small primary', text: '复制文本', onclick: function () { usePocket(it, 'copy-text'); } }));
      else {
        acts.append(E('button', { class: 'btn small primary', text: '下载到本机', onclick: function () { usePocket(it, 'download'); } }));
        ps.forEach(function (pn) { acts.append(E('button', { class: 'btn small', text: '存到' + (pn.side === 'A' ? '左侧' : '右侧'), onclick: function () { usePocket(it, 'upload', pn); } })); });
      }
      acts.append(E('button', { class: 'btn small', text: '复制提取码', onclick: function () { copyText(it.code); } }));
      acts.append(E('button', { class: 'btn small danger', text: '删除', onclick: async function () {
        try { await api('/api/hero/pocket?id=' + encodeURIComponent(it.id), { method: 'DELETE' }); refreshPocket(true); } catch (e) { toast(e.message); }
      } }));
      card.append(acts); host.append(card);
    });
    updatePocketTTL();
  }
  function showTaken(host, full, fromCode) {
    const old = host.querySelector('.hero-pocket-taken'); if (old) old.remove();
    const card = E('div', { class: 'hero-pocket-item hero-pocket-taken', style: { borderColor: 'rgba(99,102,241,.45)' } });
    card.append(E('div', { class: 'head' }, E('span', { text: full.kind === 'text' ? '📝' : '📦' }), E('strong', { text: (fromCode ? '已提取：' : '') + (full.name || '内容') }), E('span', { class: 'code', text: full.code })));
    if (full.kind === 'text') {
      card.append(E('div', { class: 'hero-pocket-preview', text: full.text || '' }));
      card.append(E('div', { class: 'actions' }, E('button', { class: 'btn small primary', text: '复制文本', onclick: function () { copyText(full.text || ''); } }), E('button', { class: 'btn small', text: '关闭', onclick: function () { card.remove(); } })));
    } else {
      const blob = b64Blob(full.data, full.mime);
      if (full.kind === 'image') card.append(E('img', { class: 'hero-pocket-thumb', src: 'data:' + (full.mime || 'image/png') + ';base64,' + full.data }));
      const acts = E('div', { class: 'actions' });
      panes().forEach(function (pn) { acts.append(E('button', { class: 'btn small primary', text: '存到' + (pn.side === 'A' ? '左侧' : '右侧'), onclick: async function () { try { await uploadPocket(full, blob, pn); card.remove(); } catch (e) { toast(e.message); } } })); });
      acts.append(E('button', { class: 'btn small', text: '下载到本机', onclick: function () { downloadBlob(blob, full.name || 'pocket-file'); } }));
      acts.append(E('button', { class: 'btn small', text: '关闭', onclick: function () { card.remove(); } }));
      card.append(acts);
    }
    host.append(card);
  }
  function downloadBlob(blob, name) {
    const url = URL.createObjectURL(blob), a = E('a', { href: url, download: name || 'download' });
    document.body.append(a); a.click(); a.remove(); setTimeout(function () { URL.revokeObjectURL(url); }, 4000);
  }
  async function uploadPocket(full, blob, pane) {
    const name = full.name || ('pocket-' + full.id);
    const url = '/api/upload?' + new URLSearchParams({ sid: pane.sid, dir: pane.path || '/', name: name });
    const res = await fetch(url, { method: 'POST', body: blob });
    let data = null; try { data = await res.json(); } catch (e) { /* ignore */ }
    if (!res.ok) throw new Error((data && data.error) || ('上传失败 HTTP ' + res.status));
    toast('已存入' + (pane.side === 'A' ? '左侧' : '右侧') + '：' + (data.path || name));
    addMetric('pocketUses', 1);
    if (heroAPI() && heroAPI().refreshPane) heroAPI().refreshPane(pane.side);
  }
  async function usePocket(it, mode, pane) {
    try {
      const full = (mode === 'copy-text' && !it.oneTime)
        ? await api('/api/hero/pocket/item?id=' + encodeURIComponent(it.id))
        : await api('/api/hero/pocket/take', { method: 'POST', body: JSON.stringify({ id: it.id }) });
      if (mode === 'copy-text') { copyText(full.text || ''); addMetric('pocketUses', 1); }
      else {
        const blob = b64Blob(full.data, full.mime);
        if (mode === 'download') { downloadBlob(blob, full.name || 'pocket-file'); addMetric('pocketUses', 1); }
        else if (mode === 'upload' && pane) {
          try { await uploadPocket(full, blob, pane); }
          catch (e) { toast('上传失败：' + e.message + (it.oneTime ? '（一次性内容已取出，请重试保存）' : '')); }
        }
      }
      refreshPocket(true);
    } catch (e) { toast(e.message); }
  }

  // ---------- 失败自愈 ----------
  async function renderFailure() {
    const p = panel('failure'); if (!p) return;
    p.replaceChildren();
    p.append(headBar('失败自愈中心', '自动归类权限、磁盘空间、路径过长、冲突、占用、网络等原因，并给出可直接执行的修复动作', [
      E('button', { class: 'btn small', text: '刷新', onclick: function () { renderFailure(); } }),
      E('button', { class: 'btn small', text: '打开任务历史', onclick: function () { if (heroAPI() && heroAPI().openTasks) heroAPI().openTasks('history'); } })
    ]));
    p.append(E('div', { class: 'hero-empty', text: '正在分析失败任务…' }));
    let items = [];
    try {
      const h = await api('/api/history');
      items = (h.items || []).filter(function (r) {
        return (r.errors && r.errors.length) || (r.failedFiles && r.failedFiles.length) || r.status === 'error' || (r.message && /错误|失败|error|failed/i.test(r.message) && r.status !== 'done');
      });
    } catch (e) { /* ignore */ }
    try {
      const q = await api('/api/queue');
      if (q.active && ((q.active.errors && q.active.errors.length) || (q.active.failedFiles && q.active.failedFiles.length))) {
        items = [Object.assign({ id: q.active.id, active: true, finishedAt: Math.floor(Date.now() / 1000), request: {} }, q.active)].concat(items);
      }
    } catch (e) { /* ignore */ }
    failRecords = items;
    items.slice(0, 12).forEach(function (rec) {
      if ((rec.diagnosis && rec.diagnosis.length) || failDiag[rec.id] || failPending[rec.id]) return;
      failPending[rec.id] = true;
      api('/api/hero/failure', { method: 'POST', body: JSON.stringify({ jobId: rec.id, errors: rec.errors || [], failedFiles: rec.failedFiles || [] }) })
        .then(function (res) { failDiag[rec.id] = res.categories || []; if (tab === 'failure' && hub && !hub.classList.contains('hidden')) renderFailureList(); })
        .catch(function () { failDiag[rec.id] = []; })
        .finally(function () { delete failPending[rec.id]; });
    });
    if (tab !== 'failure') return;
    p.replaceChildren();
    p.append(headBar('失败自愈中心', '自动归类失败原因并提供一键修复', [
      E('button', { class: 'btn small', text: '刷新', onclick: function () { renderFailure(); } }),
      E('button', { class: 'btn small', text: '打开任务历史', onclick: function () { if (heroAPI() && heroAPI().openTasks) heroAPI().openTasks('history'); } })
    ]));
    if (!items.length) { p.append(E('div', { class: 'hero-empty', text: '目前没有失败或带错误的传输任务。\n发生错误后，这里会自动归类并给出修复按钮。' })); return; }
    p.append(E('div', { id: 'heroFailureList' }));
    renderFailureList();
  }
  function renderFailureList() {
    const host = $('#heroFailureList'); if (!host) return;
    host.replaceChildren();
    failRecords.forEach(function (rec) {
      const diag = (rec.diagnosis && rec.diagnosis.length ? rec.diagnosis : failDiag[rec.id]) || [];
      const card = E('div', { class: 'hero-card hero-fail-card' });
      card.append(E('div', { class: 'hero-card-head' },
        E('strong', { text: (rec.srcLabel || '源') + ' → ' + (rec.dstLabel || '目标') }),
        rec.active ? E('span', { class: 'hero-pill orange', text: '进行中' }) : E('span', { class: 'hero-pill red', text: rec.status === 'done' ? '完成但有错误' : rec.status === 'canceled' ? '已取消' : '失败' }),
        E('span', { class: 'hero-pill', text: fmtTime(rec.finishedAt || rec.createdAt) }), E('span', { class: 'spacer' }),
        E('span', { class: 'hero-tip', text: rec.message || '' })));
      card.append(E('div', { class: 'hero-tip', text: '目标目录：' + (rec.dstDir || '—') + (rec.failedFiles && rec.failedFiles.length ? ' · 失败 ' + rec.failedFiles.length + ' 项' : '') + (rec.errors && rec.errors.length ? ' · 错误 ' + rec.errors.length + ' 条' : '') }));
      if (!diag.length) card.append(E('div', { class: 'hero-tip', text: failPending[rec.id] ? '正在分析失败原因…' : '暂无错误明细' }));
      diag.forEach(function (cat) {
        const ce = E('div', { class: 'hero-fail-cat ' + (cat.severity || 'low') });
        ce.append(E('div', { class: 'cat-head' }, E('strong', { text: cat.title }),
          E('span', { class: 'hero-pill ' + (cat.severity === 'high' ? 'red' : cat.severity === 'medium' ? 'orange' : 'cyan'), text: cat.severity === 'high' ? '高优先级' : cat.severity === 'medium' ? '建议处理' : '低风险' }),
          E('span', { class: 'hero-pill', text: cat.count + ' 条' })));
        ce.append(E('div', { class: 'cat-desc', text: cat.desc }));
        if (cat.samples && cat.samples.length) ce.append(E('div', { class: 'hero-fail-samples', text: cat.samples.join('\n') }));
        card.append(ce);
      });
      const acts = E('div', { class: 'hero-fail-actions' });
      if (rec.failedFiles && rec.failedFiles.length) acts.append(E('button', { class: 'btn small primary', text: '仅重传失败项 (' + rec.failedFiles.length + ')', onclick: function () { retryFailed(rec); } }));
      if (!rec.active && rec.request) acts.append(E('button', { class: 'btn small', text: '重新提交任务', onclick: function () { if (heroAPI() && heroAPI().rerunHistory) { heroAPI().rerunHistory(rec, false); toast('已按原参数重新提交'); } } }));
      if (diag.some(function (c) { return c.id === 'permission' || c.id === 'pathlong' || c.id === 'diskfull'; }) && rec.failedFiles && rec.failedFiles.length)
        acts.append(E('button', { class: 'btn small', text: '补齐目标目录', onclick: function () { fixMkdir(rec); } }));
      if (diag.some(function (c) { return c.id === 'path_exists' || c.id === 'diskfull'; }) && rec.failedFiles && rec.failedFiles.length)
        acts.append(E('button', { class: 'btn small danger', text: '清理冲突目标', onclick: function () { fixTrash(rec); } }));
      if (diag.some(function (c) { return c.id === 'diskfull' || c.id === 'occupied'; }))
        acts.append(E('button', { class: 'btn small', text: '清理目标端 .part 残留', onclick: function () { fixParts(rec); } }));
      if (diag.some(function (c) { return c.id === 'network' || c.id === 'auth'; }))
        acts.append(E('button', { class: 'btn small', text: '检查连接', onclick: function () { toast('请在对应面板重新连接机器后，再点击“仅重传失败项”'); } }));
      if (rec.errors && rec.errors.length) acts.append(E('details', { style: { marginTop: '6px', fontSize: '12px' } }, E('summary', { text: '查看 ' + rec.errors.length + ' 条原始错误' }), E('div', { class: 'hero-fail-samples', text: rec.errors.join('\n') })));
      card.append(acts); host.append(card);
    });
  }
  function retryFailed(rec) {
    if (!heroAPI() || !heroAPI().rerunHistory) { toast('当前模块不可用'); return; }
    heroAPI().rerunHistory(rec, true); toast('已提交仅重传失败项'); setTimeout(pollHistoryWatch, 800);
  }
  function dstPane(rec) { return findPaneByLabel(rec.dstLabel) || (panes().length === 1 ? panes()[0] : null); }
  async function fixMkdir(rec) {
    const pn = dstPane(rec); if (!pn) { toast('请先连接目标端机器，再补齐目标目录'); return; }
    const dirs = new Set();
    (rec.failedFiles || []).forEach(function (f) { if (!f.dst) return; const a = String(f.dst).split('/'); a.pop(); dirs.add(a.join('/') || '/'); });
    if (!dirs.size) dirs.add(rec.dstDir || '/');
    let ok = 0; const errs = [];
    for (const dir of Array.from(dirs).slice(0, 20)) {
      try { await api('/api/hero/failure/fix', { method: 'POST', body: JSON.stringify({ action: 'mkdir_parent', sid: pn.sid, dir: dir }) }); ok++; }
      catch (e) { errs.push(e.message); }
    }
    toast(ok ? ('已补齐 ' + ok + ' 个目标目录' + (errs.length ? '，' + errs.length + ' 个失败' : '')) : ('补齐目录失败：' + (errs[0] || '未知错误')));
    if (ok && heroAPI() && heroAPI().refreshPane) heroAPI().refreshPane(pn.side);
  }
  async function fixTrash(rec) {
    const pn = dstPane(rec); if (!pn) { toast('请先连接目标端机器，再清理冲突目标'); return; }
    const paths = Array.from(new Set((rec.failedFiles || []).map(function (f) { return f.dst; }).filter(Boolean)));
    if (!paths.length) { toast('没有可清理的目标路径'); return; }
    if (!(await confirmBox('确定把目标端 ' + paths.length + ' 个冲突/失败目标移入回收站吗？', { okText: '移入回收站' }))) return;
    try {
      const res = await api('/api/hero/failure/fix', { method: 'POST', body: JSON.stringify({ action: 'trash_paths', sid: pn.sid, paths: paths }) });
      toast('已清理 ' + (res.deleted || 0) + ' 项' + (res.errors && res.errors.length ? '，' + res.errors.length + ' 项失败' : ''));
      if (heroAPI() && heroAPI().refreshPane) heroAPI().refreshPane(pn.side);
    } catch (e) { toast('清理失败：' + e.message); }
  }
  async function fixParts(rec) {
    const pn = dstPane(rec); if (!pn) { toast('请先连接目标端机器'); return; }
    try {
      const res = await api('/api/hero/failure/fix', { method: 'POST', body: JSON.stringify({ action: 'clean_parts', sid: pn.sid, dir: rec.dstDir || pn.path || '/' }) });
      toast('已清理 ' + (res.removed || 0) + ' 个 .filebridge-part 残留文件');
      if (heroAPI() && heroAPI().refreshPane) heroAPI().refreshPane(pn.side);
    } catch (e) { toast('清理失败：' + e.message); }
  }

  // ---------- 传输回放 ----------
  function stopReplay() {
    if (replayState && replayState.raf) cancelAnimationFrame(replayState.raf);
    replayState = null; replayCanvas = null;
  }
  async function renderReplay() {
    const p = panel('replay'); if (!p) return;
    p.replaceChildren();
    p.append(headBar('传输航道回放', '回放每次传输的进度、速度和文件流航道；旧记录会自动合成时间线', [E('button', { class: 'btn small', text: '刷新', onclick: function () { loadReplayList(); } })]));
    p.append(E('div', { class: 'hero-empty', text: '正在加载历史任务…' }));
    await loadReplayList();
  }
  async function loadReplayList() {
    const p = panel('replay'); if (!p) return;
    let items = [];
    try { const h = await api('/api/history'); items = (h.items || []).slice(0, 60); } catch (e) { /* ignore */ }
    replayRecords = items;
    if (tab !== 'replay') return;
    p.replaceChildren();
    p.append(headBar('传输航道回放', '回放每次传输的进度、速度和文件流航道；旧记录会自动合成时间线', [E('button', { class: 'btn small', text: '刷新', onclick: function () { loadReplayList(); } })]));
    if (!items.length) { p.append(E('div', { class: 'hero-empty', text: '还没有传输历史记录，完成一次传输后即可在这里回放航道。' })); return; }
    const wrap = E('div', { class: 'hero-replay-wrap' });
    const list = E('div', { class: 'hero-replay-list' });
    const stage = E('div', { class: 'hero-replay-stage' }, E('div', { class: 'hero-empty', text: '选择一个历史任务开始回放' }));
    wrap.append(list, stage); p.append(wrap);
    const sel = replaySelection || items[0].id;
    items.forEach(function (rec) {
      const it = E('div', { class: 'hero-replay-item' + (rec.id === sel ? ' active' : ''), dataset: { rid: rec.id } },
        E('div', { class: 'rt', text: (rec.srcLabel || '源') + ' → ' + (rec.dstLabel || '目标') }),
        E('div', { class: 'rs', text: fmtTime(rec.createdAt) + ' · ' + fmtBytes(rec.doneBytes || 0) + ' · ' + (rec.status === 'done' ? '完成' : rec.status === 'canceled' ? '取消' : '失败') }));
      it.addEventListener('click', function () { selectReplay(rec.id); });
      list.append(it);
    });
    selectReplay(sel);
  }
  async function selectReplay(id) {
    replaySelection = id;
    if (!hub) return;
    const stage = hub.querySelector('.hero-replay-stage'); if (!stage) return;
    hub.querySelectorAll('.hero-replay-item').forEach(function (el) { el.classList.toggle('active', el.dataset.rid === id); });
    try {
      const d = await api('/api/hero/replay?id=' + encodeURIComponent(id));
      if (tab !== 'replay') return;
      buildReplay(stage, d.record, d.timeline || []);
    } catch (e) { stage.replaceChildren(E('div', { class: 'hero-empty', text: '加载回放失败：' + e.message })); }
  }
  function buildReplay(stage, rec, timeline) {
    stopReplay(); stage.replaceChildren();
    const cv = E('canvas', { class: 'hero-replay-canvas' }); replayCanvas = cv;
    const playBtn = E('button', { class: 'btn small primary', text: '▶ 播放回放' });
    const restart = E('button', { class: 'btn small', text: '↺ 从头' });
    const slider = E('input', { class: 'hero-replay-progress', type: 'range', min: '0', max: '100', value: '0' });
    const speedSel = E('select', { class: 'btn small' }, E('option', { value: '1', text: '1×' }), E('option', { value: '2', text: '2×' }), E('option', { value: '4', text: '4×' }));
    const clock = E('span', { class: 'hero-pocket-meta', text: '00:00 / 00:00' });
    const stats = E('div', { class: 'hero-replay-stats' });
    stage.append(E('div', { class: 'hero-card-head' },
      E('strong', { text: (rec.srcLabel || '源') + ' → ' + (rec.dstLabel || '目标') }),
      E('span', { class: 'hero-pill ' + (rec.status === 'done' ? 'green' : rec.status === 'canceled' ? 'orange' : 'red'), text: rec.status === 'done' ? '完成' : rec.status === 'canceled' ? '已取消' : '失败' }),
      E('span', { class: 'hero-pill', text: fmtTime(rec.createdAt) })),
      cv, E('div', { class: 'hero-replay-controls' }, playBtn, restart, slider, speedSel, clock), stats);
    const dur = Math.max(1200, (rec.finishedAt - rec.createdAt) * 1000 || timeline.length * 450 || 2400);
    replayState = { rec: rec, timeline: timeline, pos: 0, playing: false, speed: 1, dur: dur, raf: 0, lastTs: 0, achDone: false, playBtn: playBtn, restart: restart, slider: slider, clock: clock, stats: stats, cv: cv };
    function clockStr(ms) { const s = Math.max(0, Math.round(ms / 1000)); return String(Math.floor(s / 60)).padStart(2, '0') + ':' + String(s % 60).padStart(2, '0'); }
    function pointAt(frac) {
      const tl = replayState.timeline;
      if (!tl || !tl.length) return { done: rec.doneBytes || 0, total: rec.totalBytes || 0, speed: 0, doneFiles: rec.doneFiles || 0, files: rec.totalFiles || 0, status: rec.status };
      if (tl.length === 1) return tl[0];
      const idx = Math.max(0, Math.min(tl.length - 1, frac * (tl.length - 1))), i0 = Math.floor(idx), i1 = Math.min(tl.length - 1, i0 + 1), f = idx - i0;
      const a = tl[i0], b = tl[i1];
      return { done: a.done + (b.done - a.done) * f, total: b.total || a.total || rec.totalBytes || 0, speed: a.speed + (b.speed - a.speed) * f, doneFiles: a.doneFiles + (b.doneFiles - a.doneFiles) * f, files: b.files || a.files || rec.totalFiles || 0, status: frac >= 0.999 ? rec.status : (a.status || rec.status) };
    }
    function draw(frac) {
      if (!replayState) return;
      const dpr = Math.min(2, window.devicePixelRatio || 1), W = cv.clientWidth || 520, H = cv.clientHeight || 190;
      if (cv.width !== Math.round(W * dpr) || cv.height !== Math.round(H * dpr)) { cv.width = Math.round(W * dpr); cv.height = Math.round(H * dpr); }
      const ctx = cv.getContext('2d'); ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      const bg = ctx.createLinearGradient(0, 0, W, H); bg.addColorStop(0, '#071025'); bg.addColorStop(0.55, '#10183f'); bg.addColorStop(1, '#261a5c');
      ctx.fillStyle = bg; ctx.fillRect(0, 0, W, H);
      for (let i = 0; i < 34; i++) { ctx.fillStyle = 'rgba(191,219,254,' + (0.08 + (i % 5) * 0.03) + ')'; ctx.beginPath(); ctx.arc((i * 97.13) % W, (i * 53.7) % H, 1, 0, Math.PI * 2); ctx.fill(); }
      const x0 = 48, x1 = W - 48, y = H * 0.56, cx = W / 2, cy = H * 0.24;
      const pt = function (t) { const mt = 1 - t; return { x: mt * mt * x0 + 2 * mt * t * cx + t * t * x1, y: mt * mt * y + 2 * mt * t * cy + t * t * y }; };
      ctx.save(); ctx.lineWidth = 2; ctx.strokeStyle = 'rgba(125,211,252,.22)'; ctx.beginPath(); ctx.moveTo(x0, y); ctx.quadraticCurveTo(cx, cy, x1, y); ctx.stroke(); ctx.restore();
      const p = pointAt(frac), pct = p.total > 0 ? Math.min(1, p.done / p.total) : Math.min(1, frac);
      if (pct > 0) {
        const grad = ctx.createLinearGradient(x0, 0, x1, 0); grad.addColorStop(0, '#22d3ee'); grad.addColorStop(0.55, '#818cf8'); grad.addColorStop(1, '#e879f9');
        ctx.save(); ctx.strokeStyle = grad; ctx.lineWidth = 4; ctx.shadowColor = '#38bdf8'; ctx.shadowBlur = 14; ctx.beginPath();
        const n = Math.max(2, Math.round(pct * 80));
        for (let i = 0; i <= n; i++) { const q = pt((i / n) * pct); if (i === 0) ctx.moveTo(q.x, q.y); else ctx.lineTo(q.x, q.y); }
        ctx.stroke(); ctx.restore();
      }
      [[x0, '源端', '#22d3ee'], [x1, '目标端', '#e879f9']].forEach(function (a) {
        ctx.save(); ctx.fillStyle = a[2]; ctx.shadowColor = a[2]; ctx.shadowBlur = 16; ctx.beginPath(); ctx.arc(a[0], y, 5, 0, Math.PI * 2); ctx.fill();
        ctx.shadowBlur = 0; ctx.fillStyle = '#cbd5e1'; ctx.font = '11px sans-serif'; ctx.textAlign = 'center'; ctx.fillText(a[1], a[0], y + 25); ctx.restore();
      });
      const streams = Math.max(1, Math.min(5, p.files || 1));
      for (let s = 0; s < streams; s++) for (let k = 0; k < 2; k++) {
        const ph = (s * 0.23 + k * 0.5 + frac * (1 + s * 0.12)) % 1, q = pt(ph * Math.max(0.05, pct)), oy = Math.sin(s * 2.1 + k) * 6;
        const col = s % 2 === 0 ? '125,211,252' : '232,121,249';
        const gr = ctx.createRadialGradient(q.x, q.y + oy, 0, q.x, q.y + oy, 9);
        gr.addColorStop(0, 'rgba(255,255,255,.95)'); gr.addColorStop(0.35, 'rgba(' + col + ',.8)'); gr.addColorStop(1, 'rgba(' + col + ',0)');
        ctx.fillStyle = gr; ctx.beginPath(); ctx.arc(q.x, q.y + oy, 9, 0, Math.PI * 2); ctx.fill();
      }
      const hp = pt(pct);
      ctx.save(); ctx.fillStyle = '#fff'; ctx.shadowColor = '#7dd3fc'; ctx.shadowBlur = 18; ctx.beginPath(); ctx.arc(hp.x, hp.y, 4.2, 0, Math.PI * 2); ctx.fill(); ctx.restore();
      const tl = replayState.timeline || [];
      if (tl.length > 1) {
        const maxSp = Math.max(1, ...tl.map(function (x) { return x.speed || 0; }));
        ctx.save(); ctx.strokeStyle = 'rgba(125,211,252,.55)'; ctx.lineWidth = 1.4; ctx.beginPath();
        const gw = W - 96, gh = 28, gx = 48, gy = H - 18;
        tl.forEach(function (q, i) { const fi = i / (tl.length - 1); if (fi > frac + 0.001 && frac < 0.999) return; const x = gx + fi * gw, yv = gy - ((q.speed || 0) / maxSp) * gh; if (i === 0) ctx.moveTo(x, yv); else ctx.lineTo(x, yv); });
        ctx.stroke(); ctx.restore();
      }
      ctx.save(); ctx.fillStyle = 'rgba(224,242,254,.92)'; ctx.font = '600 12px sans-serif'; ctx.textAlign = 'left'; ctx.fillText('进度 ' + Math.round(pct * 100) + '%  ·  ' + fmtBytes(p.done) + ' / ' + fmtBytes(p.total), 16, 22); ctx.restore();
      clock.textContent = clockStr(frac * dur) + ' / ' + clockStr(dur); slider.value = String(Math.round(frac * 100));
      stats.replaceChildren(
        E('span', null, '已传 ', E('b', { text: fmtBytes(p.done) }), ' / ', fmtBytes(p.total)),
        E('span', null, '速率 ', E('b', { text: fmtSpeed(p.speed) })),
        E('span', null, '文件 ', E('b', { text: Math.floor(p.doneFiles) + '/' + (p.files || rec.totalFiles || 0) })),
        E('span', null, '状态 ', E('b', { text: rec.status === 'done' ? '完成' : rec.status === 'canceled' ? '已取消' : (p.status || '运行中') })));
    }
    function tick(ts) {
      if (!replayState) return;
      if (replayState.playing) {
        if (!replayState.lastTs) replayState.lastTs = ts;
        replayState.pos += (ts - replayState.lastTs) * replayState.speed / replayState.dur;
        replayState.lastTs = ts;
        if (replayState.pos >= 1) { replayState.pos = 1; replayState.playing = false; replayState.playBtn.textContent = '▶ 重播'; }
        draw(replayState.pos);
      } else replayState.lastTs = 0;
      replayState.raf = requestAnimationFrame(tick);
    }
    playBtn.addEventListener('click', function () {
      if (!replayState) return;
      if (replayState.pos >= 1) replayState.pos = 0;
      replayState.playing = !replayState.playing; replayState.playBtn.textContent = replayState.playing ? '⏸ 暂停' : '▶ 播放回放';
      if (replayState.playing && !replayState.achDone) { replayState.achDone = true; addMetric('replays', 1); }
    });
    restart.addEventListener('click', function () { if (!replayState) return; replayState.pos = 0; replayState.playing = true; replayState.lastTs = 0; replayState.playBtn.textContent = '⏸ 暂停'; draw(0); });
    slider.addEventListener('input', function () { if (!replayState) return; replayState.pos = Math.max(0, Math.min(1, Number(slider.value) / 100)); replayState.playing = false; replayState.playBtn.textContent = '▶ 播放回放'; draw(replayState.pos); });
    speedSel.addEventListener('change', function () { if (replayState) replayState.speed = Number(speedSel.value) || 1; });
    draw(0); replayState.raf = requestAnimationFrame(tick);
  }

  // ---------- 成就堂 ----------
  function renderAch() {
    const p = panel('ach'); if (!p) return;
    p.replaceChildren();
    const unlocked = Object.keys(achState.unlocked).length, c = achState.counters || {};
    p.append(headBar('侠客成就堂', '完成传输、清理、扫描、快传与探索动作可解锁徽章；默认静音，可在此开启轻量剑鸣音效', [
      E('button', { class: 'btn small', text: achState.sound ? '音效：开' : '音效：关', onclick: function () { achState.sound = !achState.sound; saveAchState(); renderAch(); toast(achState.sound ? '已开启轻量剑鸣音效' : '已关闭音效'); } })
    ]));
    p.append(E('div', { class: 'hero-ach-summary' },
      E('div', { class: 'hero-ach-stat' }, E('span', { text: '已解锁徽章' }), E('b', { text: unlocked + ' / ' + ACH_DEFS.length })),
      E('div', { class: 'hero-ach-stat' }, E('span', { text: '累计完成传输' }), E('b', { text: String(c.transfers || 0) + ' 次' })),
      E('div', { class: 'hero-ach-stat' }, E('span', { text: '累计传输数据' }), E('b', { text: fmtBytes(c.bytes || 0) })),
      E('div', { class: 'hero-ach-stat' }, E('span', { text: '累计传输文件' }), E('b', { text: String(c.files || 0) + ' 个' }))));
    const grid = E('div', { class: 'hero-ach-grid' });
    ACH_DEFS.forEach(function (a) {
      const un = !!achState.unlocked[a.id], cur = Number(c[a.metric] || 0), pct = Math.max(0, Math.min(100, Math.round(cur / a.target * 100)));
      grid.append(E('div', { class: 'hero-ach ' + (un ? 'unlocked' : 'locked') },
        E('div', { class: 'badge', text: un ? a.icon : '🔒' }), E('strong', { text: a.title }), E('div', { class: 'desc', text: a.desc }),
        !un ? E('div', { class: 'hero-ach-bar' }, E('i', { style: { width: pct + '%' } })) : null,
        !un ? E('div', { class: 'time', text: a.bytes ? fmtBytes(cur) + ' / ' + fmtBytes(a.target) : cur + ' / ' + a.target }) : null,
        un ? E('div', { class: 'time', text: '解锁于 ' + fmtTime(Math.floor(achState.unlocked[a.id] / 1000)) }) : null));
    });
    p.append(grid);
    const tr = E('div', { class: 'hero-theme-row' }, E('strong', { text: '侠客主题配色' }));
    THEMES.forEach(function (t) {
      const dot = E('span', { class: 'hero-theme-dot' + (achState.theme === t.id ? ' active' : ''), title: t.name, style: { background: t.color } });
      dot.addEventListener('click', function () { applyTheme(t.id); addMetric('themes', 1); renderAch(); toast('已切换主题：' + t.name); });
      tr.append(dot);
    });
    tr.append(E('span', { class: 'hero-tip', text: '点圆点切换配色；下方为 6 套完整全局装饰主题（含专属背景、边框、字体与动态场景）' }));
    p.append(tr);
    const decorGrid = E('div', { class: 'hero-decor-grid' });
    THEMES.filter(function (t) { return t.decor; }).forEach(function (decor) {
      const active = achState.theme === decor.id;
      const card = E('div', { class: 'hero-decor-card' },
        E('div', { class: 'preview preview-' + decor.id }),
        E('div', { style: { flex: '1', minWidth: '170px' } },
          E('strong', { text: '全局装饰主题 · ' + decor.name }),
          E('div', { class: 'desc', text: decor.desc || '' })),
        E('button', { class: 'btn small ' + (active ? '' : 'primary'), text: active ? '已应用' : '应用' + decor.name, onclick: function () {
          applyTheme(decor.id); addMetric('themes', 1); renderAch(); toast('已应用全局装饰主题：' + decor.name);
        } }));
      decorGrid.append(card);
    });
    p.append(decorGrid);
    p.append(E('div', { class: 'hero-ach-reset' }, E('button', { class: 'btn small danger', text: '重置成就与主题', onclick: async function () {
      if (!(await confirmBox('确定重置侠客成就、统计与主题配色吗？'))) return;
      achState = { unlocked: {}, counters: {}, theme: 'star', sound: achState.sound }; saveAchState(); applyTheme('star'); renderAch(); toast('已重置成就与主题');
    } })));
  }

  // ---------- Ctrl+K 全局命令面板 ----------
  let pal = null, palInput = null, palList = null, palItems = [], palIndex = 0, palHistory = [];
  const STATIC_CMDS = [
    { group: '百宝袋', icon: '📡', title: '打开 空间雷达', desc: '扫描双端目录热力图、大文件与重复文件', tag: '百宝袋', kw: '空间 雷达 占用 大文件 重复 清理 radar space', run: function () { openHub('radar'); } },
    { group: '百宝袋', icon: '🎒', title: '打开 快传口袋', desc: '跨设备发送文本、截图、小文件，支持提取码', tag: '百宝袋', kw: '快传 口袋 截图 文件 提取码 pocket', run: function () { openHub('pocket'); } },
    { group: '百宝袋', icon: '🛠', title: '打开 失败自愈中心', desc: '自动归因失败原因并一键修复', tag: '百宝袋', kw: '失败 自愈 错误 修复 诊断 failure retry', run: function () { openHub('failure'); } },
    { group: '百宝袋', icon: '⏪', title: '打开 传输回放', desc: '回放历史传输航道、速度与文件流', tag: '百宝袋', kw: '回放 航道 历史 传输 replay', run: function () { openHub('replay'); } },
    { group: '百宝袋', icon: '🏅', title: '打开 成就堂', desc: '查看侠客徽章、统计、主题与音效', tag: '百宝袋', kw: '成就 徽章 主题 皮肤 音效 achievement theme', run: function () { openHub('ach'); } },
    { group: '功能', icon: '📊', title: '打开 仪表盘', desc: '实时速率曲线与队列状态', tag: '页面', kw: '仪表盘 速度 曲线 dashboard', run: function () { const b = $('#btnDashboard'); if (b) b.click(); } },
    { group: '功能', icon: '📋', title: '打开 共享剪贴板', desc: '暂存文本并在其他设备读取', tag: '页面', kw: '剪贴板 文本 clipboard', run: function () { const b = $('#btnClipboard'); if (b) b.click(); } },
    { group: '功能', icon: '🧺', title: '打开 传输篮', desc: '跨目录收集文件后统一发送', tag: '页面', kw: '传输篮 basket', run: function () { const b = $('#btnBasket'); if (b) b.click(); } },
    { group: '功能', icon: '🗂', title: '打开 任务历史', desc: '任务队列、传输历史、审计与定时同步', tag: '页面', kw: '任务 历史 队列 审计 tasks history', run: function () { if (heroAPI() && heroAPI().openTasks) heroAPI().openTasks('history'); } },
    { group: '功能', icon: '✨', title: '打开 AI 助手', desc: 'AI 规划传输、搜索、解读与诊断', tag: '页面', kw: 'ai 助手 智能', run: function () { const b = $('#btnAi'); if (b) b.click(); } },
    { group: '功能', icon: '🎨', title: '切换侠客主题', desc: '在星夜 / 青霜 / 紫电 / 墨金 / 绯霞 / 青岚 / 水墨江湖 / 星域剑阵 / 绯樱侠影 / 赛博江湖 / 竹林听风 / 雪夜孤侠间轮换', tag: '彩蛋', kw: '主题 配色 皮肤 切换 theme', run: function () {
      const idx = THEMES.findIndex(function (t) { return t.id === achState.theme; }), next = THEMES[(idx + 1) % THEMES.length];
      applyTheme(next.id); addMetric('themes', 1); toast('已切换主题：' + next.name);
    } },
    { group: '功能', icon: '🧘', title: '切换禅模式', desc: '只保留双栏文件与传输', tag: '快捷键', kw: '禅模式 zen 简洁', run: function () { const b = $('#btnZen'); if (b) b.click(); } }
  ];
  function ensurePal() {
    if (pal) return;
    pal = E('div', { id: 'heroPalette', class: 'hidden', attrs: { role: 'dialog', 'aria-modal': 'true', 'aria-label': '全局命令面板' } });
    const box = E('div', { class: 'hero-palette-box' });
    palInput = E('input', { class: 'hero-palette-input', placeholder: '输入命令或搜索：如“把最近修改的日志传到右边”“打开空间雷达”“失败的任务”', spellcheck: false, autocomplete: 'off' });
    palList = E('div', { class: 'hero-palette-list' });
    box.append(
      E('div', { class: 'hero-palette-input-wrap' }, E('span', { class: 'glyph', text: '⌘' }), palInput, E('span', { class: 'hero-palette-hint', text: 'Ctrl+K 打开 / 关闭' })),
      palList,
      E('div', { class: 'hero-palette-foot' }, E('span', { text: '↑↓ 选择' }), E('span', { text: 'Enter 执行' }), E('span', { text: 'Esc 关闭' }), E('span', { text: '支持“传到左边/右边”“失败任务”“打开某文件”等自然语言' })));
    pal.append(box); document.body.append(pal);
    pal.addEventListener('click', function (ev) { if (ev.target === pal) closePalette(); });
    palInput.addEventListener('input', function () { palIndex = 0; renderPaletteList(); });
    palInput.addEventListener('keydown', function (ev) {
      if (ev.key === 'ArrowDown') { ev.preventDefault(); if (palItems.length) { palIndex = (palIndex + 1) % palItems.length; paintPalette(); scrollPalActive(); } }
      else if (ev.key === 'ArrowUp') { ev.preventDefault(); if (palItems.length) { palIndex = (palIndex - 1 + palItems.length) % palItems.length; paintPalette(); scrollPalActive(); } }
      else if (ev.key === 'Enter') { ev.preventDefault(); runPaletteItem(palItems[palIndex]); }
      else if (ev.key === 'Escape') { ev.preventDefault(); closePalette(); }
    });
  }
  function openPalette() {
    ensurePal(); pal.classList.remove('hidden'); palInput.value = ''; palIndex = 0;
    renderPaletteList(); setTimeout(function () { palInput.focus(); }, 20);
    api('/api/history').then(function (d) { palHistory = (d.items || []).slice(0, 15); if (!pal.classList.contains('hidden') && palInput.value.trim()) renderPaletteList(); }).catch(function () {});
  }
  function closePalette() { if (pal) pal.classList.add('hidden'); }
  function scrollPalActive() { const el = palList && palList.querySelector('.hero-palette-item.active'); if (el && el.scrollIntoView) el.scrollIntoView({ block: 'nearest' }); }
  function paletteSources(q) {
    const out = [];
    const ps = heroAPI() && heroAPI().getPanes ? heroAPI().getPanes() : [];
    const activeSide = heroAPI() && heroAPI().currentSide ? heroAPI().currentSide() : 'A';
    // 自然语言：把匹配文件传到左边/右边
    if (q) {
      const toRight = /(传|发|复制|复制到|移动).*(右边|右侧|右栏|面板\s*B|B\s*端)/i.test(q);
      const toLeft = /(传|发|复制|复制到|移动).*(左边|左侧|左栏|面板\s*A|A\s*端)/i.test(q);
      if (toRight || toLeft) {
        const to = toRight ? 'B' : 'A', from = to === 'B' ? 'A' : 'B';
        const src = ps.find(function (p) { return p.side === from && p.connected; });
        const dst = ps.find(function (p) { return p.side === to && p.connected; });
        if (src && dst) {
          const cleaned = q.replace(/(把|请|帮我|将|传到|发送到|复制到|移动到|右边|右侧|右栏|左边|左侧|左栏|最近|最新|修改的?|改动的?|文件|目录|所有|这些|那些|面板|[AB]端|的)/g, ' ').trim();
          const tokens = cleaned.split(/\s+/).filter(Boolean);
          const isRecent = /最近|最新|修改|改动/.test(q);
          const wantsLog = /日志|log/.test(q.toLowerCase());
          let entries = (src.entries || []).filter(function (e) { return !e.isDir; });
          if (wantsLog) entries = entries.filter(function (e) { return /\.log$/i.test(e.name) || /日志|log/i.test(e.name); });
          if (tokens.length) entries = entries.filter(function (e) { const low = e.name.toLowerCase(); return tokens.some(function (t) { return low.indexOf(t.toLowerCase()) !== -1; }); });
          if (isRecent) entries.sort(function (a, b) { return (b.mtime || 0) - (a.mtime || 0); });
          const picked = entries.slice(0, isRecent ? 3 : 50);
          out.push({
            group: '智能指令', icon: '⚡', title: '把 ' + (picked.length ? picked.slice(0, 2).map(function (e) { return e.name; }).join('、') + (picked.length > 2 ? ' 等 ' + picked.length + ' 项' : '') : '匹配文件') + ' 传到' + (to === 'B' ? '右边' : '左边'),
            desc: picked.length ? ('来源：' + src.label + ' · ' + (isRecent ? '按最近修改排序' : '匹配关键词') + ' → ' + dst.path) : '当前目录没有找到匹配文件', tag: '执行', kw: q,
            run: function () {
              if (!picked.length) { toast('没有找到匹配的文件，请换一个关键词'); return; }
              if (heroAPI() && heroAPI().selectPaths) heroAPI().selectPaths(from, picked.map(function (e) { return e.path; }));
              if (heroAPI() && heroAPI().startTransfer) { heroAPI().startTransfer(from, to); toast('已选中 ' + picked.length + ' 项并发起传输'); }
            }
          });
        }
      }
      const pathMatch = q.match(/(?:打开|进入|cd|跳转)\s*(\/[^\s]+|~[^\s]*)/i);
      if (pathMatch) {
        const targetPath = pathMatch[1];
        const side = /(左边|左侧|B端)/.test(q) ? 'B' : activeSide;
        out.push({ group: '智能指令', icon: '📂', title: '打开路径 ' + targetPath, desc: '在' + (side === 'A' ? '左侧' : '右侧') + '面板进入该路径', tag: '执行', kw: q,
          run: function () { if (heroAPI() && heroAPI().navigate) heroAPI().navigate(side, targetPath); else if (heroAPI() && heroAPI().openEntry) heroAPI().openEntry(side, targetPath, true); } });
      }
      if (/失败|错误|报错|自愈/.test(q)) {
        out.push({ group: '智能指令', icon: '🛠', title: '打开失败自愈中心', desc: '查看失败原因归因与一键修复', tag: '执行', kw: q, run: function () { openHub('failure'); } });
      }
      if (/空间|占用|大文件|重复|磁盘|清理/.test(q)) {
        out.push({ group: '智能指令', icon: '📡', title: '打开空间雷达并扫描', desc: '扫描双端目录热力图与重复文件', tag: '执行', kw: q, run: function () { openHub('radar', { radarAuto: true }); } });
      }
    }
    return out;
  }
  function buildPaletteItems(q) {
    const query = (q || '').trim();
    const low = query.toLowerCase();
    const items = [];
    if (query) items.push.apply(items, paletteSources(query));
    const score = function (text) {
      const t = text.toLowerCase();
      if (!low) return 1;
      if (t.indexOf(low) !== -1) return 100;
      const toks = low.split(/\s+/).filter(Boolean);
      let s = 0;
      for (const k of toks) if (t.indexOf(k) !== -1) s += 10;
      return s;
    };
    const cmds = STATIC_CMDS.map(function (c) {
      return Object.assign({}, c, { _score: low ? Math.max(score(c.title), score(c.desc), score(c.kw)) : 1 });
    }).filter(function (c) { return !low || c._score > 0; }).sort(function (a, b) { return b._score - a._score; });
    const ps = heroAPI() && heroAPI().getPanes ? heroAPI().getPanes() : [];
    const fileItems = [];
    if (low || !query) {
      ps.filter(function (p) { return p.connected; }).forEach(function (p) {
        (p.entries || []).slice(0, 400).forEach(function (e) {
          const text = e.name + ' ' + e.path;
          const sc = low ? score(text) : 0;
          if (low && sc <= 0) return;
          fileItems.push({
            group: (p.side === 'A' ? '左侧文件' : '右侧文件') + ' · ' + p.path, icon: e.isDir ? '📁' : '📄',
            title: e.name, desc: e.path + (e.isDir ? '' : ' · ' + fmtBytes(e.size)), tag: e.isDir ? '目录' : '文件', kw: text, _score: sc,
            run: function () { if (heroAPI() && heroAPI().openEntry) heroAPI().openEntry(p.side, e.path, !!e.isDir); }
          });
        });
      });
      fileItems.sort(function (a, b) { return b._score - a._score; });
    }
    const histItems = [];
    if (low) {
      palHistory.forEach(function (rec) {
        const text = (rec.srcLabel || '') + ' ' + (rec.dstLabel || '') + ' ' + (rec.dstDir || '') + ' ' + (rec.status || '') + ' ' + (rec.message || '');
        const sc = score(text);
        if (sc > 0) histItems.push({ group: '历史任务', icon: '⏪', title: (rec.srcLabel || '源') + ' → ' + (rec.dstLabel || '目标'), desc: fmtTime(rec.createdAt) + ' · ' + fmtBytes(rec.doneBytes || 0) + ' · ' + (rec.status === 'done' ? '完成' : '失败/取消'), tag: '回放', kw: text, _score: sc,
          run: function () { openHub('replay', { replayId: rec.id }); } });
      });
      histItems.sort(function (a, b) { return b._score - a._score; });
    }
    items.push.apply(items, cmds.slice(0, low ? 8 : STATIC_CMDS.length));
    items.push.apply(items, fileItems.slice(0, low ? 20 : 0));
    items.push.apply(items, histItems.slice(0, 8));
    return items.slice(0, 60);
  }
  function renderPaletteList() {
    if (!pal) return;
    palItems = buildPaletteItems(palInput.value);
    if (!palItems.length) {
      palList.replaceChildren(E('div', { class: 'hero-empty', text: '没有匹配的命令或文件，试试“打开空间雷达”“传到右边”或输入文件名关键词' }));
      return;
    }
    if (palIndex >= palItems.length) palIndex = 0;
    paintPalette();
  }
  function paintPalette() {
    palList.replaceChildren();
    let lastGroup = '';
    palItems.forEach(function (it, idx) {
      if (it.group !== lastGroup) { palList.append(E('div', { class: 'hero-palette-group', text: it.group })); lastGroup = it.group; }
      const el = E('div', { class: 'hero-palette-item' + (idx === palIndex ? ' active' : '') },
        E('div', { class: 'ico', text: it.icon || '⚡' }),
        E('div', { class: 'txt' }, E('strong', { text: it.title }), E('span', { text: it.desc || '' })),
        it.tag ? E('span', { class: 'tag', text: it.tag }) : null);
      el.addEventListener('mouseenter', function () { palIndex = idx; paintPalette(); });
      el.addEventListener('click', function () { runPaletteItem(it); });
      palList.append(el);
    });
  }
  function runPaletteItem(it) {
    if (!it) return;
    closePalette();
    try {
      it.run();
      addMetric('paletteUses', 1);
    } catch (e) { toast(e.message); }
  }

  // ---------- 顶部入口与初始化 ----------
  function injectTopButtons() {
    const nav = $('.tool-nav'); if (!nav || $('#btnHeroHub')) return;
    const hubBtn = E('button', { id: 'btnHeroHub', class: 'btn hero-kit-btn', title: '侠客百宝袋：空间雷达、快传口袋、失败自愈、传输回放与成就堂' },
      E('span', { text: '侠客百宝袋' }), E('span', { class: 'hero-kit-dot' }));
    hubBtn.addEventListener('click', function () { openHub('radar'); });
    const palBtn = E('button', { id: 'btnHeroPalette', class: 'btn', title: '全局命令面板（Ctrl+K）' }, '命令 ⌘K');
    palBtn.addEventListener('click', openPalette);
    const zen = $('#btnZen');
    if (zen) nav.insertBefore(hubBtn, zen), nav.insertBefore(palBtn, zen);
    else { nav.append(hubBtn); nav.append(palBtn); }
  }
  function initHero() {
    injectTopButtons();
    applyTheme(achState.theme);
    ensureHub();
    ensurePaletteIfNeeded();
    seedHistory();
    window.addEventListener('resize', positionLane);
    document.addEventListener('keydown', function (ev) {
      if (ev.key === 'Escape') {
        if (pal && !pal.classList.contains('hidden')) { closePalette(); return; }
        if (hub && !hub.classList.contains('hidden')) { closeHub(); }
      }
    });
    setInterval(pollLane, 700);
    setInterval(pollHistoryWatch, 2500);
  }
  function ensurePaletteIfNeeded() { ensurePal(); }
  window.FBHeroPalette = function () {
    ensurePal();
    if (pal.classList.contains('hidden')) openPalette(); else closePalette();
  };
  window.FBHeroOpenHub = openHub;
  window.FBHeroAchievement = addMetric;

  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', initHero);
  else setTimeout(initHero, 0);
})();
