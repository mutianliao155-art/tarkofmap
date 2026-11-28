# plan: inspect loot structures
import json,collections
d=json.load(open(r'C:/Users/XOS/Documents/deepseek-harness/default-workspace/td_maps_full.json',encoding='utf-8'))['data']['maps']
m=d['56f40101d2720b2a4d8b45d6']  # customs
print('LOCK', json.dumps(m['locks'][0], ensure_ascii=False))
print('LC', json.dumps(m['lootContainers'][0], ensure_ascii=False))
print('LL', json.dumps((m.get('lootLoose') or [{}])[0], ensure_ascii=False))
print('SP', json.dumps((m.get('spawns') or [{}])[0], ensure_ascii=False)[:300])
print('SW', json.dumps((m.get('switches') or [{}])[0], ensure_ascii=False)[:400])
names=collections.Counter()
for mid,mm in d.items():
    for c in (mm.get('lootContainers') or []):
        nm=(c.get('items') or [{}])
        names[ (c.get('name') or '?') ] += 1
print('containers total', sum(names.values()), 'distinct', len(names))
for k,v in names.most_common(40): print(v,k)
