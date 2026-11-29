'use strict';
const Saves=(()=>{
  const folder=MO.META+'/saves/';
  const uuid=id=>typeof id==='string' && /^[0-9a-f]{32}$/.test(id);
  const objects=hash=>MO.META+'/objects/'+hash;
  async function json(root,path){
    const file=await MO.getFile(root,path);if(!file?.size)return null;
    try{return JSON.parse((await file.text()).replace(/^\uFEFF/,''));}
    catch(e){throw Error('本地记录解析失败（'+path+'）：'+e.message);}
  }
  async function get(root,id){
    if(!uuid(id))throw Error('保存编号无效。');
    const item=await json(root,folder+id+'/save.json');
    if(!item || item.id!==id)throw Error('本地保存记录缺失。');
    MO.rowsValid(item.files,MO.isShared,false);MO.rowsValid(item.delta,MO.isShared,true);return item;
  }
  async function list(root){
    // 本地保存目录改由本机桥枚举；本机桥把“目录不存在”报为 400，
    // 这里按旧行为当作还没有保存记录。
    let entries;
    try{entries=await MO.listDir(folder);}
    catch(e){if(/目录不存在/.test(e.message||''))return [];throw e;}
    const items=[];
    for(const entry of entries){
      if(entry?.kind==='directory' && uuid(entry.name)){
        const info=await json(root,folder+entry.name+'/info.json');if(info)items.push(info);
      }
    }
    return items.sort((a,b)=>String(b.created??'').localeCompare(String(a.created??'')));
  }
  async function capture(root,state,author,title,progress){
    if(!state.baseline?.commit)throw Error('先同步一个 tag，或登记已知的开发起点。');
    const before=state.tip?(await get(root,state.tip)).files:state.baseline.files;
    const scan=await MO.scan(root,progress,false),now=MO.index(scan.files);
    const delta=MO.changes(before,scan.files);
    if(!delta.length)throw Error('从上次保存或同步起，共享文件没有变化。');
    const id=crypto.randomUUID().replaceAll('-',''), info={id,author,title,created:new Date().toISOString()};
    for(const r of delta)if(r.h){
      const existing=await MO.getFile(root,objects(r.h));
      if(!existing || await MO.hash(existing)!==r.h){
        const file=now.get(MO.key(r.p)).file;await MO.put(root,objects(r.h),file);
        if(await MO.hash(await MO.getFile(root,objects(r.h)))!==r.h)throw Error('保存期间文件变化，请重试。');
      }
    }
    const record={...info,base:state.baseline.commit,parent:state.tip||null,delta,files:scan.files.map(({p,h})=>({p,h}))};
    await MO.put(root,folder+id+'/save.json',JSON.stringify(record));
    await MO.put(root,folder+id+'/info.json',JSON.stringify(info));
    await History.setTip(root,state,id);
    return record;
  }
  async function upload(root,id,api,progress){
    const chain=[],seen=new Set();let base=null;
    while(id){
      if(!uuid(id) || seen.has(id))throw Error('本地保存历史损坏。');
      seen.add(id);
      const remote=await json(root,folder+id+'/remote.json');
      if(remote?.commit){base=remote.commit;break;}
      const item=await get(root,id);chain.push(item);base=item.base;id=item.parent;
    }
    for(const item of chain.reverse()){
      progress('正在提交保存记录 · '+item.title);
      const zip=new JSZip();zip.file('change.json',JSON.stringify({base,request:item.id,author:item.author,title:item.title,files:item.delta}));
      for(const r of item.delta)if(r.h){
        const f=await MO.getFile(root,objects(r.h));
        if(!f || await MO.hash(f)!==r.h)throw Error('本地保存的文件损坏：'+r.p);
        zip.file('files/'+r.p,await f.arrayBuffer(),{createFolders:false});
      }
      const result=await api('snapshot',await zip.generateAsync({type:'blob',compression:'DEFLATE'}));
      base=result.commit;await MO.put(root,folder+item.id+'/remote.json',JSON.stringify({commit:base}));
    }
    return base;
  }
  return {list,get,capture,upload};
})();
