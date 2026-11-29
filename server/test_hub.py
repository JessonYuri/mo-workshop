import io
import json
import subprocess
import tempfile
import unittest
import uuid
import zipfile
from pathlib import Path
from hub import Hub,sha

class BranchTest(unittest.TestCase):
    def setUp(self):
        self.tmp=tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        home=Path(self.tmp.name); self.hub=Hub(home); work=home/'seed'
        subprocess.run(['git','init','-q','-b','master',str(work)],check=True)
        (work/'.gitattributes').write_text('* -text\n',encoding='utf-8')
        (work/'INI').mkdir()
        (work/'INI/MentalOmegaMaps.ini').write_bytes(b'[MultiMaps]\r\n')
        self.original=b'[Tank]\r\nCost=7\r\n\r\n; a\r\n; b\r\n; c\r\n; d\r\n\r\n[Ship]\r\nArmor=3\r\n'
        (work/'rulesmo.ini').write_bytes(self.original)
        (work/'base.json').write_text(json.dumps([{'p':'gamemd.exe','h':'0'*64}]))
        subprocess.run(['git','-C',str(work),'add','.'],check=True)
        subprocess.run(['git','-C',str(work),'-c','user.email=a@local','-c','user.name=a','commit','-qm','初始'],check=True)
        subprocess.run(['git','clone','-q','--bare',str(work),str(self.hub.repo)],check=True)
        self.base=self.hub.rev('master')
    def contribution(self,p,new,old):
        body=io.BytesIO(); branch=uuid.uuid4().hex
        with zipfile.ZipFile(body,'w') as z:
            r={'p':p,'h':None if new is None else sha(new),'old':None if old is None else sha(old)}
            c={'base':self.base,'request':branch,'title':'测试分支','author':'测试玩家','files':[r]}
            z.writestr('change.json',json.dumps(c))
            if new is not None: z.writestr('files/'+p,new)
        body.seek(0); result=self.hub.submit(body)
        body.seek(0); self.assertEqual(result,self.hub.submit(body))
        return branch
    def test_three_way_and_conflict(self):
        a=self.contribution('rulesmo.ini',self.original.replace(b'Cost=7',b'Cost=6'),self.original)
        b=self.contribution('rulesmo.ini',self.original.replace(b'Armor=3',b'Armor=5'),self.original)
        c=self.contribution('rulesmo.ini',self.original.replace(b'Cost=7',b'Cost=8'),self.original)
        self.hub.merge(a); head=self.hub.merge(b)['commit']
        self.assertEqual(self.hub.git('show',head+':rulesmo.ini').stdout,self.original.replace(b'Cost=7',b'Cost=6').replace(b'Armor=3',b'Armor=5'))
        self.assertEqual(self.hub.merge(c)['conflicts'],['rulesmo.ini'])
        self.assertEqual(self.hub.rev('master'),head)
        self.assertEqual(len(self.hub.status()['proposals']),1)
        self.assertEqual(len(self.hub.manifest(head)['files']),2)
        self.hub.archive(c); self.assertEqual(self.hub.status()['proposals'],[])
        self.assertEqual(self.hub.rev('refs/archive/proposals/'+c+'^'),self.base)
    def test_deletion_addition_private(self):
        a=self.contribution('rulesmo.ini',None,self.original); self.hub.merge(a)
        b=self.contribution('MapsMO/Standard/新图.map',b'new',None); head=self.hub.merge(b)['commit']
        output=io.BytesIO(); self.hub.payload(head,['MapsMO/Standard/新图.map'],output)
        with zipfile.ZipFile(output) as z: self.assertEqual(z.read('files/MapsMO/Standard/新图.map'),b'new')
        with self.assertRaises(ValueError): self.contribution('RA2MO.ini',b'private',None)
if __name__=='__main__': unittest.main()
