#!/usr/bin/env python3
"""Private Mental Omega version service. Python 3.11+, Git 2.38+."""
import argparse
import contextlib
try:
    import fcntl
except ImportError:  # Windows has no fcntl; the in-process lock still covers writers
    fcntl = None
import hashlib
import hmac
import io
import json
import os
import re
import ssl
import subprocess
import tempfile
import threading
import unicodedata
import uuid
import zipfile
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

MB = 1024 * 1024
LIMIT = 384 * MB
MAX_FILE = 128 * MB
SHARED = re.compile(r'(?:rulesmo|artmo|aimo|soundmo|evamo|thememo)\.ini|(?:ra2md|stringtable[0-9]+)\.csf|ini/(?:mentalomegamaps|battleclient)\.ini|ini/(?:game options|map code)/[^/]+\.ini|resources/gameoptions\.ini|mapsmo/standard/[^/]+\.(?:map|yrm|mpr|png)')
OID = re.compile(r'[0-9a-f]{40}')
BRANCH = re.compile(r'[0-9a-f]{32}')
def key(path):
    return unicodedata.normalize('NFC', path).lower()
def shared(path):
    return isinstance(path,str) and len(path) <= 480 and bool(SHARED.fullmatch(key(path))) and all(
        s and len(s) <= 220 and s[0] not in '. ' and s[-1] not in '. ' and
        not re.search(r'[<>:"\\|?*\x00-\x1f\x7f\u202a-\u202e\u2066-\u2069]',s) and
        not re.match(r'^(con|prn|aux|nul|com[1-9¹²³]|lpt[1-9¹²³])(\.|$)',s,re.I) for s in path.split('/'))
def compact(value):
    return json.dumps(value,ensure_ascii=False,separators=(',',':')).encode()
def sha(data):
    return hashlib.sha256(data).hexdigest()
def label(value,maxlen):
    if not isinstance(value,str) or not value.strip() or len(value)>maxlen or any(ord(c)<32 or c in '<>' for c in value):
        raise ValueError('请填写简短的单行名称。')
    return value.strip()
def need(ok,message):
    if not ok:
        raise ValueError(message)

