function initOps() {
  if(document.getElementById('opsPanel')) return;
  const d=document.createElement('dialog'), btn=g.opsBtn||document.getElementById('opsBtn')||document.createElement('button');
  d.id='opsPanel';
  if(!btn.isConnected){btn.id='opsLauncher';btn.textContent='运维';document.body.append(btn);}
  document.body.append(d);
  d.innerHTML=`<button id=closeOps>关闭</button><h2>双机运维 · Linux</h2><div id=pair></div>
  <button id=monitor>监控（间隔 5 秒）</button><button id=stopOps>停止监控</button><pre id=live></pre>
  <input id=service placeholder=服务名><button id=compare>版本与服务对比</button><button id=ask>AI 建议</button><pre id=diffOps></pre>
  <h3>常用命令 · B</h3><select id=command><option>uptime</option><option>df -h</option><option>free -h</option></select><button id=runOps>预览执行</button>
  <h3>从 A 分发</h3><input id=source placeholder=源文件绝对路径><input id=dest placeholder=目标已有目录><div id=hosts></div><button id=sendOps>预览分发</button>
  <h3>部署到 B · 可信 tar.gz → 目标目录/app（须已存在）</h3>
  预留空间 MiB（含包和解压）<input type=number id=space value=1024><textarea id=preset placeholder=预设命令（不要输入秘密）></textarea><input id=health placeholder=健康检查命令（退出码0通过）>
  <button id=deployOps>预览部署</button><button id=retryOps>重试并继续</button><button id=restoreOps>回滚目录（不撤销命令副作用）</button><button id=haltOps>本步后停止</button><pre id=reportOps aria-live=polite></pre>`;
  const $=id=>d.querySelector('#'+id), val=id=>$(id).value.trim();
  const post=(url,data)=>api('/api/'+url,{method:'POST',body:JSON.stringify(data)});
  const check=(ok,msg)=>{if(!ok) throw Error(msg);};
  const sessions=()=>[...state.sessions.A,...state.sessions.B].filter(s=>s.connected&&s.sid);
  function host(s){
    check(sessions().includes(s),'请先连接会话');
    const {user,host,port}=s.info;
    return {s,sid:s.sid,name:`${user}@${host}:${port}`};
  }
  function valid(h){check(sessions().includes(h.s)&&h.sid===h.s.sid,'会话已变更');}
  async function exec(h,cmd){
    valid(h);
    const r=await post('exec',{sid:h.sid,cmd,timeoutSec:60});
    check(r.exitCode===0,'退出码 '+r.exitCode);return (r.stdout||'').trim();
  }
  let targets,epoch=0,busy=false,halt=false,remaining,rollback,summary;
  btn.onclick=()=>{
    $('pair').textContent=[state.A,state.B].map(s=>s.connected?host(s).name:'未连接').join(' → ');
    $('hosts').replaceChildren();
    targets=sessions().filter(s=>s.sid!==state.A.sid).map(s=>{
      const h=host(s),box=document.createElement('input'),label=document.createElement('label');
      box.type='checkbox';label.append(box,h.name);$('hosts').append(label);return {box,h};
    });d.showModal();
  };
  d.onclose=()=>{epoch++;halt=true;};
  const sample=`awk '/^cpu /{for(i=2;i<=9;i++)t+=$i;print t,$5+$6}' /proc/stat; awk '/^MemTotal:/{t=$2}/^MemAvailable:/{print 100-100*$2/t}' /proc/meminfo; df -Pk / | awk 'END{print $5}'; awk 'NR>2 && $1 !~ /^lo:/{r+=$2;s+=$10}END{print r+0,s+0}' /proc/net/dev`;
  async function monitor(pair,id){
    const last=[];
    async function tick(){
      if(id!==epoch||!d.open)return;
      const rows=await Promise.all(pair.map(async(h,i)=>{
        try{
          const nums=(await exec(h,sample)).split(/\s+/).map(parseFloat);
          check(nums.length===6&&nums.every(Number.isFinite),'采样异常');
          const [t,idle,m,disk,r,s]=nums,p=last[i],now=performance.now();
          last[i]={t,idle,r,s,now};
          const rate=n=>(n*1000/(now-p.now)/1024).toFixed(1);
          return `${h.name} 内存 ${m.toFixed(1)}% 根盘 ${disk}% `+(p&&t>p.t?`CPU ${(100-100*(idle-p.idle)/(t-p.t)).toFixed(1)}% 收/发 ${rate(r-p.r)}/${rate(s-p.s)} KiB/s`:'等待第二次采样');
        }catch{return h.name+' 采样失败';}
      }));
      if(id===epoch){$('live').textContent=rows.join('\n');setTimeout(tick,5000);}
    }
    await tick();
  }
  function transfer(a,b,path,dir){
    let job;
    return {title:`${a.name}:${path} → ${b.name}:${dir} 覆盖并校验`,run:async()=>{
      valid(a);valid(b);
      if(!job)job=(await post('transfer',{srcSid:a.sid,dstSid:b.sid,paths:[path],dstDir:dir,conflict:'overwrite',verify:true,concurrency:1})).jobId;
      check(job,'缺少任务编号，请核实队列');
      for(let i=0;i<600;i++){
        const rec=((await api('/api/history')).items||[]).find(x=>x.id===job);
        if(rec){job=null;check(historyStatus(rec)==='done','传输未完整成功');return;}
        await new Promise(resolve=>setTimeout(resolve,1500));
      }
      throw Error('超时，重试继续查询原任务');
    }};
  }
  const log=text=>{$('reportOps').textContent+=text+'\n';};
  async function execute(plan){
    check(plan?.length,'没有可执行步骤');
    if(!confirm('按顺序执行，失败停止；重试可能重复副作用。\n'+plan.map(x=>x.title).join('\n')))return;
    remaining=plan.slice();halt=false;
    while(remaining.length){
      check(!halt,'已停止');const step=remaining[0];
      log(step.title.split('\n')[0]);await step.run();
      if(step.restore)rollback=step.restore;
      if(step.recover)rollback=null;
      remaining.shift();log('通过');
    }
    log(new Date().toLocaleString()+' 完成');toast('运维任务完成');
  }
  d.onclick=async e=>{
    if(e.target.tagName!=='BUTTON')return;
    const id=e.target.id;
    if(id==='closeOps')return d.close();
    if(id==='stopOps'){epoch++;return;}
    if(id==='haltOps'){halt=true;return;}
    if(busy)return;busy=true;
    try{
      if(id==='retryOps')return await execute(remaining);
      if(id==='restoreOps')return await execute(rollback);
      if(id==='ask'){
        check(summary,'请先对比');
        if(confirm('仅向 AI 发送差异标记：'+summary))$('diffOps').textContent+='\n'+(await post('ai/chat',{messages:[{role:'user',content:'请给出中文排查建议，不生成命令：'+summary}]})).content;
        return;
      }
      if(id==='runOps'){
        const b=host(state.B),cmd=val('command');
        if(confirm(b.name+'\n'+cmd))log(await exec(b,cmd));return;
      }
      const a=host(state.A),src=val('source'),dir=val('dest');
      if(id==='sendOps'||id==='deployOps'){
        check([src,dir].every(p=>/^\/[a-zA-Z0-9_./-]+$/.test(p)&&p.slice(1).split('/').every(x=>x&&x!=='.'&&x!=='..')),'请输入规范绝对路径（不含空格）');
        if(id==='sendOps')return await execute(targets.filter(t=>t.box.checked).map(t=>transfer(a,t.h,src,dir)));
      }
      const b=host(state.B),names=a.name+' / '+b.name;
      if(id==='monitor'){
        if(confirm(names+' 每轮间隔5秒，关闭即停止\n'+sample))monitor([a,b],++epoch);return;
      }
      if(id==='compare'){
        const unit=val('service');check(/^[a-zA-Z0-9_][\w.@-]*$/.test(unit),'服务名无效');
        const cmd=`uname -r; uname -m; python3 --version || echo unavailable; systemctl is-active -- ${unit} || :`;
        if(!confirm(names+'\n'+cmd))return;
        summary=null;const [x,y]=await Promise.all([a,b].map(async h=>(await exec(h,cmd)).split('\n')));
        const keys=['内核','架构','Python','服务状态'];
        $('diffOps').textContent=names+' '+unit+'\n'+keys.map((k,i)=>`${k} ${x[i]||'未知'} / ${y[i]||'未知'}`).join('\n');
        summary=keys.map((k,i)=>k+(!x[i]||!y[i]?'未知':x[i]===y[i]?'一致':'不同')).join('，');return;
      }
      if(id!=='deployOps')return;
      const min=Number(val('space')),run=val('preset'),health=val('health');
      check(a.sid!==b.sid&&src.endsWith('.tar.gz')&&Number.isSafeInteger(min)&&min>0&&health,'请检查源、目标、空间和健康检查');
      const stage=dir+'/release-'+Date.now(),app=dir+'/app',file=stage+'/'+src.split('/').pop();
      const step=(name,cmd)=>({title:b.name+' '+name+'\n'+cmd,run:()=>exec(b,cmd)});
      const save=step('备份',`cp -aT ${app} ${stage}/backup`);
      const restore=step('恢复备份',`test -d ${stage}/backup && mv -T ${app} ${stage}/failed && (mv -T ${stage}/backup ${app} || { mv -T ${stage}/failed ${app}; exit 1; })`);
      restore.recover=true;save.restore=[restore];
      const plan=[step('空间检查',`cd ${dir} && test -d app && test ! -L app && test $(df -Pk . | awk 'END{print $4}') -ge $(( $(du -sk app | cut -f1) + ${min} * 1024 )) && mkdir -m 700 ${stage}`),save,transfer(a,b,src,stage),
        step('解压切换',`tmp=$(mktemp -d ${stage}/new.XXXXXX) && tar --no-same-owner -xzf ${file} -C $tmp && mv -T ${app} ${stage}/original && (mv -T $tmp ${app} || { mv -T ${stage}/original ${app}; exit 1; })`)];
      const prefix=`cd ${app} || exit 1\nset -e\n`;
      if(run)plan.push(step('预设命令',prefix+run));
      plan.push(step('健康检查',prefix+health));await execute(plan);
    }catch(err){log('停止：'+err.message);toast('运维操作未完成');}finally{busy=false;}
  };
}
