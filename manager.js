'use strict';

const MO = (() => {
  const FORMAT = 'mental-omega-group/1';
  const META = 'MO-Version-Local';
  const MB = 1024 * 1024;
  const MAX_FILE = 128 * MB, MAX_TOTAL = 384 * MB, MAX_COUNT = 12000;
  const shared = [
    /^(rulesmo|artmo|aimo|soundmo|evamo|thememo)\.ini$/,
    /^(ra2md|stringtable[0-9]+)\.csf$/,
    /^ini\/(mentalomegamaps|battleclient)\.ini$/,
    /^ini\/(game options|map code)\/[^/]+\.ini$/,
    /^resources\/gameoptions\.ini$/,
    /^mapsmo\/standard\/[^/]+\.(map|yrm|mpr|png)$/
  ];
  const folders = new Set(['ini','ini/game options','ini/map code','resources','mapsmo','mapsmo/standard']);
  const hex = bytes => Array.from(new Uint8Array(bytes), b => b.toString(16).padStart(2, '0')).join('');
  const key = path => path.normalize('NFC').toLowerCase();
  const digest = data => crypto.subtle.digest('SHA-256', data);
  const hash = async blob => hex(await digest(await blob.arrayBuffer()));
  const encoder = new TextEncoder();
  const isHash = value => typeof value === 'string' && /^[0-9a-f]{64}$/.test(value);
  const fail = message => { throw new Error(message); };
  function safePath(path) {
    return typeof path === 'string' && path.length <= 480 && path.split('/').every(s =>
      s.length && s.length <= 220 && !/^[. ]|[. ]$|[<>:"\\|?*\u0000-\u001f\u007f\u202a-\u202e\u2066-\u2069]/u.test(s)
      && !/^(con|prn|aux|nul|com[1-9¹²³]|lpt[1-9¹²³])(\.|$)/i.test(s));
  }
  const isShared = p => safePath(p) && shared.some(re => re.test(key(p)));
  const isBase = p => safePath(p) && /^([^/]+\.mix|gamemd\.exe|ares\.dll|syringe\.exe)$/.test(key(p));
  const compare = (a,b) => key(a.p) < key(b.p) ? -1 : key(a.p) > key(b.p) ? 1 : 0;
  const sorted = rows => [...rows].sort(compare);
  const index = rows => new Map(rows.map(row => [key(row.p), row]));
  const union = (a,b) => [...new Set([...a.keys(), ...b.keys()])].sort();
  function named(name) {
    if (typeof name !== 'string' || !name.trim() || name.length > 100 || /[\u0000-\u001f]/.test(name)) fail('请填写 1～100 字的版本或改动名称。');
    return name.trim();
  }
  // MIX files can exceed 700 MiB. Hash every byte in fixed-size blocks without loading them all at once.
  async function baseHash(file) {
    const blocks = [];
    for (let start = 0; start < file.size; start += 8 * MB) {
      blocks.push(new Uint8Array(await digest(await file.slice(start,start + 8 * MB).arrayBuffer())));
    }
    return hash(new Blob(blocks));
  }
  let directories=new WeakMap(), listings=new WeakMap();
  async function findHandle(dir,part,directory,create=false) {
    const get=name=>directory?dir.getDirectoryHandle(name):dir.getFileHandle(name);
    try {return await get(part);}
    catch(e){if(e.name!=='NotFoundError')throw e;}
    let names=listings.get(dir);
    if(!names){
      names=new Map();
      for await(const [name] of dir.entries())names.set(key(name),name);
      listings.set(dir,names);
    }
    const match=names.get(key(part));
    if(match && match!==part){
      try{return await get(match);}
      catch(e){if(e.name!=='NotFoundError')throw e;names.delete(key(part));}
    }
    if(!create)return null;
    const result=directory?await dir.getDirectoryHandle(part,{create:true}):await dir.getFileHandle(part,{create:true});
    names.set(key(part),result.name);return result;
  }
  async function parentOf(root,path,create=false) {
    const parts=path.split('/'),name=parts.pop();let dir=root,prefix='';
    let cache=directories.get(root);
    if(!cache){cache=new Map();directories.set(root,cache);}
    for(const part of parts){
      prefix+='/'+key(part);
      if(!cache.has(prefix)){
        const item=await findHandle(dir,part,true,create);
        if(!item)return {dir:null,name};
        cache.set(prefix,item);
      }
      dir=cache.get(prefix);
    }
    return {dir,name};
  }
  async function getFile(root, path) {
    const {dir,name} = await parentOf(root,path);
    const h = dir && await findHandle(dir,name,false);
    return h ? h.getFile() : null;
  }
  async function save(handle, data) {
    const writer = await handle.createWritable();
    try { await writer.write(data); await writer.close(); }
    catch (e) { try { await writer.abort(); } catch {} throw e; }
  }
  async function put(root, path, data) {
    const {dir,name} = await parentOf(root,path,data !== null);
    if (!dir) return;
    const h = await findHandle(dir,name,false,data !== null);
    if (data === null) { if (h) await dir.removeEntry(h.name); }
    else await save(h,data);
  }
  async function checkRoot(root) {
    for (const name of ['gamemd.exe','MentalOmegaClient.exe']) {
      if (!await findHandle(root,name,false)) fail('请选择含有 gamemd.exe 和 MentalOmegaClient.exe 的心灵终结游戏根目录。');
    }
  }
  async function scan(root, progress = () => {}, withBase = true, gameRoot = true) {
    directories=new WeakMap(); listings=new WeakMap();
    if (gameRoot) await checkRoot(root);
    const files = [], base = [], seen = new Set();
    let size = 0;
    async function walk(dir, prefix) {
      for await (const [name,h] of dir.entries()) {
        const p = prefix + name, k = key(p);
        if (h.kind === 'directory') {
          if (folders.has(k)) await walk(h,p + '/');
          continue;
        }
        const managed = isShared(p);
        if (!managed && !(withBase && isBase(p))) continue;
        if (seen.has(k)) fail('文件名在 Windows 上重名：' + p);
        seen.add(k);
        const f = await h.getFile();
        progress(p);
        if (managed) {
          size += f.size;
          if (f.size > MAX_FILE || size > MAX_TOTAL || files.length >= MAX_COUNT) fail('共享内容超出此版容量，请查看使用说明。');
          files.push({p,h:await hash(f),file:f});
        } else base.push({p,h:await baseHash(f)});
      }
    }
    await walk(root,'');
    return {files: sorted(files), base: sorted(base)};
  }
  function changes(before, after) {
    const a = index(before), b = index(after);
    return union(a,b).filter(k => a.get(k)?.h !== b.get(k)?.h).map(k => ({
      p:(b.get(k) || a.get(k)).p, old:a.get(k)?.h ?? null, h:b.get(k)?.h ?? null
    }));
  }
  function rowsValid(rows, predicate, patch) {
    if (!Array.isArray(rows) || rows.length > MAX_COUNT) fail('文件清单长度异常。');
    const seen = new Set();
    for (const r of rows) {
      if (!r || !predicate(r.p) || seen.has(key(r.p))) fail('有越界或重名的文件：' + (r?.p || '空'));
      seen.add(key(r.p));
      if (patch) {
        if (!(r.h === null || isHash(r.h)) || !(r.old === null || isHash(r.old)) || r.old === r.h) fail('贡献包的变更记录无效。');
      } else if (!isHash(r.h)) fail('文件指纹无效。');
    }
  }
  async function identifier(m) {
    const records = rows => sorted(rows).map(r => [key(r.p), r.old ?? null, r.h]);
    return hex(await digest(encoder.encode(JSON.stringify([FORMAT,m.commit,records(m.base),records(m.files)]))));
  }
  async function validate(m) {
    if (!m || m.format !== FORMAT || m.kind !== 'release') fail('这不是版本管家生成的联机版本包。');
    named(m.name);
    if (m.commit !== null && !(typeof m.commit === 'string' && /^[a-f0-9]{40}$/.test(m.commit))) fail('Git 版本编号异常。');
    rowsValid(m.base,isBase,false);
    rowsValid(m.files,isShared,false);
    if (!index(m.base).has('gamemd.exe')) fail('版本缺少游戏本体指纹。');
    if (!index(m.files).has('ini/mentalomegamaps.ini')) fail('版本缺少地图索引 INI/MentalOmegaMaps.ini。');
    if (m.id !== await identifier(m)) fail('版本号与文件清单不符，包可能已损坏。');
    return m;
  }
  async function manifest(name,commit,snapshot) {
    const m = {format:FORMAT,kind:'release',name:named(name),commit,base:snapshot.base,
      files:snapshot.files.map(({p,h}) => ({p,h}))};
    m.id = await identifier(m);
    return validate(m);
  }
  async function inflate(entry,limit) {
    if (!entry || entry.dir || entry._data.uncompressedSize > limit) fail('包内文件缺失或超出容量限制。');
    return new Promise((resolve,reject) => {
      const stream = entry.internalStream('uint8array'), chunks = [];
      let n = 0;
      stream.on('data',chunk => {
        n += chunk.length;
        if (n > limit) { stream.pause(); reject(new Error('解压数据超出容量限制。')); return; }
        chunks.push(chunk);
      }).on('error',reject).on('end',() => resolve(new Blob(chunks))).resume();
    });
  }
  async function unpackFiles(file,steps) {
    if (file.size > MAX_TOTAL + 16*MB) fail('下载数据超出容量限制。');
    const zip = await JSZip.loadAsync(await file.arrayBuffer()), blobs = new Map();
    const expected = steps.filter(r => r.h !== null);
    if (Object.keys(zip.files).length !== expected.length) fail('下载的文件清单不匹配。');
    let total = 0;
    for (const {p,h} of expected) {
      const b = await inflate(zip.file('files/' + p),Math.min(MAX_FILE,MAX_TOTAL-total));
      if (await hash(b) !== h) fail('内容校验失败：' + p);
      total += b.size; blobs.set(key(p),b);
    }
    return blobs;
  }
  function plan(m,local) {
    const baseDiff = changes(local.base,m.base);
    if (baseDiff.length) fail('本体文件不同。请统一以下本体文件后重试：\n' + baseDiff.map(r => r.p).join('\n'));
    return changes(local.files,m.files);
  }
  return {META,scan,checkRoot,key,hash,baseHash,changes,index,manifest,validate,unpackFiles,plan,save,getFile,put,rowsValid,isShared,isBase};
})();

if (typeof module !== 'undefined' && module.exports) module.exports = MO;
