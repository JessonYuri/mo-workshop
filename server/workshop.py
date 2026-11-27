"""A local group's immutable mod revisions, combinations and game-night tags."""
import base64
from datetime import datetime, timezone, timedelta
import json
import os
from pathlib import Path
import tempfile
import uuid

from hub import Hub, Handler, OID, BRANCH, MAX_FILE, LIMIT, MB, compact, sha, shared, key, label, need
from compose import merge_ini, textmerge

def now():
    return datetime.now(timezone(timedelta(hours=8))).isoformat(timespec='seconds')

class Workshop(Hub):
    def catalog(self):
        return json.loads((self.home/'workshop.json').read_bytes())

    def store(self,db):
        dest=self.home/'workshop.json'
        with tempfile.NamedTemporaryFile(dir=self.home,delete=False) as fp:
            fp.write(compact(db));fp.flush();os.fsync(fp.fileno())
        os.replace(fp.name,dest)

    def init_catalog(self):
        base=self.rev('master')
        self.store(dict(base=base,mods={},revisions={},tags={},offers={},receipts={}))
        self.pin(base)

    def pin(self,oid):
        self.git('update-ref','refs/mo/snapshots/'+oid,oid)

    def known(self,oid):
        need(isinstance(oid,str) and OID.fullmatch(oid),'版本编号无效。')
        need(self.git('show-ref','--verify','--quiet','refs/mo/snapshots/'+oid,check=False).returncode==0,'此快照不存在。')

    def check_edit_base(self,base):
        self.known(base)

    def snapshot(self,stream):
        result=self.submit(stream)
        self.pin(result['commit'])
        return result

    def status(self):
        db=self.catalog()
        return dict(format=2,base=db['base'],mods=list(db['mods'].values()),
                    revisions=[{k:v for k,v in r.items() if k!='layers'} for r in db['revisions'].values()],
                    tags=list(reversed(db['tags'].values())),offers=list(db['offers'].values()))

    def mutate(self,op,args):
        request=args.get('request');need(isinstance(request,str) and BRANCH.fullmatch(request),'缺少操作编号。')
        author=label(args.get('author'),40)
        signature=sha(compact([op,args]))
        with self.writer():
            db=self.catalog()
            if request in db['receipts']:
                old=db['receipts'][request];need(old[0]==signature,'操作编号已被使用。');return old[1]
            result=getattr(self,'do_'+op)(db,args,author)
            if 'conflict' not in result:
                db['receipts'][request]=[signature,result];self.store(db)
            return result

    def do_publish(self,db,a,author):
        mode=a['mode'];need(mode in ('new','update','fork'),'发布方式无效。')
        source=db['revisions'].get(a.get('source'))
        need(mode=='new' or source is not None,'请选择要更新或复制的玩法版本。')
        title=label(a['name'],80)
        layers=[] if mode=='new' else list(source['layers'])
        if a.get('save'):
            oid=a['save'];self.known(oid)
            need(self.git('for-each-ref','--count=1','--points-at='+oid,'--format=%(refname)','refs/heads/proposals/').stdout.strip(),'请选择已保存的改动。')
            layer=[self.rev(oid+'^'),oid]
            if layer not in layers:layers.append(layer)
        need(layers,'先保存一次文件改动。')
        deps=a.get('dependencies',source.get('dependencies',[]) if source and mode!='new' else [])
        need(isinstance(deps,list) and len(deps)<=32 and all(isinstance(x,str) and x in db['revisions'] for x in deps),'依赖版本无效。')
        modid=uuid.uuid4().hex
        if mode=='update':
            modid=source['mod'];mod=db['mods'][modid]
            need(mod['owner']==author,'只能更新自己的玩法。可以发布副本。')
            need(mod['head']==source['id'],'作者已发布新版，请刷新后重新选择。')
        else:
            need(all(m['name']!=title or m['owner']!=author for m in db['mods'].values()),'你的玩法库里已经有这个名称，可选择更新或另起名称。')
            db['mods'][modid]=dict(id=modid,name=title,owner=author)
        need(all(db['revisions'][rid]['mod']!=modid for rid in deps),'玩法不能依赖自己。')
        rid=uuid.uuid4().hex;mod=db['mods'][modid]
        revision=dict(id=rid,mod=modid,name=title,author=author,created=now(),layers=layers,
                      dependencies=list(dict.fromkeys(deps)),parent=source['id'] if source and mode!='new' else None)
        db['revisions'][rid]=revision;mod.update(head=rid,name=title)
        return {'mod':modid,'revision':rid}

    def do_offer(self,db,a,author):
        r=db['revisions'][a['revision']];dst=db['mods'][a['target']]
        need(db['mods'][r['mod']]['owner']==author and dst['owner']!=author,'请选择自己的副本和原作者的包。')
        ancestor=r.get('parent')
        while ancestor and db['revisions'][ancestor]['mod']!=dst['id']:
            ancestor=db['revisions'][ancestor].get('parent')
        need(ancestor,'此版本没有从目标玩法派生。')
        ident=uuid.uuid4().hex
        target=db['revisions'][dst['head']]
        def changed(layers,exclude):
            paths=set()
            for b,n in layers:
                if [b,n] not in exclude:
                    paths.update(self.git('diff','--no-renames','--name-only','-z',b,n).stdout.decode().strip('\0').split('\0'))
            return sorted(x for x in paths if x)
        summary={'incoming':changed(r['layers'],target['layers']),'replaced':changed(target['layers'],r['layers'])}
        db['offers'][ident]=dict(id=ident,revision=r['id'],target=dst['id'],expected=dst['head'],summary=summary,author=author,status='待采纳',created=now())
        return {'offer':ident}

    def do_review(self,db,a,author):
        o=db['offers'][a['offer']];mod=db['mods'][o['target']]
        need(mod['owner']==author and o['status']=='待采纳','只有原作者能处理待采纳的副本。')
        if a['accept']:
            need(a.get('head')==mod['head'],'原包刚刚更新，请刷新后再确认。')
            r=db['revisions'][o['revision']];rid=uuid.uuid4().hex
            db['revisions'][rid]={**r,'id':rid,'mod':mod['id'],'name':mod['name'],'parent':mod['head'],
                                  'adopted':r['id'],'created':now()}
            mod['head']=rid
        o['status']='已采纳' if a['accept'] else '已谢绝'
        return {'status':o['status']}

    def selection(self,db,ids):
        need(isinstance(ids,list) and len(ids)<=64,'选择的玩法过多。')
        order=[];versions={};active=set()
        def visit(rid):
            need(isinstance(rid,str) and rid in db['revisions'],'选中的玩法版本已失效。')
            r=db['revisions'][rid];mid=r['mod']
            need(mid not in active,'依赖形成循环。')
            if mid in versions:
                need(versions[mid]==rid,'组合包含同一玩法的两个不同版本。');return
            active.add(mid)
            for dep in r['dependencies']:visit(dep)
            active.remove(mid);versions[mid]=rid;order.append(r)
        for rid in ids:visit(rid)
        return order

    def write_blob(self,data):
        need(len(data)<=MAX_FILE,'文件超出容量限制。')
        return self.git('hash-object','-w','--stdin',data=data).stdout.decode().strip()

    def build(self,db,a):
        order=self.selection(db,a['selection']);answers=a.get('answers',{})
        need(isinstance(answers,dict),'冲突处理记录无效。')
        base=db['base']; rows_base=self.tree(base); rows=dict(rows_base);seen=set()
        trees={base:rows_base}
        def entries(commit):
            if commit not in trees:trees[commit]=self.tree(commit)
            return trees[commit]
        with self.reader() as read:
            for r in order:
                for before,after in r['layers']:
                    if (before,after) in seen:continue
                    seen.add((before,after));old,new=entries(before),entries(after)
                    for k in sorted(set(old)|set(new)):
                        past,live,incoming=old.get(k),rows.get(k),new.get(k)
                        oid=lambda entry:entry[1] if entry else None
                        b,l,n=map(oid,(past,live,incoming))
                        if b==n or l==n:continue
                        path=(live or incoming or past)[0]
                        result=incoming
                        if l!=b:
                            token=sha(compact([after,k,b,l,n]))
                            response=answers.get(token,{})
                            choice=response.get('choice')
                            if choice=='left':continue
                            if choice=='file':
                                data=base64.b64decode(response['data'],validate=True)
                                result=(path,self.write_blob(data),len(data))
                            elif choice=='delete':result=None
                            elif choice!='right':
                                merged=None;fields=[]
                                implicit=self.home/'implicit-rules.ini'
                                if n and (l and b or k=='rulesmo.ini' and implicit.is_file()) and k.endswith(('.ini','.map','.mpr','.yrm')):
                                    ancestor=read(b) if b else implicit.read_bytes()
                                    left=read(l) if l else implicit.read_bytes()
                                    right=read(n)
                                    if not any(b'\0' in x for x in (ancestor,left,right)):
                                        if k.endswith('.ini'):
                                            merged,fields=merge_ini(ancestor,left,right,response.get('fields',{}))
                                        else:merged=textmerge(ancestor,left,right)
                                if merged is None:
                                    return {'conflict':dict(token=token,path=path,incoming=r['name'],base=b,left=l,right=n,fields=fields)}
                                result=(path,self.write_blob(merged),len(merged))
                        if result is None:rows.pop(k,None)
                        else:rows[k]=result
        with tempfile.TemporaryDirectory(dir=self.home) as work:
            env={'GIT_INDEX_FILE':str(Path(work)/'index')}
            self.git('read-tree',base,env=env)
            changes=[]
            for k in set(rows)|set(rows_base):
                prev,cur=rows_base.get(k),rows.get(k)
                if cur==prev:continue
                if prev:changes.append(b'0 '+b'0'*40+b'\t'+prev[0].encode()+b'\0')
                if cur:changes.append(b'100644 '+cur[1].encode()+b'\t'+cur[0].encode()+b'\0')
            if changes:self.git('update-index','-z','--index-info',data=b''.join(changes),env=env)
            tree=self.git('write-tree',env=env).stdout.decode().strip();self.tree(tree)
        if not order:commit=base
        else:
            stamp='2001-01-01T00:00:00+00:00'
            title='玩法组合 '+sha(compact([r['id'] for r in order]))[:12]
            commit=self.git('commit-tree',tree,'-p',base,'-m',title,env={'GIT_AUTHOR_DATE':stamp,'GIT_COMMITTER_DATE':stamp}).stdout.decode().strip()
            self.pin(commit)
        return dict(commit=commit,selection=[r['id'] for r in order])

    def do_tag(self,db,a,author):
        result=self.build(db,a)
        if 'conflict' in result:return result
        ident=uuid.uuid4().hex;tag=dict(id=ident,name=label(a['name'],80),created=now(),author=author,**result)
        db['tags'][ident]=tag
        self.git('update-ref','refs/tags/night/'+ident,result['commit'],'0'*40)
        return tag

