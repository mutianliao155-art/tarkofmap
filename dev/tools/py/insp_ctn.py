# plan: container names
import json,collections
d=json.load(open(r'C:/Users/XOS/Documents/deepseek-harness/default-workspace/td_maps_full.json',encoding='utf-8'))['data']['maps']
zh=json.load(open(r'C:/Users/XOS/Documents/deepseek-harness/default-workspace/td_items_zh.json',encoding='utf-8'))['data']
def nm(i): return zh.get(i+' Name') or i
cnt=collections.Counter()
for mid,mm in d.items():
    for c in (mm.get('lootContainers') or []):
        cnt[c['lootContainer']]+=1
print(len(cnt),'kinds')
for i,v in cnt.most_common(45): print(v,nm(i)[:36])
print('---cache-like---')
for i in cnt:
    n=nm(i)
    if any(w in n for w in ('藏匿','密藏','缓存','彩蛋','Cache','Stash')): print(cnt[i],i,n)
