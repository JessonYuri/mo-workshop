'use strict';
const $=id=>document.getElementById(id);
const supported=!!(window.showDirectoryPicker && crypto.subtle && navigator.locks);
let root=null, state=null, remote=null, pending=null, busy=false, lastDir=null, saved=[];
let conflict=null, intent=null, answers={}, workSelection=[], trialName='', actionRequest=null;
const uuid=()=>crypto.randomUUID().replaceAll('-','');
const nick=()=>{const s=$('nick').value.trim();if(!s)throw Error('先填一下你的群昵称。');return s;};
function msg(s='',detail='',error=false){$('notice').textContent=s;$('notice').className=error?'bad':'';$('log').hidden=!detail;$('log').textContent=detail;}
let tick=0;
function progress(s){if(performance.now()-tick>120){$('notice').textContent=s;tick=performance.now();}}
function controls(){
  for(const b of document.querySelectorAll('button')) b.disabled=busy;
  for(const b of document.querySelectorAll('[data-game]')) b.disabled=busy||!root||!!state?.pending;
  $('verify').disabled ||= !state?.baseline;$('undo').disabled ||= !state?.undo;
  $('recover').hidden=!state?.pending;$('pick').disabled ||= !supported;
  $('apply').disabled ||= !pending;$('nick').disabled=busy;
  for(const el of document.querySelectorAll('select, input:not(#nick)'))el.disabled=busy;
}
async function act(fn){
  if(busy)return;busy=true;controls();msg();
  try{await fn();}
  catch(e){if(e.name!=='AbortError')msg(e.message||String(e),'',true);}
  finally{try{await refreshGame();}catch(e){msg(e.message,'',true);}busy=false;controls();}
}
const on=(id,fn)=>{$(id).onclick=()=>act(fn);};
async function api(path,body,binary=false){
  const opts=body===undefined?{}:{method:'POST',headers:{'X-MO-Client':'1','Content-Type':body instanceof Blob?'application/zip':'application/json'},body:body instanceof Blob?body:JSON.stringify(body)};
  const response=await fetch('/api/'+path,opts);
  if(!response.ok){const text=await response.text();let err=text;try{err=JSON.parse(text).error||text}catch{}throw Error(err||'服务器连接失败。');}
  return binary?response.blob():response.json();
}
function el(tag,text,cls){const node=document.createElement(tag);if(text!==undefined)node.textContent=text;if(cls)node.className=cls;return node;}
function options(select,rows,label,value,selected){
  select.replaceChildren(...rows.map(r=>{const o=el('option',label(r));o.value=value(r);return o;}));
  if([...select.options].some(o=>o.value===selected))select.value=selected;
}
function stamp(s){return new Date(s).toLocaleString('zh-CN',{timeZone:'Asia/Shanghai',year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',hour12:false});}
function rev(id){return remote.revisions.find(r=>r.id===id);}
function mod(id){return remote.mods.find(m=>m.id===id);}
const selectedTag=()=>remote?.tags.find(t=>t.id===$('tags').value);
function tagInfo(){const t=selectedTag();$('tagInfo').textContent=t?t.author+' · '+t.commit.slice(0,10)+' · '+(t.selection.map(r=>rev(r)?.name).join(' ＋ ')||'官方底版'):'';}
function title(m){return m.name+' · '+m.commit.slice(0,10);}
const describe=rows=>rows.map(r=>(r.old===null?'新增':r.h===null?'移除':'更新')+'  '+r.p).join('\n');
function clearPreview(){pending=null;$('preview').hidden=true;}
function clearConflict(){conflict=null;answers={};intent=null;actionRequest=null;$('conflict').hidden=true;}
function chosen(id){return [...$(id).querySelectorAll('.item')].filter(x=>x.querySelector('input').checked).map(x=>x.querySelector('select').value);}
function modList(id,previous){
  const box=$(id);box.replaceChildren();
  for(const m of remote.mods){
    const row=el('div',undefined,'item'),label=el('label'),check=el('input');check.type='checkbox';
    const v=previous.find(r=>rev(r)?.mod===m.id);check.checked=!!v;label.append(check,document.createTextNode(m.name));
    const sel=el('select');options(sel,remote.revisions.filter(r=>r.mod===m.id).reverse(),r=>stamp(r.created)+' · '+r.author+' · '+r.id.slice(0,6),r=>r.id,v||m.head);
    row.append(label,sel);box.append(row);
    if(id==='mods'){check.onchange=sel.onchange=()=>{clearConflict();clearPreview();};}
  }
}
function publishing(reset=false){
  if(!remote)return;
  const mode=$('mode').value,src=$('source'),old=reset?'':src.value;
  const rows=remote.revisions.filter(r=>mode==='fork'||mod(r.mod)?.owner===$('nick').value.trim()).slice().reverse();
  options(src,rows,r=>r.name+' · '+r.author+' · '+r.id.slice(0,6),r=>r.id,old);
  $('sourceLabel').hidden=mode==='new';$('offerLabel').hidden=mode!=='fork'||mod(rev(src.value)?.mod)?.owner===$('nick').value.trim();
  if(reset){const r=rev(src.value);modList('deps',mode==='new'?[]:(r?.dependencies||[]));if(mode!=='new'&&r)$('modName').value=r.name+(mode==='fork'?' · 副本':'');}
}
function renderOffers(){
  const dest=$('offers');dest.replaceChildren();
  const rows=(remote?.offers||[]).filter(x=>x.status==='待采纳'&&mod(x.target)?.owner===$('nick').value.trim());
  if(!rows.length){dest.append(el('p','暂时没有待采纳的副本。'));return;}
  for(const o of rows){
    const r=rev(o.revision),target=mod(o.target),line=el('div',undefined,'sub');
    line.append(el('p',o.author+' 提交了「'+r.name+'」→ '+target.name));
    if(o.summary){const d=el('details');d.append(el('summary','查看涉及的文件'),el('pre',[...o.summary.incoming.map(x=>'副本新增改动  '+x),...o.summary.replaced.map(x=>'原包独有改动  '+x)].join('\n')||'同一组文件改动'));line.append(d);}
    if(o.expected!==target.head)line.append(el('p','收到副本后原包已有更新。采纳将以副本版本为准。'));
    for(const [word,accept] of [['采纳为新版',true],['谢绝',false]]){
      const b=el('button',word);b.onclick=()=>act(async()=>{
        if(!confirm(word+'？'+(accept?' 将以此副本的完整版本更新你当前的包。':'')))return;
        await api('review',{request:uuid(),author:nick(),offer:o.id,accept,head:target.head});await reload();msg('已处理。');
      });line.append(b);
    }dest.append(line);
  }
}
async function reload(){
  const mods=remote?chosen('mods'):[],deps=remote?chosen('deps'):[],tag=$('tags').value;
  const next=await api('status');if(next.format!==2)throw Error('服务器版本与客户端不匹配。');remote=next;
  options($('tags'),remote.tags,t=>stamp(t.created)+' · '+t.name,t=>t.id,tag);
  modList('mods',mods);modList('deps',deps);tagInfo();publishing();renderOffers();
  $('serverStatus').textContent=remote.mods.length+' 个玩法 · '+remote.tags.length+' 个固定快照';
}
async function refreshGame(){
  if(!root)return;state=await History.read(root);
  $('game').textContent=root.name+' ／ '+(state.baseline?title(state.baseline):'尚未登记版本');
  if(state.pending)msg('上次安装中断。请点「恢复中断的操作」。','',true);
}
async function showSaves(){
  saved=await Saves.list(root);const select=$('saves'),old=select.value;
  options(select,[...saved,{id:'',title:'（仅复制现有玩法，不加本地改动）'}],s=>s.created?stamp(s.created)+' · '+s.title:s.title,s=>s.id,old||saved[0]?.id);
  await saveInfo();
}
async function saveInfo(){
  const value=$('saves').value;
  $('saveInfo').hidden=!value;if(value && root){const s=await Saves.get(root,value);$('saveInfo').textContent=describe(s.delta);}
}
async function preference(handle){
  const db=await new Promise((ok,no)=>{const q=indexedDB.open('mo-local-preferences',1);q.onupgradeneeded=()=>q.result.createObjectStore('folders');q.onsuccess=()=>ok(q.result);q.onerror=()=>no(q.error);});
  try{return await new Promise((ok,no)=>{const tx=db.transaction('folders',handle?'readwrite':'readonly'),st=tx.objectStore('folders'),q=handle?st.put(handle,'game'):st.get('game');tx.oncomplete=()=>ok(q.result);tx.onabort=tx.onerror=()=>no(tx.error);});}finally{db.close();}
}
async function choose(dir){
  await MO.checkRoot(dir);await History.read(dir);root=dir;lastDir=dir;clearPreview();$('resume').hidden=true;await refreshGame();await showSaves();
}
on('pick',async()=>{const dir=await showDirectoryPicker({id:'mo-game',mode:'readwrite'});await choose(dir);await preference(dir).catch(()=>{});msg('已选择游戏。可先识别现有版本，或选择约战 tag。');});
on('resume',async()=>{if(await lastDir.requestPermission({mode:'readwrite'})!=='granted')throw Error('需要目录读写权限。');await choose(lastDir);});
async function manifest(oid){return MO.validate(await api('manifest/'+oid));}
async function preview(oid,name){
  clearPreview();const m=await manifest(oid),local=await MO.scan(root,progress),steps=MO.changes(local.files,m.files),baseDiff=MO.changes(local.base,m.base);
  m.name=name;pending={m,steps,baseDiff,name};$('target').textContent=name+' · '+oid.slice(0,10);$('summary').textContent=steps.length+' 个共享文件待调整';
  $('paths').textContent=describe(steps)||'共享文件已一致。';$('drift').textContent=baseDiff.length?'本机下列本体文件有差异，将保留原件；联机一致性需实测。\n'+baseDiff.map(r=>r.p).join('、'):'本体指纹一致。';
  if(MO.index(m.files).has('rulesmo.ini')){
    const config=await MO.getFile(root,'Resources/ClientDefinitions.ini');
    if(config && /^ForbiddenFiles\s*=.*\brulesmo\.ini\b/im.test(await config.text())) $('drift').textContent+=' 当前游戏客户端将根目录 rulesmo.ini 列入限制；此玩法的原版大厅联机兼容性待确认。';
  }
  $('preview').hidden=false;$('preview').scrollIntoView({block:'nearest'});msg('请核对预览。已有改动可先点「保存改动」。');
}
on('sync',async()=>{const t=selectedTag();if(!t)throw Error('请选择约战 tag。');await preview(t.commit,t.name);});
on('apply',async()=>{
  const target=pending;if(!target)return;
  if(target.baseDiff.length&&!confirm('本体有差异。保留这些文件，仅同步共享规则与地图？'))return;
  await History.locked(root,async current=>{
    const local=await MO.scan(root,progress),steps=MO.changes(local.files,target.m.files);
    if(JSON.stringify(steps)!==JSON.stringify(target.steps)||JSON.stringify(MO.changes(local.base,target.m.base))!==JSON.stringify(target.baseDiff)){clearPreview();throw Error('本机内容在预览后有变化，请重新预览。');}
    if(current.baseline){
      const before=current.tip?(await Saves.get(root,current.tip)).files:current.baseline.files;
      if(MO.changes(before,local.files).length && !confirm('有尚未保存的改动，继续切换？待覆盖文件会保存在本机备份。'))return;
    }
    const blobs=new Map(),needed=steps.filter(r=>r.h);
    for(let i=0;i<needed.length;i+=32){
      const part=needed.slice(i,i+32);msg('下载变化文件 '+(i+1)+'–'+(i+part.length)+' / '+needed.length);
      const zip=await api('files',{commit:target.m.commit,paths:part.map(r=>r.p)},true);
      for(const [k,b] of await MO.unpackFiles(zip,part))blobs.set(k,b);
    }
    await History.install(root,current,{m:target.m,blobs},steps,progress);clearPreview();
    msg('共享文件已同步 · '+target.name+' · '+target.m.id.slice(0,12)+(target.baseDiff.length?'（本体有本机差异）':''));
  });
});
on('detect',async()=>{
  if(!remote)await reload();const local=await MO.scan(root,progress),tested=new Map(),results=[];
  for(const t of remote.tags){let m=tested.get(t.commit);if(!m){m=await manifest(t.commit);tested.set(t.commit,m);}results.push({t,m,n:MO.changes(local.files,m.files).length});}
  results.sort((a,b)=>a.n-b.n);const best=results[0];if(!best)throw Error('还没有约战 tag。');
  const b=MO.changes(local.base,best.m.base);msg('最接近「'+best.t.name+'」，共享文件差异 '+best.n+' 个。',b.length?'本体差异（保留本机）：'+b.map(r=>r.p).join('、'):'本体指纹一致。');
  $('tags').value=best.t.id;tagInfo();
  if(!best.n&&confirm('共享文件完全一致。只登记为当前版本？')){best.m.name=best.t.name;await History.locked(root,()=>History.adopt(root,best.m));}
});
on('adopt',async()=>{const t=selectedTag();if(!t)throw Error('请选择起点。');const m=await manifest(t.commit);m.name=t.name;if(!confirm('确认这些旧改动是基于「'+t.name+'」制作的？将只登记起点。'))return;await History.locked(root,()=>History.adopt(root,m));msg('已登记，下一步可保存本机差异。');});
on('verify',async()=>{const m=state.baseline,l=await MO.scan(root,progress),d=MO.changes(l.files,m.files),b=MO.changes(l.base,m.base);msg(d.length||b.length?'发现差异':'本体与共享文件均一致 · '+m.id.slice(0,12),[...d.map(x=>'共享 '+x.p),...b.map(x=>'本体 '+x.p)].join('\n'),!!(d.length||b.length));});
async function restore(recover){if(!confirm('恢复上次操作前的共享文件？'))return;await History.locked(root,async s=>History.restore(root,recover?s.pending:s.undo,progress,recover),recover);clearPreview();msg('已恢复。');}
on('undo',()=>restore(false));on('recover',()=>restore(true));
on('save',async()=>{
  const author=nick(),title=$('saveTitle').value.trim();if(!title)throw Error('写一句本次保存说明。');
  const s=await History.locked(root,current=>Saves.capture(root,current,author,title,progress));
  await showSaves();$('saves').value=s.id;await saveInfo();$('modName').value=title;msg('已保存到本机：'+title+'。');
});
on('publish',async()=>{
  const author=nick(),mode=$('mode').value,source=mode==='new'?null:$('source').value,id=$('saves').value,name=$('modName').value.trim();
  if(!name||(!id&&mode!=='fork'))throw Error('请选择本地保存并填写玩法名称。');
  if(!confirm('将「'+name+'」发布给群友？'))return;
  const save=id?await Saves.upload(root,id,api,progress):null;
  const deps=chosen('deps');
  const request={author,mode,source,save,name,dependencies:deps};
  const receiptKey=JSON.stringify(request);const previous=JSON.parse(sessionStorage.getItem('mo-publication')||'null');
  request.request=previous?.key===receiptKey?previous.id:uuid();sessionStorage.setItem('mo-publication',JSON.stringify({key:receiptKey,id:request.request}));
  const result=await api('publish',request);
  if(mode==='fork'&&$('sendOffer').checked&&mod(rev(source).mod).owner!==author){
    await api('offer',{request:request.request.slice(16)+request.request.slice(0,16),author,revision:result.revision,target:rev(source).mod});
  }
  sessionStorage.removeItem('mo-publication');await reload();msg('已发布「'+name+'」，之前的约战 tag 仍锁定原版本。');
});
function showConflict(c){
  conflict=c;$('conflict').hidden=false;$('conflictPath').textContent=c.path+' ／ 加入「'+c.incoming+'」时出现冲突';
  const box=$('fields');box.replaceChildren();
  if(!c.fields.length)box.append(el('p','暂不兼容，请打开开发者处理。'));
  for(const f of c.fields){
    const row=el('div',undefined,'sub');row.append(el('strong',f.field),el('div','开发起点：'+f.base));
    const sel=el('select');sel.dataset.field=f.key;
    options(sel,[['','请选择'],['left','保留当前：'+f.left],['right','采用新包：'+f.right]],x=>x[1],x=>x[0],'');row.append(sel);box.append(row);
  }
  $('sides').replaceChildren();
  for(const [side,label] of [['base','开发起点'],['left','当前组合'],['right','新玩法']])if(c[side]){
    const a=el('a','下载'+label);a.href='/api/blob/'+c[side];a.download=side+'-'+c.path.split('/').pop();$('sides').append(a);
  }
  $('manual').value='';$('conflict').scrollIntoView({block:'nearest'});msg('由创建组合的人处理一次，发布后的 tag 会固定最终文件。');
}
async function compose(){
  const params={selection:workSelection,answers};
  if(intent==='tag')Object.assign(params,{name:trialName,author:nick(),request:actionRequest});
  const result=await api(intent==='tag'?'tag':'compose',params);
  if(result.conflict){showConflict(result.conflict);return;}
  const type=intent;clearConflict();
  if(type==='tag'){await reload();$('tags').value=result.id;tagInfo();msg('已发布固定 tag：'+result.name+' · '+stamp(result.created));}
  else await preview(result.commit,'自选玩法组合');
}
async function start(type){
  clearConflict();workSelection=chosen('mods');trialName=$('tagName').value.trim();intent=type;actionRequest=uuid();
  if(type==='tag'&&!trialName)throw Error('给这次约战起个名字。');
  await compose();
}
on('tag',()=>start('tag'));on('tryCombo',()=>start('preview'));
async function finish(answer){answers[conflict.token]=answer;await compose();}
on('resolve',async()=>{
  const f=$('manual').files[0];if(f){
    const data=await new Promise((ok,no)=>{const r=new FileReader();r.onload=()=>ok(r.result.split(',')[1]);r.onerror=()=>no(r.error);r.readAsDataURL(f);});
    return finish({choice:'file',data});
  }
  const current=answers[conflict.token]?.fields||{},fields={...current};
  if(!conflict.fields.length)throw Error('请选择一方文件、上传合并结果或移除文件。');
  for(const sel of $('fields').querySelectorAll('select')){if(!sel.value)throw Error('请为每个冲突选择一个值。');fields[sel.dataset.field]=sel.value;}
  await finish({fields});
});
for(const [id,choice] of [['keep','left'],['take','right'],['remove','delete']])on(id,()=>finish({choice}));
on('reload',async()=>{await reload();msg('玩法库已刷新。');});
$('nick').value=localStorage.getItem('mo-nick')||'';$('nick').onchange=()=>{localStorage.setItem('mo-nick',$('nick').value.trim());publishing(true);renderOffers();};
$('tags').onchange=()=>{clearPreview();tagInfo();};$('mode').onchange=()=>publishing(true);
$('source').onchange=()=>{const r=rev($('source').value);if(r){$('modName').value=r.name+($('mode').value==='fork'?' · 副本':'');modList('deps',r.dependencies);$('offerLabel').hidden=$('mode').value!=='fork'||mod(r.mod).owner===$('nick').value.trim();}};
$('saves').onchange=()=>act(saveInfo);
controls();
if(!supported)msg('请使用桌面 Microsoft Edge 或 Google Chrome 打开客户端窗口中显示的本机地址。','',true);
else{
  act(async()=>{await reload();lastDir=await preference().catch(()=>null);if(lastDir){if(await lastDir.queryPermission({mode:'readwrite'})==='granted')await choose(lastDir);else $('resume').hidden=false;}});
}