class WorkshopHandler(Handler):
    def handle_one(self):
        self.connection.settimeout(240)
        h=self.server.hub; path=self.path.split('?')[0]
        if self.command=='GET' and path=='/health':return self.reply(200,{'service':'mo-version-hub','format':2})
        from hmac import compare_digest
        if not compare_digest(self.headers.get('Authorization','').encode(),('Bearer '+self.server.keys['player']).encode()):
            return self.reply(403,{'error':'请使用群里的客户端。'})
        if self.command=='GET':
            if path=='/status':return self.reply(200,h.status())
            if path.startswith('/manifest/'):
                oid=path[10:];h.known(oid);return self.reply(200,h.manifest(oid))
            if path.startswith('/blob/'):
                oid=path[6:];need(bool(OID.fullmatch(oid)),'文件编号无效。')
                need(h.git('cat-file','-t',oid).stdout.strip()==b'blob','文件不存在。')
                data=h.git('cat-file','blob',oid).stdout
                self.send_response(200);self.send_header('Content-Length',str(len(data)));self.end_headers();self.wfile.write(data);return
        if self.command!='POST':return self.reply(404,{'error':'接口不存在。'})
        ops={'/publish','/offer','/review','/tag','/compose','/files','/snapshot'}
        need(path in ops,'客户端需要更新。')
        length=int(self.headers.get('Content-Length',-1))
        cap=LIMIT+16*MB if path=='/snapshot' else (MAX_FILE*2 if path in ('/compose','/tag') else 8*MB)
        need(0<=length<=cap,'请求大小无效。')
        with tempfile.TemporaryFile() as stream:
            while length:
                chunk=self.rfile.read(min(length,MB));need(chunk,'连接中断。');stream.write(chunk);length-=len(chunk)
            stream.seek(0)
            if path=='/snapshot':return self.reply(200,h.snapshot(stream))
            a=json.load(stream)
        if path=='/files':
            with tempfile.TemporaryFile() as out:
                h.payload(a['commit'],a['paths'],out);size=out.tell();out.seek(0)
                self.send_response(200);self.send_header('Content-Type','application/zip');self.send_header('Content-Length',str(size));self.end_headers()
                while chunk:=out.read(MB):self.wfile.write(chunk)
            return
        if path=='/compose':return self.reply(200,h.build(h.catalog(),a))
        return self.reply(200,h.mutate(path[1:],a))

if __name__=='__main__':
    import argparse,ssl
    from http.server import ThreadingHTTPServer
    parser=argparse.ArgumentParser();parser.add_argument('--home',type=Path,required=True);parser.add_argument('--port',type=int,default=23457)
    parser.add_argument('--bind',default='0.0.0.0');args=parser.parse_args();home=args.home.resolve()
    http=ThreadingHTTPServer((args.bind,args.port),WorkshopHandler);http.hub=Workshop(home);http.keys=json.loads((home/'keys.json').read_text())
    ctx=ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER);ctx.minimum_version=ssl.TLSVersion.TLSv1_2
    ctx.load_cert_chain(str(home/'tls.crt'),str(home/'tls.key'));http.socket=ctx.wrap_socket(http.socket,server_side=True,do_handshake_on_connect=False)
    http.serve_forever()
