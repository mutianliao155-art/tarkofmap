
import json,os
W=r"C:/Users/XOS/Documents/deepseek-harness/default-workspace"
D=r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
maps=json.load(open(os.path.join(D,'maps.json'),encoding='utf-8'))
tasks=json.load(open(os.path.join(W,'td_tasks_new.json'),encoding='utf-8'))['data']['tasks']
zh=json.load(open(os.path.join(W,'td_tasks_zh_new.json'),encoding='utf-8'))['data']
full=json.load(open(os.path.join(W,'td_maps_full.json'),encoding='utf-8'))['data']['maps']
namemap={mid:(m.get('normalizedName') or '').lower() for mid,m in full.items()}
OFF2OUR={'factory':'factory4_day','night-factory':'factory4_night','customs':'bigmap','reserve':'rezervbase','the-lab':'laboratory','the-lab-dark':'the-lab-dark','the-labyrinth':'labyrinth','streets-of-tarkov':'tarkovstreets','ground-zero':'sandbox','ground-zero-21':'sandbox_high','ground-zero-tutorial':'sandbox','woods':'woods','interchange':'interchange','shoreline':'shoreline','lighthouse':'lighthouse','terminal':'terminal','icebreaker':'icebreaker','laboratory':'laboratory'}
def uv(p,mp): return (mp['A']*p['x']+mp['B']*p['z']+mp['C'], mp['D']*p['x']+mp['E']*p['z']+mp['F'])
def proj_for(key,y):
    mp=maps.get(key)
    if not mp: return None
    fl=mp.get('Floors') or []
    if fl:
        for f in fl:
            lo,hi=f.get('Low'),f.get('High')
            if lo is not None and hi is not None and lo<=y<hi: return f,f.get('Image')
        return None
    return mp,mp.get('Image')
lines=[]
def reason(tid):
    t=tasks[tid]; named=zh.get(tid+' name') or ''
    why=[]
    zmap=set(); nobs=0
    for o in t.get('objectives') or []:
        for z in o.get('zones') or []:
            key=OFF2OUR.get(namemap.get(z.get('map'),''))
            if not key or key not in maps: why.append('map:'+str(z.get('map'))+':'+str(namemap.get(z.get('map')))); continue
            zmap.add(key)
            ol=z.get('outline') or []
            if len(ol)<3: why.append('no-outline:'+key); continue
            pos=z.get('position') or {}
            pf=proj_for(key,pos.get('y',0))
            if not pf: why.append('no-floor:'+key); continue
            mp,img=pf; cu,cv=uv(pos,mp)
            if not(-0.08<=cu<=1.08 and -0.08<=cv<=1.08): why.append('oob:'+key+':%.2f,%.2f'%(cu,cv))
        nobs+=1
    return named, sorted(zmap), why
ours=json.load(open(os.path.join(D,'tasks.json'),encoding='utf-8'))['tasks']
ours_ids={x['id'] for x in ours}
# focus task
for tid in ('657315e270bb0b8dba00cc48',):
    t=tasks[tid]; lines.append('### '+zh.get(tid+' name','')+' id='+tid+' wiki='+str(t.get('wikiLink')))
    for o in t.get('objectives') or []:
        lines.append('OBJ type=%s desc=%s optional=%s'%(o.get('type'), zh.get(o.get('id'),''), o.get('optional')))
        for z in o.get('zones') or []:
            nm=namemap.get(z.get('map'),'')
            key=OFF2OUR.get(nm)
            pos=z.get('position') or {}
            ol=z.get('outline') or []
            extra=''
            if key in maps and len(ol)>=3:
                cu,cv=uv(pos,maps[key]); extra='uv=%.3f,%.3f'%(cu,cv)
            lines.append('  zone map=%s(%s)->%s outline=%d pos=%s %s'%(z.get('map'),nm,key,len(ol),pos,extra))
# aggregate reasons for all missing
from collections import Counter
cnt=Counter(); samples={}
for tid,t in tasks.items():
    if tid in ours_ids: continue
    named,zmap,why=reason(tid)
    if not why: why=['no-zone'] if not zmap else ['unclear']
    key=tuple(sorted({w.split(':')[0] for w in why}))
    cnt[key]+=1
    samples.setdefault(key,[]).append(named or tid)
lines.append('### missing reasons '+json.dumps({','.join(k):v for k,v in cnt.items()},ensure_ascii=False))
for k,v in cnt.items():
    lines.append('%s => %d, e.g. %s'%(','.join(k), v, '; '.join(samples[k][:6])))
open(os.path.join(W,'task_report.txt'),'w',encoding='utf-8').write('\n'.join(lines))
print('lines',len(lines), len(tasks)-len(ours_ids))
