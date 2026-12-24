window.AIFormat = (() => {
  function add(parent, tag, text = '') {
    const node = document.createElement(tag);
    node.textContent = text;
    parent.appendChild(node);
    return node;
  }
  function inline(parent, text) {
    for (const part of text.split(/(`[^`]+`|\*\*[^*]+\*\*)/)) {
      if (/^`.+`$/.test(part)) add(parent, 'code', part.slice(1,-1));
      else if (/^\*\*.+\*\*$/.test(part)) add(parent, 'strong', part.slice(2,-2));
      else parent.appendChild(document.createTextNode(part));
    }
  }
  const cells = line => line.trim().replace(/^\||\|$/g, '').split('|').map(s => s.trim());
  function markdown(root, text) {
    const lines = text.split(/\r?\n/);
    let list;
    for (let i = 0; i < lines.length; i++) {
      const line = lines[i];
      const item = line.match(/^\s*([-+*]|\d+[.)])\s+(.+)/);
      if (item) {
        const tag = /^\d/.test(item[1]) ? 'ol' : 'ul';
        if (!list || list.localName !== tag) list = add(root, tag);
        inline(add(list, 'li'), item[2]);
        continue;
      }
      list = null;
      const heading = line.match(/^(#{1,6})\s+(.+)/);
      if (/^\s*```/.test(line)) {
        const start = ++i;
        while (i < lines.length && !/^\s*```\s*$/.test(lines[i])) i++;
        add(add(root, 'pre'), 'code', lines.slice(start,i).join('\n'));
      } else if (line.includes('|') && (lines[i+1] || '').includes('|') && cells(lines[i+1]).every(c => /^:?-{3,}:?$/.test(c))) {
        const table = add(root, 'table');
        const row = (s, tag) => {
          const tr = add(table, 'tr');
          cells(s).forEach(c => inline(add(tr, tag), c));
        };
        row(line, 'th'); i++;
        while ((lines[i+1] || '').includes('|')) row(lines[++i], 'td');
      } else if (heading) inline(add(root, 'h' + heading[1].length), heading[2]);
      else if (line) inline(add(root, 'div'), line);
      else add(root, 'br');
    }
  }
  function show(host, raw, copy) {
    host.textContent = '';
    const root = add(host, 'div'); root.className = 'ai-format';
    const bar = add(root, 'div');
    const body = add(root, 'div');
    const fence = raw.trim().match(/^```(?:json)?\s*\n([\s\S]*?)\n```$/i);
    let json;
    try { json = JSON.stringify(JSON.parse(fence ? fence[1] : raw), null, 2); } catch {}
    const modes = ['Markdown', 'JSON', '原文'];
    const buttons = modes.map(mode => {
      const b = add(bar, 'button', mode); b.type = 'button';
      b.onclick = () => select(mode);
      return b;
    });
    const b = add(bar, 'button', '复制原文'); b.type = 'button'; b.onclick = () => copy(raw);
    function select(mode) {
      buttons.forEach((btn,i) => btn.setAttribute('aria-pressed', String(modes[i] === mode)));
      body.textContent = '';
      if (mode === 'Markdown') return markdown(body, raw);
      if (mode === 'JSON' && json === undefined) add(body, 'strong', 'JSON 解析失败，显示原文');
      add(body, 'pre', mode === 'JSON' && json !== undefined ? json : raw);
    }
    select(json !== undefined ? 'JSON' : /^\s*(?:#{1,6}\s|```|[-+*]\s|\d+[.)]\s|\|)|\*\*[^*]+\*\*|`[^`]+`|\|\s*:?-{3,}/m.test(raw) ? 'Markdown' : '原文');
  }
  function details(host, value, copy) {
    const box = add(host, 'details');
    add(box, 'summary', '查看原始 JSON');
    const raw = typeof value === 'string' ? value : JSON.stringify(value);
    box.ontoggle = () => {
      if (!box.open) return;
      box.ontoggle = null;
      show(add(box, 'div'), raw, copy);
    };
  }
  return {show, details};
})();
