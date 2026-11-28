import json, os
W = r'C:/Users/XOS/Documents/deepseek-harness/default-workspace'
D = r'C:/Users/XOS/Desktop/自定义/塔科夫地图'
raw = json.load(open(os.path.join(W,'td_maps_full.json'), encoding='utf-8'))['data']['maps']
ours = json.load(open(os.path.join(D,'maps.json'), encoding='utf-8'))
ex = json.load(open(os.path.join(D,'extracts.json'), encoding='utf-8'))
by = {mp['normalizedName']: mp for mp in raw.values()}
alias = {'factory4_day':'factory','factory4_night':'night-factory','bigmap':'customs','rezervbase':'reserve','laboratory':'the-lab','labyrinth':'the-labyrinth','tarkovstreets':'streets-of-tarkov','sandbox':'ground-zero','sandbox_high':'ground-zero-21','the-lab-dark':'the-lab-dark','infected-lab':'infected-lab','infected-factory':'infected-factory','ground-zero-tutorial':'ground-zero-tutorial'}
donors = {'night-factory':['factory'],'ground-zero-21':['ground-zero'],'the-lab-dark':['the-lab'],'infected-lab':['the-lab'],'infected-factory':['factory']}
def resolve(off):
    out = []
    for e in off.get('extracts') or []:
        f = e.get('faction')
        if not f and off['normalizedName'] in donors:
            p = e['position']
            for dname in donors[off['normalizedName']]:
                dm = by.get(dname) or {}
                for e2 in dm.get('extracts') or []:
                    q = e2['position']
                    if e2['name'] == e['name'] and abs(q['x']-p['x'])<0.5 and abs(q['z']-p['z'])<0.5 and e2.get('faction'):
                        f = e2['faction']; break
                if f: break
        out.append((e, f))
    return out
res = {}; miss = []
for key, items in ex.items():
    if not items: res[key] = items; continue
    m = ours.get(key)
    norm = alias.get(key, key)
    off = by.get(norm)
    if not off:
        print('NO OFFICIAL', key); res[key]=items; continue
    cands = resolve(off)
    newitems = []
    for it in items:
        best = None; bd = 9
        for e, f in cands:
            p = e['position']; A,B,C,Dd,E,F = m['A'],m['B'],m['C'],m['D'],m['E'],m['F']
            u = A*p['x']+B*p['z']+C; v = Dd*p['x']+E*p['z']+F
            d = ((u-it['u'])**2+(v-it['v'])**2)**.5
            if d < bd: bd = d; best = (e, f)
        if best and bd < 0.002 and best[1]:
            it2 = dict(it); it2['faction'] = best[1]; newitems.append(it2)
        else:
            miss.append((key, it['name'], round(bd,4), best and best[0]['name'], best and best[1]))
            newitems.append(it)
    res[key] = newitems
print('MISS', len(miss))
for x in miss[:30]: print('  ', x)
import collections
c = collections.Counter(v.get('faction') for items in res.values() for v in items)
print('counts', dict(c))
json.dump(res, open(os.path.join(D,'extracts.json.new'),'w',encoding='utf-8'), ensure_ascii=False, separators=(',',':'))
print('bytes', os.path.getsize(os.path.join(D,'extracts.json.new')))