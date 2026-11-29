import io,json,subprocess,tempfile,unittest,uuid,zipfile
from pathlib import Path
from hub import sha
from workshop import Workshop

class WorkshopTests(unittest.TestCase):
    def setUp(self):
        tmp=tempfile.TemporaryDirectory();self.addCleanup(tmp.cleanup);home=Path(tmp.name)
        work=home/'src'; subprocess.run(['git','init','-qb','master',str(work)],check=True)
        (work/'.gitattributes').write_text('* -text\n',encoding='utf-8')
        self.original=b'[Tank]\r\nCost=700\r\nArmor=3\r\n'
        (work/'INI').mkdir();(work/'INI/MentalOmegaMaps.ini').write_bytes(b'[MultiMaps]\r\n')
        (work/'rulesmo.ini').write_bytes(self.original);(work/'base.json').write_text(json.dumps([dict(p='gamemd.exe',h='0'*64)]))
        subprocess.run(['git','-C',str(work),'add','.'],check=True)
        subprocess.run(['git','-C',str(work),'-c','user.name=Test','-c','user.email=t@local','commit','-qm','官方底版'],check=True)
        self.h=Workshop(home);subprocess.run(['git','clone','-q','--bare',str(work),str(self.h.repo)],check=True)
        self.h.init_catalog();self.base=self.h.rev('master')
    def mutate(self,op,author,**kw):
        r=dict(author=author,request=uuid.uuid4().hex,**kw);result=self.h.mutate(op,r)
        self.assertEqual(result,self.h.mutate(op,r));return result
    def save(self,base,path,data,author='甲'):
        rows=self.h.tree(base);prior=rows.get(path.lower());old=self.h.git('cat-file','blob',prior[1]).stdout if prior else None
        c=dict(author=author,base=base,title='本地改动',request=uuid.uuid4().hex,files=[dict(p=path,old=sha(old) if old is not None else None,h=sha(data) if data is not None else None)])
        buf=io.BytesIO()
        with zipfile.ZipFile(buf,'w') as z:
            z.writestr('change.json',json.dumps(c))
            if data is not None:z.writestr('files/'+path,data)
        buf.seek(0);return self.h.snapshot(buf)['commit']
    def publish(self,base,data,name,**kw):
        oid=self.save(base,'rulesmo.ini',data);return self.mutate('publish','甲',mode='new',name=name,save=oid,**kw)['revision']
    def combo(self,*r,**kw):return self.h.build(self.h.catalog(),dict(selection=list(r),**kw))
    def contents(self,result,p='rulesmo.ini'):return self.h.git('show',result['commit']+':'+p).stdout
    def test_combinations_and_pinned_tags(self):
        a=self.publish(self.base,self.original.replace(b'700',b'600'),'价格')
        b=self.publish(self.base,self.original.replace(b'Armor=3',b'Armor=5'),'护甲')
        tag=self.mutate('tag','房主',name='周五',selection=[a,b])
        self.assertEqual(self.contents(tag),b'[Tank]\r\nCost=600\r\nArmor=5\r\n')
        c=self.publish(self.base,self.original.replace(b'700',b'900'),'高价')
        conflict=self.combo(a,c)['conflict'];self.assertEqual(len(conflict['fields']),1)
        field=conflict['fields'][0];self.assertEqual((field['base'],field['left'],field['right']),('700','600','900'))
        r=self.combo(a,c,answers={conflict['token']:{'fields':{field['key']:'right'}}})
        self.assertIn(b'Cost=900',self.contents(r))
        save=self.save(self.combo(a)['commit'],'rulesmo.ini',self.original.replace(b'700',b'550'))
        v2=self.mutate('publish','甲',mode='update',source=a,name='价格 v2',save=save)['revision']
        self.assertIn(b'Cost=550',self.contents(self.combo(v2)))
        self.assertIn(b'Cost=600',self.contents(self.h.catalog()['tags'][tag['id']]))
        with self.assertRaises(ValueError):self.combo(a,v2)
    def test_delta_on_composite_and_authorship(self):
        a=self.publish(self.base,self.original.replace(b'700',b'600'),'A')
        ab=self.combo(a);modded=self.contents(ab).replace(b'Armor=3',b'Armor=5')
        b=self.publish(ab['commit'],modded,'B');self.assertEqual(self.contents(self.combo(b)),self.original.replace(b'Armor=3',b'Armor=5'))
        s=self.save(ab['commit'],'rulesmo.ini',modded,'乙')
        with self.assertRaises(ValueError):self.mutate('publish','乙',mode='update',source=a,save=s,name='不允许')
        fork=self.mutate('publish','乙',mode='fork',source=a,save=s,name='我的副本')['revision'];target=self.h.catalog()['revisions'][a]['mod']
        offer=self.mutate('offer','乙',revision=fork,target=target)['offer']
        with self.assertRaises(ValueError):self.mutate('review','乙',offer=offer,accept=True,head=a)
        self.mutate('review','甲',offer=offer,accept=True,head=a)
        head=self.h.catalog()['mods'][target]['head'];self.assertEqual(self.contents(self.combo(head)),modded)
    def test_binary_developer_resolution_and_dependency(self):
        import base64
        path='MapsMO/Standard/example.png'
        def graphic(v):return self.mutate('publish','甲',mode='new',name='图'+v,save=self.save(self.base,path,v.encode()))['revision']
        a,b=graphic('a'),graphic('b');c=self.combo(a,b)['conflict'];self.assertFalse(c['fields'])
        fixed=self.mutate('tag','开发者',name='兼容组合',selection=[a,b],answers={c['token']:{'choice':'file','data':base64.b64encode(b'combined').decode()}})
        self.assertEqual(self.contents(fixed,path),b'combined')
        r=self.publish(self.base,self.original.replace(b'700',b'900'),'配套',dependencies=[a])
        self.assertEqual(self.contents(self.combo(r),path),b'a')
if __name__=='__main__':unittest.main()
