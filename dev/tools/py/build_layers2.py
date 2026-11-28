# plan: spawns/switches/transits/mapinfo payloads
import json, os, collections
W=r'C:/Users/XOS/Documents/deepseek-harness/default-workspace'
D=r'C:/Users/XOS/Desktop/自定义/塔科夫地图'
raw=json.load(open(os.path.join(W,'td_maps_full.json'),encoding='utf-8'))['data']['maps']
ours=json.load(open(os.path.join(D,'maps.json'),encoding='utf-8'))
alias={'factory4_day':'factory','factory4_night':'night-factory','bigmap':'customs','rezervbase':'reserve',
 'laboratory':'the-lab','labyrinth':'the-labyrinth','tarkovstreets':'streets-of-tarkov',
 'sandbox':'ground-zero','sandbox_high':'ground-zero-21'}
donor={'the-lab-dark':'the-lab','infected-lab':'the-lab','infected-factory':'factory',
 'ground-zero-tutorial':'ground-zero','the-labyrinth':'the-labyrinth'}
by={mp['normalizedName']:mp for mp in raw.values()}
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

spawns=collections.defaultdict(list); switches=collections.defaultdict(list)
transits=collections.defaultdict(list); weapons=collections.defaultdict(list); info={}
for key,mp in ours.items():
    norm=alias.get(key,key)
    src=by.get(norm) or by.get(donor.get(norm,''))
    if not src: continue
    info[key]={'duration':src.get('raidDuration'),'players':src.get('players'),'enemies':len(src.get('enemies') or [])}
    for s in src.get('spawns') or []:
        p=s.get('position') or {}; u,v=proj(mp,p.get('x',0),p.get('z',0))
        if not inside(u,v): continue
        sides=s.get('sides') or []; cats=s.get('categories') or []
        if 'boss' in cats: t='boss'
        elif 'pmc' in sides or 'botpmc' in cats: t='pmc'
        elif 'scav' in sides: t='scav'
        else: t='bot'
        spawns[key].append({'u':round(u,4),'v':round(v,4),'f':pick_floor(mp,p.get('y',0)),'t':t})
    for sw in src.get('switches') or []:
        p=sw.get('position') or {}; u,v=proj(mp,p.get('x',0),p.get('z',0))
        if not inside(u,v): continue
        switches[key].append({'u':round(u,4),'v':round(v,4),'f':pick_floor(mp,p.get('y',0)),'n':sw.get('switchType') or '开关'})
    for tr in src.get('transits') or []:
        p=tr.get('position') or {}; u,v=proj(mp,p.get('x',0),p.get('z',0))
        if not inside(u,v): continue
        transits[key].append({'u':round(u,4),'v':round(v,4),'f':pick_floor(mp,p.get('y',0)),'n':'转移点'})
    for w in src.get('stationaryWeapons') or []:
        p=w.get('position') or {}; u,v=proj(mp,p.get('x',0),p.get('z',0))
        if not inside(u,v): continue
        weapons[key].append({'u':round(u,4),'v':round(v,4),'f':pick_floor(mp,p.get('y',0)),'n':'固定武器'})
def dump(name,obj):
    path=os.path.join(D,name)
    json.dump(obj,open(path,'w',encoding='utf-8'),ensure_ascii=False,separators=(',',':'))
    print(name,os.path.getsize(path),'maps',len(obj),'items',sum(len(v) for v in obj.values()))
dump('spawns.json',spawns); dump('switches.json',switches); dump('transits.json',transits); dump('weapons.json',weapons)
dump('mapinfo.json',info)
