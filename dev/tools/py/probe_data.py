import json,os
W=r'C:/Users/XOS/Documents/deepseek-harness/default-workspace'
D=r'C:/Users/XOS/Desktop/自定义/塔科夫地图'
for f in ['td_tasks_new.json','td_tasks_zh_new.json','td_traders.json','td_maps_full.json','maps.json']:
    p=os.path.join(W,f); print(f, os.path.exists(p) and os.path.getsize(p))
mp=json.load(open(os.path.join(D,'maps.json'),encoding='utf-8'))
k='factory4_day'
print('maps has', k, k in mp)
for f in mp[k].get('Floors') or []:
    print(' ', f)
