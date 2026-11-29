"""Three-way composition of game INI files; retain opaque bytes and original encodings."""
import re
import subprocess
import tempfile
from pathlib import Path

def clean_line(line):
    clean=line.removeprefix(b'\xef\xbb\xbf').strip()
    if not clean or clean.startswith((b';',b'#')): return b''
    # A semicolon only starts a comment at the start of a line or after
    # whitespace.  Values such as "C:\path;name" must keep their semicolons.
    return re.sub(rb'\s+[;#].*$',b'',clean).strip()

def section_name(clean):
    match=re.fullmatch(rb'\[([^\]]+)\]',clean)
    return match[1].strip().lower() if match else None

def sections(data):
    lines=data.splitlines(keepends=True)
    values={}; positions={}; ends={}; section=None; duplicates=set()
    for i,line in enumerate(lines):
        clean=clean_line(line)
        if not clean: continue
        name=section_name(clean)
        if name is not None:
            if section is not None: ends[section]=i
            section=name
        elif section is not None and b'=' in clean:
            k,v=clean.split(b'=',1); pair=(section,k.strip().lower())
            if pair in values: duplicates.add(pair)
            values[pair]=v.strip();positions[pair]=i
    if section is not None: ends[section]=len(lines)
    return lines,values,positions,ends,duplicates

def display(value):
    if value is None:return '（删除）'
    for enc in ('utf-8','gb18030'):
        try:return value.decode(enc)
        except UnicodeError:pass
    return value.decode('latin1')

def textmerge(base,left,right):
    with tempfile.TemporaryDirectory() as d:
        files=[Path(d)/name for name in ('current','base','incoming')]
        for p,data in zip(files,(left,base,right)):p.write_bytes(data)
        r=subprocess.run(['git','merge-file','-p',*files],stdout=subprocess.PIPE,stderr=subprocess.PIPE)
        return r.stdout if r.returncode==0 else None

def merge_ini(base,left,right,answers):
    raw=textmerge(base,left,right)
    src=sections(base);cur=sections(left);inc=sections(right)
    old,here,other=src[1],cur[1],inc[1]
    edits=[k for k in dict.fromkeys([*other,*old]) if old.get(k)!=other.get(k)]
    if any(k in src[4]|cur[4]|inc[4] for k in edits):
        return raw,[]   # ambiguous duplicate keys require a clean line merge or manual resolution
    expected=here.copy();changes={};conflicts=[]
    for pair in edits:
        a,b,c=old.get(pair),here.get(pair),other.get(pair)
        if b==c:continue
        if b!=a:
            token=pair[0].hex()+'.'+pair[1].hex()
            choice=answers.get(token)
            if choice not in ('left','right'):
                conflicts.append(dict(key=token,field='['+display(pair[0])+'] '+display(pair[1]),
                                      base=display(a),left=display(b),right=display(c)))
                continue
            if choice=='left':continue
        changes[pair]=c
        if c is None:expected.pop(pair,None)
        else:expected[pair]=c
    if conflicts:return None,conflicts
    if raw is not None and sections(raw)[1]==expected:return raw,[]
    if not edits:return left,[]   # semantic values agree; only comments/whitespace differ
    lines=list(cur[0]);insert={};new={};nl=b'\r\n' if b'\r\n' in left else b'\n'
    for pair,value in changes.items():
        if pair in cur[2]:
            idx=cur[2][pair]
            if value is None:lines[idx]=b''
            else:lines[idx]=inc[0][inc[2][pair]].rstrip(b'\r\n')+nl
        elif value is not None:
            section=pair[0];line=inc[0][inc[2][pair]].rstrip(b'\r\n')+nl
            if section in cur[3]:insert.setdefault(cur[3][section],[]).append(line)
            else:
                header=next((x for x in inc[0] if section_name(clean_line(x))==section),None)
                if header is None:continue
                new.setdefault(section,[header.removeprefix(b'\xef\xbb\xbf').rstrip(b'\r\n')+nl]).append(line)
    out=bytearray()
    for i in range(len(lines)+1):
        if i in insert:
            if out and not out.endswith(b'\n'):out.extend(nl)
            out.extend(b''.join(insert[i]))
        if i<len(lines):out.extend(lines[i])
    for group in new.values():out.extend(nl+b''.join(group))
    result=bytes(out)
    return (result if sections(result)[1]==expected else None),[]
