"""Seed an empty Git worktree with the shared subset of one MO installation."""
import hashlib
import json
import os
import shutil
import subprocess
import sys
from pathlib import Path
from hub import shared, key

def base_hash(path):
    parts=hashlib.sha256()
    with path.open('rb') as f:
        while block:=f.read(8*1024*1024):
            parts.update(hashlib.sha256(block).digest())
    return parts.hexdigest()

def seed(game,out):
    if not (game/'MentalOmegaClient.exe').is_file(): raise ValueError('选择游戏根目录')
    out.mkdir(exist_ok=False)
    base=[]; tracked=[]
    for f in game.rglob('*'):
        if not f.is_file() or f.is_symlink(): continue
        p=f.relative_to(game).as_posix()
        if shared(p):
            dest=out/p; dest.parent.mkdir(parents=True,exist_ok=True); shutil.copyfile(f,dest); tracked.append(p)
        elif '/' not in p and (key(p).endswith('.mix') or key(p) in ('ares.dll','gamemd.exe','syringe.exe')):
            base.append({'p':p,'h':base_hash(f)})
    (out/'base.json').write_text(json.dumps(sorted(base,key=lambda r:key(r['p'])),ensure_ascii=False,indent=2)+'\n',encoding='utf-8')
    (out/'.gitattributes').write_text('* -text\n*.ini diff merge=text\n*.map diff merge=text\n*.yrm diff merge=text\n*.mpr diff merge=text\n*.png binary\n*.csf binary\n',encoding='utf-8')
    # Keep normal Git use in the maintainer checkout limited to game material.
    ignore=['*','!/.gitattributes','!/.gitignore','!/base.json']
    ignore+=['!/'+x+'.ini' for x in ('rulesmo','artmo','aimo','soundmo','evamo','thememo')]
    ignore+=['!/ra2md.csf','!/stringtable[0-9]*.csf','!/INI/','!/INI/BattleClient.ini','!/INI/MentalOmegaMaps.ini',
             '!/INI/Game Options/','!/INI/Game Options/*.ini','!/INI/Map Code/','!/INI/Map Code/*.ini',
             '!/Resources/','!/Resources/GameOptions.ini','!/MapsMO/','!/MapsMO/Standard/']
    ignore+=['!/MapsMO/Standard/*.'+ext for ext in ('map','yrm','mpr','png')]
    (out/'.gitignore').write_text('\n'.join(ignore)+'\n')
    def git(*args): subprocess.run(['git','-C',str(out),*args],check=True,stdout=subprocess.DEVNULL,
                                   env={**os.environ,'GIT_LITERAL_PATHSPECS':'1'})
    git('init','-b','master'); git('config','user.name','联机版本管家');git('config','user.email','group@localhost')
    git('add','-f','--','.gitattributes','.gitignore','base.json',*tracked)
    git('commit','-m','初始共享版本')
    print('已建立主干：',len(tracked),'个共享文件，',len(base),'个本体指纹。')
if __name__=='__main__': seed(Path(sys.argv[1]).resolve(),Path(sys.argv[2]).resolve())