class Hub:
    def __init__(self,home):
        self.home = Path(home).resolve()
        self.repo = self.home / 'game.git'
        self.cache = self.home / 'cache'
        self.cache.mkdir(exist_ok=True)
        self.lock = threading.RLock()
    def git(self,*args,data=None,env=None,check=True):
        result = subprocess.run(['git','--git-dir',str(self.repo),'-c','core.quotepath=false',*args],
            input=data,stdout=subprocess.PIPE,stderr=subprocess.PIPE,
            env={**os.environ,'GIT_AUTHOR_NAME':'联机管家','GIT_AUTHOR_EMAIL':'group@localhost',
                 'GIT_COMMITTER_NAME':'联机管家','GIT_COMMITTER_EMAIL':'group@localhost',**(env or {})})
        if check and result.returncode:
            raise RuntimeError('Git 操作失败：' + result.stderr.decode(errors='replace')[:450])
        return result
    def rev(self,ref):
        return self.git('rev-parse','--verify',ref).stdout.decode().strip()
    @contextlib.contextmanager
    def writer(self):
        with self.lock:
            if fcntl is None:
                yield
                return
            with (self.home/'write.lock').open('a') as lock:
                fcntl.flock(lock,fcntl.LOCK_EX)
                yield
    def ancestor(self,a,b):
        return self.git('merge-base','--is-ancestor',a,b,check=False).returncode == 0
    def proposals(self):
        out=self.git('for-each-ref','--no-merged=refs/heads/master','--format=%(refname:strip=3)%00%(objectname)%00%(subject)%00%(authorname)','refs/heads/proposals/').stdout
        return [dict(zip(('id','commit','name','author'),line.split('\0'))) for line in out.decode().splitlines()]
    def known(self,oid):
        need(isinstance(oid,str) and OID.fullmatch(oid),'版本编号无效。')
        need(self.ancestor(oid,'refs/heads/master') or any(r['commit']==oid for r in self.proposals()),'找不到该版本。')
    def tree(self,oid):
        rows = {}
        for line in self.git('ls-tree','-rlz',oid).stdout.split(b'\0'):
            if not line: continue
            meta,name=line.split(b'\t',1); mode,kind,blob,size=meta.split()
            path=name.decode()
            if path in ('.gitattributes','.gitignore','base.json'): continue
            need(shared(path) and mode==b'100644' and kind==b'blob','版本含有共享范围以外的文件。')
            k=key(path)
            need(k not in rows,'版本含重名文件。')
            rows[k]=(path,blob.decode(),int(size))
        need('ini/mentalomegamaps.ini' in rows and len(rows)<=12000 and sum(r[2] for r in rows.values())<=LIMIT and all(r[2]<=MAX_FILE for r in rows.values()),'版本内容不完整或超出容量。')
        return rows
    @contextlib.contextmanager
    def reader(self):
        proc=subprocess.Popen(['git','--git-dir',str(self.repo),'cat-file','--batch'],stdin=subprocess.PIPE,stdout=subprocess.PIPE)
        def read(blob):
            proc.stdin.write(blob.encode()+b'\n'); proc.stdin.flush()
            header=proc.stdout.readline().split()
            need(len(header)==3 and header[1]==b'blob','文件对象缺失。')
            data=proc.stdout.read(int(header[2])); need(proc.stdout.read(1)==b'\n','读取 Git 文件失败。')
            return data
        try: yield read
        finally: proc.stdin.close(); proc.stdout.close(); proc.wait()
    def manifest(self,oid):
        path=self.cache/(oid+'.json')
        if path.exists(): return json.loads(path.read_bytes())
        rows=self.tree(oid)
        with self.reader() as read:
            files=[{'p':p,'h':sha(read(blob))} for p,blob,_ in (rows[k] for k in sorted(rows))]
        base=json.loads(self.git('show',oid+':base.json').stdout)
        def records(rows): return [[key(r['p']),None,r['h']] for r in sorted(rows,key=lambda r:key(r['p']))]
        fmt='mental-omega-group/1'
        title=self.git('log','-1','--format=%s',oid).stdout.decode().strip()
        m=dict(format=fmt,kind='release',commit=oid,name=title,files=files,base=base,id=sha(compact([fmt,oid,records(base),records(files)])))
        tmp=path.with_name(uuid.uuid4().hex+'.tmp'); tmp.write_bytes(compact(m)); tmp.replace(path)
        return m
    def status(self):
        history=self.git('log','--first-parent','-120','--format=%H%x00%s','refs/heads/master').stdout.decode().splitlines()
        return {'versions':[dict(zip(('commit','name'),line.split('\0',1))) for line in history], 'proposals':self.proposals()}
    def payload(self,oid,paths,output):
        self.known(oid); rows=self.tree(oid)
        need(isinstance(paths,list) and len(paths)<=12000,'下载清单无效。')
        seen=set()
        with zipfile.ZipFile(output,'w',zipfile.ZIP_DEFLATED,compresslevel=3) as z,self.reader() as read:
            for p in paths:
                need(shared(p) and key(p) in rows and key(p) not in seen,'下载路径无效。')
                seen.add(key(p)); path,blob,_=rows[key(p)]
                z.writestr('files/'+path,read(blob))
    def check_edit_base(self,base):
        need(self.ancestor(base,'refs/heads/master'),'请从主干的某个版本开始提交。')
    def submit(self,stream):
        with zipfile.ZipFile(stream) as z:
            names=z.namelist()
            need(len(names)<=12001 and len(names)==len(set(names)) and 'change.json' in names,'贡献包无效。')
            need(z.getinfo('change.json').file_size<6*MB,'改动清单过大。')
            c=json.loads(z.read('change.json')); base=c['base']; self.known(base)
            self.check_edit_base(base)
            author=label(c['author'],40); title=label(c['title'],80)
            batch=c['request']; need(isinstance(batch,str) and BRANCH.fullmatch(batch),'提交编号无效。')
            ref='refs/heads/proposals/'+batch
            need(isinstance(c['files'],list) and 0<len(c['files'])<=12000,'没有可提交的文件。')
            with self.writer():
                old_branch=self.git('rev-parse','--verify',ref,check=False)
                rows=self.tree(base); expected={'change.json'}; seen=set()
                with tempfile.TemporaryDirectory(dir=self.home) as work:
                    env={'GIT_INDEX_FILE':str(Path(work)/'index'),'GIT_AUTHOR_NAME':author}
                    self.git('read-tree',base,env=env)
                    with self.reader() as read:
                        total=0
                        for r in c['files']:
                            p=r['p']; need(shared(p) and key(p) not in seen,'改动含越界或重名文件。'); seen.add(key(p))
                            prior=rows.get(key(p)); old=sha(read(prior[1])) if prior else None
                            need(r['old']==old and r['h']!=old,'贡献包与起点不符：'+p)
                            target=prior[0] if prior else p
                            if r['h'] is None:
                                deletion=b'0 '+b'0'*40+b'\t'+target.encode()+b'\0'
                                self.git('update-index','-z','--index-info',data=deletion,env=env); continue
                            name='files/'+p; expected.add(name); info=z.getinfo(name); total+=info.file_size
                            need(info.file_size<=MAX_FILE and total<=LIMIT,'贡献包超出容量。')
                            data=z.read(info); need(sha(data)==r['h'],'文件校验失败：'+p)
                            blob=self.git('hash-object','-w','--stdin',data=data).stdout.decode().strip()
                            self.git('update-index','--add','--cacheinfo','100644',blob,target,env=env)
                    need(set(names)==expected,'贡献包含多余文件。')
                    tree=self.git('write-tree',env=env).stdout.decode().strip()
                    self.tree(tree)
                    if old_branch.returncode==0:
                        prior=old_branch.stdout.decode().strip()
                        need(self.rev(prior+'^{tree}')==tree and self.rev(prior+'^')==base,'提交编号重复，请重新提交。')
                        return {'branch':batch,'commit':prior}
                    commit=self.git('commit-tree',tree,'-p',base,'-m',title,env=env).stdout.decode().strip()
                    self.git('update-ref',ref,commit,'0'*40)
                    return {'branch':batch,'commit':commit}
    def archive(self,batch):
        need(isinstance(batch,str) and BRANCH.fullmatch(batch),'分支编号无效。')
        with self.writer():
            ref='refs/heads/proposals/'+batch
            dest='refs/archive/proposals/'+batch
            if self.git('show-ref','--verify','--quiet',dest,check=False).returncode==0:
                return {'archived':batch}
            oid=self.rev(ref)
            tx=f'start\ncreate {dest} {oid}\ndelete {ref} {oid}\nprepare\ncommit\n'
            self.git('update-ref','--stdin',data=tx.encode())
            return {'archived':batch}
    def merge(self,batch,expected_head=None):
        need(isinstance(batch,str) and BRANCH.fullmatch(batch),'分支编号无效。')
        with self.writer():
            head=self.rev('refs/heads/master'); feature=self.rev('refs/heads/proposals/'+batch)
            if self.ancestor(feature,head): return {'commit':head}
            need(expected_head is None or expected_head==head,'主干已有新版本，请刷新后再合并。')
            merge=self.git('merge-tree','--write-tree','--name-only','--no-messages',head,feature,check=False)
            lines=merge.stdout.decode().splitlines()
            if merge.returncode==1: return {'conflicts':lines[1:]}
            need(merge.returncode==0 and lines and OID.fullmatch(lines[0]),'Git 合并失败。')
            self.tree(lines[0])
            title=self.git('log','-1','--format=%s',feature).stdout.decode().strip()
            commit=self.git('commit-tree',lines[0],'-p',head,'-p',feature,'-m',title).stdout.decode().strip()
            self.git('update-ref','refs/heads/master',commit,head)
            return {'commit':commit}

