# plan: inspect map data fields
import json
d=json.load(open(r'C:/Users/XOS/Documents/deepseek-harness/default-workspace/td_maps_full.json',encoding='utf-8'))['data']['maps']
print('maps',len(d))
k=list(d)[0]
print('top keys',list(d[k].keys()))
for mid,m in d.items():
    lc=m.get('lootContainers') or []
    extra=[x for x in m.keys() if x not in ('locks','lootContainers','extracts','boss','name','normalizedName','id')]
    print(mid,'locks',len(m.get('locks') or []),'lootC',len(lc),'extr',len(m.get('extracts') or []),'extra',extra)
