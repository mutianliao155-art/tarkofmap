# plan: container id distribution per map
import json,collections
W=r'C:/Users/XOS/Documents/deepseek-harness/default-workspace'
raw=json.load(open(W+'/td_maps_full.json',encoding='utf-8'))['data']['maps']
by=collections.defaultdict(collections.Counter)
for mid,m in raw.items():
    for c in (m.get('lootContainers') or []):
        by[c['lootContainer']][m.get('normalizedName')]+=1
rows=sorted(by.items(), key=lambda kv:-sum(kv[1].values()))[:14]
for cid,cnt in rows:
    tot=sum(cnt.values())
    top=', '.join(f'{k}:{v}' for k,v in cnt.most_common(6))
    print(cid,tot,'maps',len(cnt),'|',top)
