import json, os
W = r'C:/Users/XOS/Documents/deepseek-harness/default-workspace'
D = r'C:/Users/XOS/Desktop/自定义/塔科夫地图'
maps = json.load(open(os.path.join(D,'maps.json'), encoding='utf-8'))
tasks_raw = json.load(open(os.path.join(W,'td_tasks_new.json'), encoding='utf-8'))['data']['tasks']
zh = json.load(open(os.path.join(W,'td_tasks_zh_new.json'), encoding='utf-8'))['data']
tr = json.load(open(os.path.join(W,'td_traders.json'), encoding='utf-8'))['data']
TRADER_ZH = {'prapor':'普拉波','therapist':'医生','fence':'黑市商人 Fence','skier':'滑雪者','peacekeeper':'和事佬',
 'mechanic':'技工','ragman':'收破烂的','jaeger':'猎人','lightkeeper':'灯塔看守人','taran':'塔兰',
 'radio-station':'广播站','btr-driver':'BTR 司机','ref':'Ref','mr-kerman':'克曼先生','voevoda':'沃耶沃达'}
trader_name = {}
for k, v in tr.items():
    nn = (v.get('normalizedName') or '').lower()
    trader_name[k] = TRADER_ZH.get(nn) or nn or k

full = json.load(open(os.path.join(W,'td_maps_full.json'), encoding='utf-8'))
mrec = full['data']['maps']
namemap = {mid: (m.get('normalizedName') or '').lower() for mid, m in mrec.items()}
OFF2OUR = {'factory':'factory4_day','night-factory':'factory4_night','customs':'bigmap','reserve':'rezervbase',
 'the-lab':'laboratory','the-lab-dark':'the-lab-dark','the-labyrinth':'labyrinth',
 'streets-of-tarkov':'tarkovstreets','ground-zero':'sandbox','ground-zero-21':'sandbox_high',
 'ground-zero-tutorial':'sandbox','woods':'woods','interchange':'interchange','shoreline':'shoreline',
 'lighthouse':'lighthouse','terminal':'terminal','icebreaker':'icebreaker','laboratory':'laboratory'}

def proj_for(key, y):
    mp = maps.get(key)
    if not mp: return None
    fl = mp.get('Floors') or []
    if fl:
        for f in fl:
            lo, hi = f.get('Low'), f.get('High')
            if lo is not None and hi is not None and lo <= y < hi:
                return f, f.get('Image')
        f = min(fl, key=lambda z: abs((z.get('Low',0)+z.get('High',0))/2 - y))
        return f, f.get('Image')
    return mp, mp.get('Image')

def uv(p, mp):
    return (mp['A']*p['x']+mp['B']*p['z']+mp['C'], mp['D']*p['x']+mp['E']*p['z']+mp['F'])

out_tasks = []
kept_zones = 0
for tid, t in tasks_raw.items():
    objs, tmaps = [], set()
    tkey = OFF2OUR.get(namemap.get(t.get('map'), ''))
    if tkey and tkey in maps:
        tmaps.add(tkey)
    for o in t.get('objectives') or []:
        zs = []
        for z in o.get('zones') or []:
            key = OFF2OUR.get(namemap.get(z.get('map'), ''))
            if not key or key not in maps: continue
            pos = z.get('position') or {}
            pf = proj_for(key, pos.get('y', 0))
            if not pf: continue
            mp, img = pf
            grp = mp.get('Group')
            # 楼层条目只有 Image/Name/Low/High/Group/SvgGroup，A..F 继承整图（和 Go 的 Map.merge 一致）
            proj = dict(maps[key])
            for k2, v2 in mp.items():
                if k2 not in ('Image','Name','Low','High','Group','SvgGroup'):
                    proj[k2] = v2
            mp = proj
            outline = z.get('outline') or []
            if len(outline) < 3: continue
            poly = [[round(u,4), round(v,4)] for u,v in (uv(p, mp) for p in outline)]
            cu, cv = uv(pos, mp)
            if not (-0.08 <= cu <= 1.08 and -0.08 <= cv <= 1.08): continue
            fl = img + ('#' + grp if grp else '')
            zs.append({'map':key,'image':img,'floor':fl,'poly':poly,'c':[round(cu,4),round(cv,4)],'top':z.get('top'),'bottom':z.get('bottom')})
        kept_zones += len(zs)
        objs.append({'desc': zh.get(o.get('id')) or o.get('description') or '', 'type': o.get('type'),
                     'optional': bool(o.get('optional')), 'zones': zs})
        tmaps.update(z['map'] for z in zs)
    if not tmaps: continue
    out_tasks.append({'id':tid,'name':zh.get(tid+' name') or t.get('name',''),
                      'trader':trader_name.get(t.get('trader') or '', ''),'wiki':t.get('wikiLink') or '',
                      'level':t.get('minPlayerLevel'),'maps':sorted(tmaps),'objectives':objs})
out_tasks.sort(key=lambda x:(x['trader'], x['level'] or 0, x['name']))
p = os.path.join(D,'tasks.json')
json.dump({'updated':'2026-11-16','tasks':out_tasks}, open(p,'w',encoding='utf-8'), ensure_ascii=False, separators=(',',':'))
print('size', os.path.getsize(p), 'tasks', len(out_tasks), 'zones', kept_zones)
from collections import Counter
c = Counter(m for t in out_tasks for m in t['maps'])
print('per map', dict(c))
print('no-zone tasks', sum(1 for t in out_tasks if not any(o['zones'] for o in t['objectives'])))
