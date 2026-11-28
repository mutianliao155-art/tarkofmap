# plan: coverage of container ids in items db
import json,collections
W=r'C:/Users/XOS/Documents/deepseek-harness/default-workspace'
maps=json.load(open(W+'/td_maps_full.json',encoding='utf-8'))['data']['maps']
cnt=collections.Counter()
for m in maps.values():
    for c in (m.get('lootContainers') or []): cnt[c['lootContainer']]+=1
its=json.load(open(W+'/td_items.json',encoding='utf-8'))['data']['items']
known=[c for c in cnt if c in its]
print('container ids',len(cnt),'in items',len(known))
for c in known[:12]:
    print(c,cnt[c],json.dumps(its[c].get('name'),ensure_ascii=False)[:60])
print('---missing top---')
for c,n in cnt.most_common(30):
    if c not in its: print(c,n)
