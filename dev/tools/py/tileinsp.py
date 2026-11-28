import json,os
W=r'C:/Users/XOS/Documents/deepseek-harness/default-workspace'
d=json.load(open(os.path.join(W,'td_maps_full.json'),encoding='utf-8'))['data']['maps']
k0=list(d)[0]
print('record keys:', list(d[k0].keys()))
for mid,m in d.items():
    n=(m.get('normalizedName') or '').lower()
    if n in ('the-lab','laboratory','icebreaker'):
        print('---',n, json.dumps({k:v for k,v in m.items() if k not in ('lootContainers','lootLoose','locks','spawns','switches','extracts','hazards','transits','quests')},ensure_ascii=False)[:700])
