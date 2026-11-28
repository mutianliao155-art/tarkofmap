import json, os, collections
W = r'C:/Users/XOS/Documents/deepseek-harness/default-workspace'
D = r'C:/Users/XOS/Desktop/自定义/塔科夫地图'
raw = json.load(open(os.path.join(W,'td_maps_full.json'), encoding='utf-8'))['data']['maps']
ours = json.load(open(os.path.join(D,'maps.json'), encoding='utf-8'))
ex = json.load(open(os.path.join(D,'extracts.json'), encoding='utf-8'))
alias = {'factory':'factory','factory4_day':'factory','factory4_night':'night-factory','bigmap':'customs','woods':'woods','shoreline':'shoreline','interchange':'interchange','rezervbase':'reserve','laboratory':'the-lab','lighthouse':'lighthouse','tarkovstreets':'streets-of-tarkov','sandbox':'ground-zero','ground_zero_21':'ground-zero-21','terminal':'terminal','labyrinth':'the-labyrinth','icebreaker':'icebreaker'}
byshort = {}
for mid, mp in raw.items(): byshort[mp['normalizedName']] = mp
fac = collections.Counter()
for mid, mp in raw.items():
    for e in mp.get('extracts') or []: fac[e.get('faction')] += 1
print('factions', dict(fac))
def prj(m, x, z, mode):
    A,B,C,Dd,E,F = m['A'],m['B'],m['C'],m['D'],m['E'],m['F']
    if mode == 0: return (A*x+B*z+C, Dd*x+E*z+F)
    if mode == 1: return (A*z+C, Dd*x+E*z+F)
    if mode == 2: return (A*x+B*z+C, E*x+F)
    return (A*z+C, E*x+F)
tot = collections.Counter()
for key, m in ours.items():
    norm = alias.get(key)
    off = byshort.get(norm) if norm else None
    if not off: 
        print('no official for', key); continue
    items = ex.get(key) or []
    if not items: 
        print(key, 'no extracts'); continue
    for mode in range(4):
        ok = 0
        ds = []
        for it in items:
            best = 9
            for e in off.get('extracts') or []:
                p = e['position']; u,v = prj(m, p['x'], p['z'], mode)
                d = ((u-it['u'])**2+(v-it['v'])**2)**.5
                best = min(best, d)
            if best < 0.02: ok += 1
            ds.append(best)
        tot[mode] += ok
        if mode == 0 or ok == len(items): print(key, 'mode', mode, 'matched', ok, '/', len(items), 'median', round(sorted(ds)[len(ds)//2],4))
print('TOTALS', dict(tot))