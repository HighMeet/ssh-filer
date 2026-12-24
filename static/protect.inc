function initProtect() {
  if (initProtect.ready) return;
  initProtect.ready = true;
  const original = api;
  const send = (action, data) => original('/api/protect', {method:'POST', body:JSON.stringify({...data, action})});
  function choose(title, rows, type) {
    return new Promise(resolve => {
      const dialog = document.createElement('dialog');
      const heading = document.createElement('h3');
      heading.textContent = title;
      const list = document.createElement('div');
      list.style.cssText = 'max-height:60vh;max-width:75vw;overflow:auto;white-space:pre-wrap;overflow-wrap:anywhere';
      for (const [value, text] of rows) {
        const label = document.createElement('label');
        label.style.display = 'block';
        if (type) {
          const input = document.createElement('input');
          Object.assign(input, {type, name:'item', value});
          label.append(input);
        }
        label.append(document.createTextNode(text));
        list.append(label);
      }
      dialog.append(heading, list);
      for (const text of ['取消','确认']) {
        const btn = document.createElement('button');
        btn.textContent = text;
        btn.onclick = () => dialog.close(text);
        dialog.append(btn);
      }
      dialog.onclose = () => {
        const values = Array.from(list.querySelectorAll(':checked'), el => el.value);
        dialog.remove();
        resolve(dialog.returnValue === '确认' ? values : null);
      };
      document.body.append(dialog);
      dialog.showModal();
    });
  }
  api = async function(url, opts) {
    if (url === '/api/transfer') {
      const report = await send('check', JSON.parse(opts.body));
      if (!await choose('传输预检，确认继续？', [['', report]])) throw new Error('已取消传输');
    }
    return original(url, opts);
  };
  const openArchive = async function(side, entry) {
    const {sid, path: dir, connected} = state[side];
    if (!connected) return toast('请先连接');
    const data = {sid, dir, path: entry.path};
    try {
      const files = await send('archive', data);
      if (!files.length) return toast('压缩包中没有可提取的普通文件');
      const names = await choose('打开压缩包：' + entry.name + '（选择要提取到 ' + dir + ' 的文件，不覆盖已有文件）', files.map(n => [n, n]), 'checkbox');
      if (!names || !names.length) return;
      await send('extract', {...data, names});
      toast('已提取 ' + names.length + ' 个文件到 ' + dir);
      if (state[side].sid === sid) await loadList(side, state[side].path);
    } catch (err) { toast(err.message); }
  };
  const originalOpenViewer = openViewer;
  openViewer = function(side, entry) {
    if (entry && !entry.isDir && isArchiveName(entry.name)) return openArchive(side, entry);
    return originalOpenViewer(side, entry);
  };
  for (const side of ['A','B']) {
    const anchor = sideEls(side).mkdir;
    const button = document.createElement('button');
    button.type = 'button';
    button.className = anchor.className;
    button.textContent = '回收站与版本';
    anchor.after(button);
    button.onclick = async () => {
      const {sid, connected} = state[side];
      if (!connected) return toast('请先连接');
      try {
        const items = await send('list', {sid});
        const rows = Object.keys(items).sort().reverse().map(id => [id, id.slice(0, 17) + ' ' + items[id]]);
        if (!rows.length) return toast('暂无回收或版本记录');
        const ids = await choose('恢复到原路径（恢复版本前会备份当前文件）', rows, 'radio');
        if (!ids || !ids.length) return;
        await send('restore', {sid, id: ids[0]});
        toast('操作成功');
        if (state[side].sid === sid) await loadList(side, state[side].path);
      } catch (err) { toast(err.message); }
    };
  }
}
