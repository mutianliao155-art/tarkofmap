# -*- coding: utf-8 -*-
"""按仿射拟合把 eftarkov 有、我们缺的 PMC/SCAV 出口补进 extracts.json（残差大的图跳过）。可重跑（已存在同名同阵营则跳过）。"""
import json, io, sys, re, difflib, math, shutil
sys.stdout = io.TextIOWrapper(sys.stdout.buffer, encoding='utf-8')
SRC='dev/sources/eftarkov-exits.json'; DST='extracts.json'; LOG='dev/reports/eftarkov-add-log.txt'
MAXRES=0.03
def norm(s): return re.sub(r'[\s（）()\[\]【】·、,，.。\-—_/]','',s).replace('的','')
CAT={'PMC':'pmc','SCAV':'scav','转移点':'shared'}
def solve(A,b):
    n=len(A);m=3
    M=[[sum(A[k][i]*A[k][j] for k in range(n)) for j in range(m)]+[sum(A[k][i]*b[k] for k in range(n))] for i in range(m)]
    for i in range(m):
        p=max(range(i,m),key=lambda r:abs(M[r][i]));M[i],M[p]=M[p],M[i]
        for r in range(m):
            if r!=i:
                f=M[r][i]/M[i][i];M[r]=[M[r][k]-f*M[i][k] for k in range(m+1)]
    return [M[i][m]/M[i][i] for i in range(m)]
src=json.load(open(SRC,encoding='utf-8')); ours=json.load(open(DST,encoding='utf-8'))
shutil.copyfile(DST,DST+'.bak-eftarkov-add')
log=[]; added=[]
for key,S in src.items():
    if not ours.get(key): log.append(f'SKIP {key}: 没有该图'); continue
    pairs=[]
    for row in S['rows']:
        f=CAT.get(row['cat'],'shared'); nt=norm(row['title']); best=None;bs=0
        for e in ours[key]:
            ef=e.get('faction') or 'pmc'
            if ef!=f: continue
            r=difflib.SequenceMatcher(None,nt,norm(e['name'])).ratio()
            if r>bs: bs,best=r,e
        if bs>=0.85: pairs.append((row,best))
    if len(pairs)<5: log.append(f'SKIP {key}: 锚点仅 {len(pairs)}'); continue
    A=[];bu=[];bv=[]
    for row,e in pairs:
        A.append([row['x']/S['W'],row['y']/S['H'],1]);bu.append(e['u']);bv.append(e['v'])
    cu=solve(A,bu);cv=solve(A,bv)
    res=[math.hypot(cu[0]*a[0]+cu[1]*a[1]+cu[2]-u,cv[0]*a[0]+cv[1]*a[1]+cv[2]-v) for a,u,v in zip(A,bu,bv)]
    if max(res)>MAXRES: log.append(f'SKIP {key}: 残差 {max(res):.3f} > {MAXRES}'); continue
    for row in S['rows']:
        fac=CAT.get(row['cat'],'shared')
        if fac not in ('pmc','scav'): continue
        nt=norm(row['title'])
        def dups(e):
            ne=norm(e['name'])
            return difflib.SequenceMatcher(None,nt,ne).ratio()>=0.8 or nt in ne or ne in nt
        dup=any(dups(e) for e in ours[key])
        if dup: continue
        u=cu[0]*row['x']/S['W']+cu[1]*row['y']/S['H']+cu[2]
        v=cv[0]*row['x']/S['W']+cv[1]*row['y']/S['H']+cv[2]
        if not (0.0<=u<=1.0 and 0.0<=v<=1.0):
            log.append(f'SKIP {key} {row["title"]}: 预测越界 u={u:.3f} v={v:.3f}'); continue
        desc=(row.get('desc') or '').replace('\r\n','\n')
        need=[re.sub(r'\s+',' ',x).strip()[:180] for x in desc.split('\n') if x.strip()] if desc and not desc.startswith('马拉松转移点') else []
        img=ours[key][0]['image']
        ours[key].append({'name':row['title'],'image':img,'u':round(u,4),'v':round(v,4),'faction':fac,'need':need})
        added.append((key,row['title'],fac,round(u,4),round(v,4),bool(need)))
        log.append(f'ADD {key:14s} {row["title"]:24s} [{fac}] u={u:.4f} v={v:.4f} need={len(need)}')
json.dump(ours,open(DST,'w',encoding='utf-8'),ensure_ascii=False,separators=(',',':'))
open(LOG,'w',encoding='utf-8').write('\n'.join(log)+'\n')
print('added',len(added),'total',sum(len(v) for v in ours.values()))
for a in added: print(' ',a)
