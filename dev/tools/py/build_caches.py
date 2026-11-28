# plan: caches.json = hidden stash barrels + buried boxes
import json,os,collections
W=r'C:/Users/XOS/Documents/deepseek-harness/default-workspace'; D=r'C:/Users/XOS/Desktop/自定义/塔科夫地图'
raw=json.load(open(os.path.join(W,'td_maps_full.json'),encoding='utf-8'))['data']['maps']
ours=json.load(open(os.path.join(D,'maps.json'),encoding='utf-8'))
alias={'factory4_day':'factory','factory4_night':'night-factory','bigmap':'customs','rezervbase':'reserve',
 'laboratory':'the-lab','labyrinth':'the-labyrinth','tarkovstreets':'streets-of-tarkov',
 'sandbox':'ground-zero','sandbox_high':'ground-zero-21'}
donor={'the-lab-dark':'the-lab','infected-lab':'the-lab','infected-factory':'factory',
 'ground-zero-tutorial':'ground-zero','the-labyrinth':'the-labyrinth'}
by={mp['normalizedName']:mp for mp in raw.values()}
BARREL='5d6d2bb386f774785b07a77a'; BOX='5d6d2b5486f774785c2ba8ea'
def fkey(f):
    return f['Image']+('#'+f['Group'] if f.get('Group') else '')
def pick_floor(mp,y):
    fs=mp.get('Floors') or []
    if not fs: return ''
    for f in fs:
        lo=f.get('Low'); hi=f.get('High')
        if lo is not None and hi is not None and lo<=y<hi: return fkey(f)
    return fkey(min(fs,key=lambda f:abs(((f.get('Low') or 0)+(f.get('High') or 0))/2-y)))
out=collections.defaultdict(list)
for key,mp in ours.items():
    norm=alias.get(key,key)
    src=by.get(norm) or by.get(donor.get(norm,''))
    if not src: continue
    for c in (src.get('lootContainers') or []):
        t=c.get('lootContainer')
        if t not in (BARREL,BOX): continue
        p=c.get('position') or {}
        x,z,y=p.get('x',0),p.get('z',0),p.get('y',0)
        u=mp['A']*x+mp['B']*z+mp['C']; v=mp['D']*x+mp['E']*z+mp['F']
        if not(-0.08<=u<=1.08 and -0.08<=v<=1.08): continue
        out[key].append({'n':'埋藏桶' if t==BARREL else '草盖埋藏点','u':round(u,4),'v':round(v,4),'f':pick_floor(mp,y)})
path=os.path.join(D,'caches.json')
json.dump(out,open(path,'w',encoding='utf-8'),ensure_ascii=False,separators=(',',':'))
print('bytes',os.path.getsize(path),'maps',len(out),'total',sum(len(v) for v in out.values()))
for k in sorted(out): print(k,len(out[k]))
