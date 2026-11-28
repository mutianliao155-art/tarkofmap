# plan: doors+loot payloads v2
import json,os,collections
W=r'C:/Users/XOS/Documents/deepseek-harness/default-workspace'
D=r'C:/Users/XOS/Desktop/自定义/塔科夫地图'
raw=json.load(open(os.path.join(W,'td_maps_full.json'),encoding='utf-8'))['data']['maps']
zh=json.load(open(os.path.join(W,'td_items_zh.json'),encoding='utf-8'))['data']
items=json.load(open(os.path.join(W,'td_items.json'),encoding='utf-8'))['data']['items']
ours=json.load(open(os.path.join(D,'maps.json'),encoding='utf-8'))
alias={'factory4_day':'factory','factory4_night':'night-factory','bigmap':'customs','rezervbase':'reserve',
 'laboratory':'the-lab','labyrinth':'the-labyrinth','tarkovstreets':'streets-of-tarkov',
 'sandbox':'ground-zero','sandbox_high':'ground-zero-21'}
donor={'the-lab-dark':'the-lab','infected-lab':'the-lab','infected-factory':'factory',
 'ground-zero-tutorial':'ground-zero','the-labyrinth':'the-labyrinth'}
by={mp['normalizedName']:mp for mp in raw.values()}
def keyname(kid):
    nm=zh.get(kid+' Name')
    if nm: return nm
    it=items.get(kid) or {}
    n=it.get('name','')
    if n.endswith(' Name'): n=it.get('wikiLink','').rsplit('/',1)[-1].replace('_',' ')
    return n or '未知钥匙'
def fkey(f):
    return f['Image']+('#'+f['Group'] if f.get('Group') else '')
def pick_floor(mp,y):
    fs=mp.get('Floors') or []
    if not fs: return ''
    for f in fs:
        lo=f.get('Low'); hi=f.get('High')
        if lo is not None and hi is not None and lo<=y<hi: return fkey(f)
    return fkey(min(fs,key=lambda f:abs(((f.get('Low') or 0)+(f.get('High') or 0))/2-y)))
def proj(mp,x,z):
    return mp['A']*x+mp['B']*z+mp['C'], mp['D']*x+mp['E']*z+mp['F']
def inside(u,v): return -0.08<=u<=1.08 and -0.08<=v<=1.08
doors=collections.defaultdict(list); loot=collections.defaultdict(list); loose=collections.defaultdict(list)
for key,mp in ours.items():
    norm=alias.get(key,key)
    src=by.get(norm) or by.get(donor.get(norm,''))
    if not src: continue
    for l in src.get('locks') or []:
        if l.get('lockType')!='door' or not l.get('key'): continue
        pos=l.get('position') or {}; u,v=proj(mp,pos.get('x',0),pos.get('z',0))
        if not inside(u,v): continue
        doors[key].append({'n':keyname(l['key']),'u':round(u,4),'v':round(v,4),'f':pick_floor(mp,pos.get('y',0))})
    for src_list,out in ((src.get('lootContainers'),loot),(src.get('lootLoose'),loose)):
        for c in src_list or []:
            pos=c.get('position') or {}; u,v=proj(mp,pos.get('x',0),pos.get('z',0))
            if not inside(u,v): continue
            out[key].append((round(u,3),round(v,3),pick_floor(mp,pos.get('y',0))))
def dedupe(rows):
    seen=set(); out=[]
    for u,v,f in rows:
        k=(u,v,f)
        if k in seen: continue
        seen.add(k); out.append({'u':u,'v':v,'f':f})
    return out
res={'doors.json':{k:v for k,v in doors.items() if v},
     'loot.json':{k:dedupe(v) for k,v in loot.items() if v},
     'loose.json':{k:dedupe(v) for k,v in loose.items() if v}}
for name,obj in res.items():
    path=os.path.join(W,name)
    json.dump(obj,open(path,'w',encoding='utf-8'),ensure_ascii=False,separators=(',',':'))
    print(name,os.path.getsize(path),'maps',len(obj),'items',sum(len(v) for v in obj.values()))
print('loot floors customs',sorted(set(x['f'] for x in res['loot.json'].get('bigmap',[]))))
print('loot floors interchange',sorted(set(x['f'] for x in res['loot.json'].get('interchange',[]))))
