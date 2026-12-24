function initDesk() {
  const root = document.documentElement, panes = document.querySelector('.panes');
  if (!panes || root.dataset.desk) return;
  const sides = ['A','B'], trees = {}, sessions = () => sides.flatMap(k => state.sessions[k]);
  let drag, clip, busy, anchors, ratio = 50;
  function el(parent, tag, cls, text) {
    const n = document.createElement(tag); n.className = cls; n.textContent = text || ''; parent.append(n); return n;
  }
  function button(parent, label, fn) {
    const b = el(parent,'button','dk-btn',label); b.type = 'button';
    b.onclick = ev => { ev.stopPropagation(); Promise.resolve().then(() => fn(b)).catch(e => toast(e.message)); }; return b;
  }
  function dialog(title) {
    const d = el(document.body,'dialog','dk-dialog');
    button(d,'关闭',() => d.close()); el(d,'strong','',title); d.onclose = () => d.remove(); d.showModal(); return d;
  }
  const tools = el(document.querySelector('.topbar'),'div','dk-tools');
  const themes = {auto:'跟随系统',light:'浅色',dark:'深色'};
  const system = matchMedia('(prefers-color-scheme: dark)');
  let mode = readStore('desk.theme','auto');
  const theme = button(tools,'',() => { mode = {auto:'light',light:'dark',dark:'auto'}[mode] || 'auto'; writeStore('desk.theme',mode); paint(); });
  function paint() { root.dataset.desk = mode === 'auto' ? (system.matches ? 'dark':'light') : mode; theme.textContent = themes[mode]; }
  system.addEventListener('change',paint); paint();
  const focus = button(tools,'专注',async () => {
    const on = root.classList.toggle('dk-focus'); focus.textContent = on ? '退出专注':'专注';
    if (on) await root.requestFullscreen?.().catch(() => {}); else if (document.fullscreenElement) await document.exitFullscreen();
  });
  document.addEventListener('fullscreenchange',() => { if (!document.fullscreenElement) { root.classList.remove('dk-focus'); focus.textContent = '专注'; } });
  const link = button(tools,'联动',() => {
    if (!anchors && !sides.every(k => state[k].connected)) return toast('请先连接双栏');
    anchors = anchors ? null : sides.map(k => ({s:state[k],base:state[k].path,last:state[k].path}));
    link.setAttribute('aria-pressed',String(!!anchors));
  });
  function follow(k) {
    if (!anchors) return;
    const i = sides.indexOf(k), a = anchors[i], b = anchors[1-i];
    if (anchors.some((v,j) => state[sides[j]] !== v.s || !v.s.connected)) { anchors = null; link.setAttribute('aria-pressed','false'); return; }
    const p = a.s.path, prefix = a.base.replace(/\/$/,'') + '/';
    if (p === a.last) return;
    a.last = p;
    if (p !== a.base && !p.startsWith(prefix)) return toast('已超出联动根目录');
    b.last = p === a.base ? b.base : joinRemotePath(b.base,p.slice(prefix.length));
    if (b.last !== b.s.path) loadList(sides[1-i],b.last);
  }
  function resize(value) { ratio = Math.max(20,Math.min(80,value)); panes.style.setProperty('--dk-cols',ratio+'fr auto '+(100-ratio)+'fr'); }
  const grip = el(panes.children[1],'div','dk-grip'); grip.title = '拖动调整双栏，双击复位';
  grip.onpointerdown = e => grip.setPointerCapture(e.pointerId);
  grip.onpointermove = e => { if (grip.hasPointerCapture(e.pointerId)) resize(100*(e.clientX-panes.getBoundingClientRect().left)/panes.clientWidth); };
  grip.ondblclick = () => resize(50);
  function activate(k,s) {
    const list = state.sessions[k]; if (!list.length) list.push(newSideState());
    state.activeIdx[k] = Math.max(0,list.indexOf(s)); state[k] = list[state.activeIdx[k]]; syncPaneDom(k); saveTabs(k);
  }
  button(tools,'保存布局',() => {
    const columns = sides.map(k => ({index:state.activeIdx[k],tree:!trees[k].hidden,tabs:state.sessions[k].map(s => ({key:s.connKey,path:s.path}))}));
    writeStore('desk.space',{columns,ratio}); toast('工作空间已保存');
  });
  button(tools,'恢复布局',async () => {
    const space = readStore('desk.space',null); if (!space) return toast('暂无工作空间');
    const pool = sessions(), jobs = [];
    const lists = space.columns.map(c => c.tabs.map(t => {
      const i = pool.findIndex(s => s.connKey === t.key); if (i < 0) return null;
      const s = pool.splice(i,1)[0]; if (s.connected) jobs.push([s,t.path]); return s;
    }));
    if (lists.flat().includes(null)) return toast('请先重新连接保存时的会话');
    anchors = null; link.setAttribute('aria-pressed','false'); resize(space.ratio);
    sides.forEach((k,i) => { lists[i].push(...state.sessions[k].filter(s => pool.includes(s))); state.sessions[k] = lists[i]; trees[k].hidden = !space.columns[i].tree; });
    sides.forEach((k,i) => activate(k,lists[i][space.columns[i].index]));
    for (const [s,path] of jobs) {
      const data = await api('/api/list?' + new URLSearchParams({sid:s.sid,path}));
      Object.assign(s,{path:data.path,parent:data.parent,entries:data.entries,selected:new Set()});
      sides.forEach(k => { if (state[k] === s) syncPaneDom(k); saveTabs(k); });
    }
  });
  async function preview(s,e,type) {
    if (e.size > 64*1024*1024) return toast('预览限 64 MiB');
    const d = dialog(e.name), controller = new AbortController(); let url;
    d.addEventListener('close',() => { controller.abort(); if (url) URL.revokeObjectURL(url); });
    const msg = el(d,'p','','加载中…');
    const r = await fetch('/api/download?' + new URLSearchParams({sid:s.sid,path:e.path}),{signal:controller.signal});
    if (!r.ok) { msg.textContent = '无法预览'; return; }
    const blob = await r.blob(); if (!d.open) return;
    const media = el(d,type,'dk-media'); media.controls = true; media.title = e.name;
    url = URL.createObjectURL(type === 'iframe' ? blob.slice(0,blob.size,'application/pdf') : blob); media.src = url; msg.remove();
  }
  async function disk(k) {
    const s = state[k], items = (s.selected.size ? selectedEntries(k) : s.entries).map(e => ({...e}));
    const d = dialog('磁盘占用'), msg = el(d,'p','','统计中…');
    for (const e of items) if (e.isDir) {
      if (!d.open) return;
      const stat = await api('/api/du',{method:'POST',body:JSON.stringify({sid:s.sid,paths:[e.path]})});
      e.size = stat.bytes; if (stat.truncated) e.name += '（截断）';
    }
    const sum = xs => xs.reduce((n,e) => n+e.size,0); msg.textContent = fmtBytes(sum(items));
    function split(xs,x,y,w,h) {
      if (!xs.length) return;
      if (xs.length === 1) {
        const e = xs[0], tile = el(map,'div','dk-tile',e.name+' '+fmtBytes(e.size)); tile.title = tile.textContent;
        Object.assign(tile.style,{left:x+'%',top:y+'%',width:w+'%',height:h+'%',background:`hsl(${(map.childElementCount*47)%360} 54% 36%)`}); return;
      }
      const total = sum(xs); let n = 0, i = 0; while (n < total/2 && i < xs.length-1) n += xs[i++].size;
      const a = w >= h ? w*n/total : w, b = w >= h ? h : h*n/total;
      split(xs.slice(0,i),x,y,a,b); split(xs.slice(i),x+(w>=h?a:0),y+(w<h?b:0),w>=h?w-a:w,w<h?h-b:h);
    }
    const map = el(d,'div','dk-map'); split(items.filter(e => e.size>0).sort((a,b) => b.size-a.size),0,0,100,100);
  }
  for (const k of sides) {
    const {root:pane,tabBar:bar,tbody} = sideEls(k), wrap = tbody.closest('table').parentElement;
    const row = el(wrap.parentElement,'div','dk-tools'); wrap.before(row);
    const tree = trees[k] = el(row.parentElement,'nav','dk-tree'); row.after(tree); tree.hidden = true;
    function draw() {
      tree.replaceChildren(); if (tree.hidden) return;
      const s = state[k]; let parent = tree, path = '';
      for (const part of ['',...s.path.split('/').filter(Boolean)]) {
        path = part ? joinRemotePath(path,part) : '/'; const target = path;
        button(parent,part || '/',() => loadList(k,target)); parent = el(parent,'div','dk-branch');
      }
      function children(node,entries) {
        entries.filter(e => e.isDir && (s.showHidden || !e.name.startsWith('.'))).forEach(e => {
          const line = el(node,'div','');
          button(line,'+',async b => {
            if (line.nextElementSibling?.classList.contains('dk-branch')) { line.nextElementSibling.remove(); b.textContent = '+'; return; }
            b.disabled = true; try { const data = await api('/api/list?'+new URLSearchParams({sid:s.sid,path:e.path}));
              const sub = el(node,'div','dk-branch'); line.after(sub); children(sub,data.entries); b.textContent = '−';
            } finally { b.disabled = false; }
          }); button(line,e.name,() => loadList(k,e.path));
        });
      }
      children(parent,s.entries);
    }
    button(row,'目录树',() => { tree.hidden = !tree.hidden; draw(); });
    button(row,'磁盘占用',() => disk(k));
    const favKey = () => 'desk.files:'+state[k].connKey;
    button(row,'文件收藏',() => {
      const d = dialog('文件收藏'), key = favKey(), list = readStore(key,[]);
      if (!list.length) el(d,'p','','点击文件旁的星号收藏');
      list.forEach(path => { const line = el(d,'div',''); button(line,path,async () => {
        d.close(); if (await loadList(k,path.slice(0,path.lastIndexOf('/')) || '/')) {
          if (!state[k].entries.some(e => e.path === path)) return toast('文件不存在');
          state[k].selected = new Set([path]); renderSide(k);
        }
      }); button(line,'移除',() => { writeStore(key,readStore(key,[]).filter(x => x !== path)); line.remove(); renderSide(k); }); });
    });
    function decorate() {
      const s = state[k]; follow(k); draw(); if (!s.connected) return;
      const files = visibleEntries(s), key = favKey(), saved = new Set(readStore(key,[]));
      tbody.querySelectorAll('.ficon').forEach((icon,i) => {
        const e = files[i]; if (!e || e.isDir || icon.dataset.dk) return; icon.dataset.dk = '1';
        const ext = e.name.split('.').pop().toLowerCase();
        const type = /^(png|jpe?g|gif|webp|bmp|avif)$/.test(ext) ? 'img' : ext === 'pdf' ? 'iframe' : /^(mp4|webm|mov|ogv)$/.test(ext) ? 'video' : '';
        if (type) { const b = button(icon.parentElement,{img:'图',iframe:'PDF',video:'▶'}[type],() => preview(s,e,type)); b.title = '缩略预览'; icon.after(b); icon.style.display = 'none'; }
        else icon.textContent = isArchiveName(e.name) ? '▤' : /^(mp3|wav|flac)$/.test(ext) ? '♪' : /^(js|go|py|html|css|json)$/.test(ext) ? '<>' : '≡';
        const star = button(icon.parentElement,saved.has(e.path)?'★':'☆',b => {
          const set = new Set(readStore(key,[])); if (!set.delete(e.path)) set.add(e.path); writeStore(key,[...set]); b.textContent = set.has(e.path)?'★':'☆';
        }); star.title = '切换文件收藏';
      });
    }
    new MutationObserver(decorate).observe(tbody,{childList:true}); decorate();
    function tabs() { bar.querySelectorAll('.tab:not(.tab-add)').forEach((tab,i) => {
      tab.draggable = true; tab.ondragstart = ev => { drag = {k,s:state.sessions[k][i]}; ev.dataTransfer.setData('application/x-desk-tab',k); }; tab.ondragend = () => { drag = null; };
    }); }
    new MutationObserver(tabs).observe(bar,{childList:true}); tabs();
    bar.ondragover = ev => { if (drag) ev.preventDefault(); };
    bar.ondrop = ev => {
      if (!drag) return; ev.preventDefault(); ev.stopPropagation();
      const {k:from,s} = drag; drag = null; const src = state.sessions[from], dst = state.sessions[k], i = src.indexOf(s); if (i < 0) return;
      const tab = ev.target.closest('.tab:not(.tab-add)'); let j = tab ? [...bar.children].indexOf(tab) + Number(ev.clientX > tab.getBoundingClientRect().left+tab.offsetWidth/2) : dst.length;
      src.splice(i,1); if (src === dst && i < j) j--; dst.splice(j,0,s);
      if (from !== k) activate(from,state[from]); activate(k,s); setActiveSide(k);
    };
    pane.addEventListener('pointerdown',() => setActiveSide(k));
  }
  document.addEventListener('keydown', ev => {
    if (ev.ctrlKey && !ev.altKey && !ev.shiftKey && !ev.metaKey && !ev.repeat && !ev.isComposing && /^[cx]$/i.test(ev.key)) fileAction(ev,ev.key.toLowerCase());
  });
  document.addEventListener('paste', ev => {
    if (!ev.clipboardData || ev.clipboardData.files.length || [...ev.clipboardData.items].some(item => item.kind === 'file' || item.type.startsWith('image/'))) return;
    fileAction(ev,'v');
  });
  async function fileAction(ev,key) {
    if (ev.defaultPrevented || ev.target.isContentEditable || ev.target.closest?.('input,textarea,select,[role=textbox],dialog,.modal') || document.querySelector('dialog[open],.modal-overlay:not(.hidden)') || !getSelection().isCollapsed) return;
    const k = state.activeSide || 'A', dst = state[k];
    if (!dst.connected || busy || state.uploading) return;
    if (key === 'c' || key === 'x') {
      const paths = selectedEntries(k).map(e => e.path); if (!paths.length) return; ev.preventDefault();
      clip = {src:dst,sid:dst.sid,paths,move:key==='x'}; toast((clip.move?'待剪切':'待复制')+paths.length+' 项'); return;
    }
    if (key !== 'v' || !clip) return; ev.preventDefault();
    const {src,sid,paths,move} = clip;
    if (!sessions().includes(src) || src.sid !== sid || !src.connected) { clip = null; return toast('源会话已失效'); }
    if ((sid === dst.sid || src.connKey === dst.connKey) && paths.some(p => dst.path === p || dst.path.startsWith(p+'/') || dst.path === (p.slice(0,p.lastIndexOf('/')) || '/'))) return toast('不能粘贴到原目录或自身内部');
    if (!confirm(`${move?'剪切（成功后删除源文件）':'复制'} ${paths.length} 项，同名自动重命名？\n${src.connKey}: ${paths.slice(0,5).join('、')}\n→ ${dst.connKey}: ${dst.path}`)) return;
    busy = true; try {
      const data = await api('/api/transfer',{method:'POST',body:JSON.stringify({srcSid:sid,dstSid:dst.sid,paths,dstDir:dst.path,move,conflict:'rename',verify:true,concurrency:Number(g.concurrency.value)||4,limitKBps:effectiveLimitKBps()})});
      if (move) clip = null; trackSubmittedJob(data); if (!data.queued) toast('已提交传输');
    } catch (e) { toast(e.message); } finally { busy = false; }
  }
  const track = g.pfill.parentElement;
  function particles() { track.classList.toggle('dk-flow',!!state.uploading || state.queueData?.active?.status === 'running'); }
  new MutationObserver(particles).observe(g.pfill,{attributes:true}); particles();
}