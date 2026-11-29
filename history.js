'use strict';

const History = (() => {
  const empty = () => ({baseline:null,undo:null,pending:null});
  const uuid = x => typeof x === 'string' && /^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/.test(x);
  const location = name => MO.META + '/' + name;
  async function json(root,path) {
    const f = await MO.getFile(root,location(path));
    if(!f?.size)return null;
    try{return JSON.parse((await f.text()).replace(/^\uFEFF/,''));}
    catch(e){throw new Error('本地记录解析失败（'+path+'）：'+e.message);}
  }
  async function write(root,path,value) {
    await MO.put(root,location(path),JSON.stringify(value));
  }
  async function read(root) {
    const state = (await json(root,'state.json')) ?? empty();
    if (state.baseline != null) {
      await MO.validate(state.baseline);
      if (state.baseline.kind !== 'release') throw new Error('本地基准记录损坏。');
    }
    if (state.undo != null && !uuid(state.undo) || state.pending != null && !uuid(state.pending))
      throw new Error('本地备份记录损坏。');
    return state;
  }
  async function locked(root,work,allowRecovery = false) {
    // 互斥只靠浏览器 Web Locks；不再创建或访问 MO-Version-Local/lock 文件句柄。
    // 本地记录本身已经通过 MO.getFile/MO.put 走本机桥。
    return navigator.locks.request('mo-group-workspace-v1',{ifAvailable:true},async lock => {
      if (!lock) throw new Error('另一个版本管家窗口正在操作，请稍后重试。');
      const state = await read(root);
      if (state.pending && !allowRecovery) throw new Error('上次安装中断，请先点「恢复上次操作」。');
      return await work(state);
    });
  }
  async function fileHash(root,p) {
    const f = await MO.getFile(root,p);
    return f ? MO.hash(f) : null;
  }
  async function journal(root,id) {
    if (!uuid(id)) throw new Error('备份编号错误。');
    const entry = await json(root,'backups/' + id + '/journal.json');
    if (!entry || !entry.previous || entry.previous.pending !== null ||
        entry.previous.undo !== null && !uuid(entry.previous.undo))
      throw new Error('本机备份清单缺失或损坏。');
    if (entry.previous.baseline !== null) {
      await MO.validate(entry.previous.baseline);
      if (entry.previous.baseline.kind !== 'release') throw new Error('备份中的基准无效。');
    }
    MO.rowsValid(entry.steps,MO.isShared,true);
    return entry;
  }
  async function restore(root,id,progress,recovering) {
    const entry = await journal(root,id);
    const originals = new Map();
    const emptyHash = await MO.hash(new Blob());
    for (const [i,r] of entry.steps.entries()) {
      const current = await fileHash(root,r.p);
      const unfinishedCreate = recovering && current === emptyHash && (r.old === null || r.h === null);
      if (current !== r.h && !(recovering && current === r.old) && !unfinishedCreate)
        throw new Error('此文件另有修改，已保留。请先复制并处理后再恢复：' + r.p);
      if (r.old !== null) {
        const f = await MO.getFile(root,location('backups/' + id + '/' + i + '.bin'));
        if (!f || await MO.hash(f) !== r.old) throw new Error('备份校验失败：' + r.p);
        originals.set(i,f);
      }
    }
    const current = await read(root);
    await write(root,'state.json',{...current,pending:id});
    for (const [i,r] of entry.steps.entries()) {
      progress('恢复 ' + r.p);
      if (await fileHash(root,r.p) === r.old) continue;
      await MO.put(root,r.p,originals.get(i) ?? null);
      if (await fileHash(root,r.p) !== r.old) throw new Error('写回备份失败：' + r.p);
    }
    await write(root,'state.json',entry.previous);
  }
  async function install(root,state,pkg,steps,progress) {
    const {m,blobs} = pkg;
    if (!steps.length && !state.tip && (state.baseline?.id === m.id && state.baseline.name === m.name)) return;
    const id = crypto.randomUUID(), path = 'backups/' + id + '/';
    // Refresh the baseline right before backup. A game client can touch an INI
    // between preview and apply, and an older preview may hold old:null for
    // files the browser could not see. The journal still records what we back up.
    for (const r of steps) {
      const f = await MO.getFile(root,r.p), now = f ? await MO.hash(f) : null;
      if (now !== r.old) {
        MO.logEvent({event:'install-refresh-old',p:r.p,from:r.old,to:now});
        r.old = now;
      }
    }
    MO.logEvent({event:'install-start',commit:m.commit,steps:steps.map(r=>({p:r.p,old:r.old,h:r.h}))});
    for (const [i,r] of steps.entries()) {
      progress('备份 ' + r.p);
      const file = await MO.getFile(root,r.p);
      if ((file ? await MO.hash(file) : null) !== r.old) throw new Error('预览后文件有变化，请重新核对：' + r.p);
      if (file) {
        await MO.put(root,location(path + i + '.bin'),file);
        if (await fileHash(root,location(path + i + '.bin')) !== r.old) throw new Error('未能备份：' + r.p);
      }
    }
    await write(root,path + 'journal.json',{previous:state,steps});
    await write(root,'state.json',{...state,pending:id});
    try {
      for (const r of steps) {
        progress('应用 ' + r.p);
        MO.logEvent({event:'install-apply',p:r.p});
        if (await fileHash(root,r.p) !== r.old) throw new Error('文件已被其他程序修改：' + r.p);
        await MO.put(root,r.p,r.h === null ? null : blobs.get(MO.key(r.p)));
        if (await fileHash(root,r.p) !== r.h) throw new Error('写入后校验失败：' + r.p);
      }
      if (MO.changes((await MO.scan(root,progress,false)).files,m.files).length)
        throw new Error('安装期间共享目录发生其他变化，请重试。');
      await write(root,'state.json',{baseline:m,undo:id,pending:null});
    } catch (e) {
      try { await restore(root,id,progress,true); }
      catch (rollback) { throw new Error(e.message + '\n备份已保留。请点「恢复上次操作」。\n' + rollback.message); }
      throw new Error(e.message + '\n本次操作已撤回。');
    }
  }
  async function adopt(root,m) { await write(root,'state.json',{baseline:m,undo:null,pending:null}); }
  async function setTip(root,state,id){await write(root,'state.json',{...state,tip:id});}
  return {read,locked,install,restore,adopt,setTip};
})();