class Handler(BaseHTTPRequestHandler):
    server_version='MOHub/1'
    def setup(self):
        self.request.settimeout(30)
        super().setup()
    def log_message(self,fmt,*args):
        pass
    def reply(self,code,obj):
        data=compact(obj); self.send_response(code); self.send_header('Content-Type','application/json; charset=utf-8')
        self.send_header('Content-Length',str(len(data))); self.end_headers(); self.wfile.write(data)
    def handle_one(self):
        self.connection.settimeout(180)
        hub=self.server.hub; route=self.path.split('?')[0]
        if route=='/health' and self.command=='GET': return self.reply(200,{'service':'mo-version-hub','format':1})
        auth=self.headers.get('Authorization','')
        admin=hmac.compare_digest(auth,'Bearer '+self.server.keys['admin'])
        if not admin and not hmac.compare_digest(auth,'Bearer '+self.server.keys['player']): return self.reply(403,{'error':'此客户端没有访问权限。'})
        if self.command=='GET':
            if route=='/status': return self.reply(200,{**hub.status(),'admin':admin})
            if route.startswith('/manifest/'):
                oid=route.removeprefix('/manifest/'); hub.known(oid); return self.reply(200,hub.manifest(oid))
        if self.command=='POST' and route in ['/files','/submit','/merge','/archive']:
            if route in ('/merge','/archive') and not admin: return self.reply(403,{'error':'合并主干需要管理员客户端。'})
            length=int(self.headers.get('Content-Length',-1))
            need(0<=length<=(LIMIT+16*MB if route=='/submit' else 6*MB),'请求体大小无效。')
            with tempfile.TemporaryFile() as body:
                while length:
                    chunk=self.rfile.read(min(length,MB)); need(chunk,'连接中断。'); body.write(chunk); length-=len(chunk)
                body.seek(0)
                if route=='/submit': return self.reply(200,hub.submit(body))
                args=json.load(body)
            if route=='/archive': return self.reply(200,hub.archive(args['branch']))
            if route=='/merge': return self.reply(200,hub.merge(args['branch'],args['head']))
            with tempfile.TemporaryFile() as output:
                hub.payload(args['commit'],args['paths'],output)
                size=output.tell(); output.seek(0)
                self.send_response(200); self.send_header('Content-Type','application/zip'); self.send_header('Content-Length',str(size)); self.end_headers()
                while chunk:=output.read(MB): self.wfile.write(chunk)
                return
        self.reply(404,{'error':'接口不存在。'})
    def handle_request(self):
        try: self.handle_one()
        except (BrokenPipeError,ConnectionResetError,TimeoutError): pass
        except (KeyError,ValueError,TypeError,zipfile.BadZipFile) as e: self.reply(400,{'error':str(e)[:700]})
        except Exception as e:
            print(type(e).__name__,str(e)[:600],flush=True)
            self.reply(500,{'error':'服务器处理失败，请查看服务日志。'})
    do_GET=handle_request
    do_POST=handle_request

if __name__=='__main__':
    parser=argparse.ArgumentParser(); parser.add_argument('--home',type=Path,required=True); parser.add_argument('--port',type=int,default=23457)
    args=parser.parse_args(); hub=Hub(args.home)
    http=ThreadingHTTPServer(('0.0.0.0',args.port),Handler); http.hub=hub; http.keys=json.loads((args.home/'keys.json').read_text())
    tls=ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); tls.minimum_version=ssl.TLSVersion.TLSv1_2
    tls.load_cert_chain(str(args.home/'tls.crt'),str(args.home/'tls.key'))
    # Perform TLS handshakes in the request threads, with a bound on handshake time.
    http.socket=tls.wrap_socket(http.socket,server_side=True,do_handshake_on_connect=False)
    http.serve_forever()
