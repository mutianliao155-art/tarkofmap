import json,io
d=json.load(io.open(r'C:/Users/XOS/Desktop/自定义/塔科夫地图/tasks.json',encoding='utf-8'))
tasks=d['tasks']
for t in tasks:
    if t['id']=='669fa3979b0ce3feae01a130':
        for o in t['objectives']:
            for z in o['zones']:
                print(z['map'], z.get('floor'), z['c'])
from collections import Counter
c=Counter(z.get('floor','MISSING') for t in tasks for o in t['objectives'] for z in o['zones'])
print(c.most_common(8))
