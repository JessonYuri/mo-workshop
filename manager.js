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
  // 文件名规则仍用于文件清单（manifest）校验，必须保持原样。
  function nameOK(s) {
    return typeof s === 'string' && s.length > 0 && s.length <= 220 &&
      !/^[. ]|[. ]$|[<>:"\\|?*\u0000-\u001f\u007f\u202a-\u202e\u2066-\u2069]/u.test(s) &&
      !/^(con|prn|aux|nul|com[1-9¹²³]|lpt[1-9¹²³])(\.|$)/i.test(s);
  }
  function safePath(path) {
    return typeof path === 'string' && path.length <= 480 && path.split('/').every(nameOK);
  }
  const isShared = p => safePath(p) && shared.some(re => re.test(key(p)));
  const isBase = p => safePath(p) && /^([^/]+\.mix|gamemd\.exe|ares\.dll|syringe\.exe)$/.test(key(p));
  // Python sorts by Unicode code point; JS default sort uses UTF-16 code units.
  // Compare by code point so manifest ids match the server for non-BMP filenames.
  const compareText = (a,b) => {
    const A=[...a].map(c=>c.codePointAt(0)), B=[...b].map(c=>c.codePointAt(0));
    for(let i=0;i<Math.min(A.length,B.length);i++)if(A[i]!==B[i])return A[i]-B[i];
    return A.length-B.length;
  };
  const compare = (a,b) => compareText(key(a.p),key(b.p));
  const sorted = rows => [...rows].sort(compare);
  const index = rows => new Map(rows.map(row => [key(row.p), row]));
  const union = (a,b) => [...new Set([...a.keys(), ...b.keys()])].sort(compareText);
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

  // ------------------------------------------------------------------
  // 本机桥：所有游戏目录读写都交给本地 Go 进程的 /api/local/* 接口，
  // 浏览器不再接触目录句柄（Windows 上浏览器拒绝写入 .ini）。
  // ------------------------------------------------------------------
  let rootConfigured = false;

  const logEvent = o => { try { fetch('/log',{method:'POST',body:JSON.stringify({time:new Date().toISOString(),...o})}); } catch {} };

  async function bridge(path, opts = {}) {
    try {
      return await fetch('/api/local/' + path, {
        ...opts,
        headers: {'X-MO-Client':'1', ...(opts.headers || {})}
      });
    } catch (e) {
      fail('无法连接本机管家服务，请确认客户端正在运行：' + (e && e.message || e));
    }
  }
  async function bridgeError(res, message) {
    let detail = '';
    try { detail = (await res.text()).trim(); } catch {}
    if (detail) {
      try { const j = JSON.parse(detail); detail = (j && (j.error || j.message)) || detail; } catch {}
    }
    fail(message + (detail ? '（' + detail + '）' : ''));
  }
  const relPath = (label, rel) => {
    if (typeof rel !== 'string' || !rel) fail(label + '路径不能为空。');
    return encodeURIComponent(rel);
  };

  // 调用 root 接口验证游戏目录；成功后记住已配置，供后续所有本地读写使用。
  async function useGamePath(path) {
    if (typeof path !== 'string' || !path.trim()) fail('请填写游戏目录的完整路径。');
    const res = await bridge('root', {
      method:'POST',
      headers:{'Content-Type':'application/json'},
      body:JSON.stringify({path:path.trim()})
    });
    if (!res.ok) await bridgeError(res,'无法使用这个游戏目录。');
    let info;
    try { info = await res.json(); } catch (e) { fail('本机返回的目录信息无效，请重试。'); }
    if (!info || info.ok === false)
      fail('无法使用这个游戏目录：' + (info && (info.error || info.message) || '路径无效。'));
    rootConfigured = true;
    return info;
  }
  // 兼容旧界面里 MO.useNative(path) 的调用。
  const useNative = useGamePath;

  async function listDir(rel) {
    const res = await bridge('entries?dir=' + encodeURIComponent(rel || ''));
    if (res.status === 404) return [];
    if (!res.ok) await bridgeError(res,'无法读取本机目录内容。');
    let rows;
    try { rows = await res.json(); } catch (e) { fail('本机目录内容格式无效，请重试。'); }
    if (!Array.isArray(rows)) fail('本机目录内容格式无效，请重试。');
    return rows;
  }
  async function readFile(rel) {
    const p = relPath('读取', rel);
    const res = await bridge('file?path=' + p);
    if (res.status === 404) return null;
    if (!res.ok) await bridgeError(res,'无法读取本机文件：' + rel);
    try { return await res.blob(); }
    catch (e) { fail('读取本机文件内容失败：' + rel + '。' + (e && e.message || e)); }
  }
  async function writeFile(rel, data) {
    const p = relPath('写入', rel);
    if (data == null) fail('写入内容不能为空。');
    const res = await bridge('file?path=' + p, {
      method:'POST',
      headers:{'Content-Type':'application/octet-stream'},
      body:data
    });
    if (!res.ok) await bridgeError(res,'无法写入本机文件：' + rel);
  }
  async function deleteFile(rel) {
    const p = relPath('删除', rel);
    const res = await bridge('file?path=' + p, {method:'DELETE'});
    if (res.status === 404) return;
    if (!res.ok) await bridgeError(res,'无法删除本机文件：' + rel);
  }

  async function checkRoot(root) {
    // 若界面直接传了路径字符串，先按新接口配置本机桥；目录句柄参数一律忽略。
    if (typeof root === 'string' && root.trim() && !rootConfigured) await useGamePath(root);
    const entries = await listDir('');
    const names = new Set(entries.filter(e => e && e.kind !== 'directory').map(e => key(e.name)));
    if (!names.has('gamemd.exe') || !names.has('mentalomeclient.exe'))
      fail('请选择含有 gamemd.exe 和 MentalOmegaClient.exe 的心灵终结游戏根目录。');
  }
  async function getFile(root, path) {
    logEvent({event:'getFile',path});
    return readFile(path);
  }
  async function put(root, path, data) {
    logEvent({event:'put',path,create:data!==null,size:data===null?null:(data.size??data.length)});
    if (data === null) await deleteFile(path);
    else await writeFile(path,data);
  }
  // 保留旧导出名；现在第一个参数是需要写入的相对路径。
  const save = writeFile;

  async function scan(root, progress = () => {}, withBase = true, gameRoot = true) {
    if (gameRoot) await checkRoot(root);
    const files = [], base = [], seen = new Set();
    let size = 0;
    async function walk(prefix) {
      for (const e of await listDir(prefix)) {
        const p = prefix + e.name, k = key(p);
        if (e.kind === 'directory') { if (folders.has(k)) await walk(p + '/'); continue; }
        const managed = isShared(p);
        if (!managed && !(withBase && isBase(p))) continue;
        if (seen.has(k)) fail('文件名冲突：' + p);
        seen.add(k);
        const f = await readFile(p);
        if (!f) fail('文件已不存在：' + p);
        progress(p);
        if (managed) {
          size += f.size;
          if (f.size > MAX_FILE || size > MAX_TOTAL || files.length >= MAX_COUNT) fail('共享内容超出此版容量，请查看使用说明。');
          files.push({p,h:await hash(f),file:f});
        } else base.push({p,h:await baseHash(f)});
      }
    }
    await walk('');
    return {files:sorted(files),base:sorted(base)};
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
  return {META,scan,checkRoot,key,hash,baseHash,changes,index,manifest,validate,unpackFiles,plan,save,getFile,put,rowsValid,isShared,isBase,logEvent,useGamePath,useNative,listDir,readFile,writeFile,deleteFile};
})();

if (typeof module !== 'undefined' && module.exports) module.exports = MO;
