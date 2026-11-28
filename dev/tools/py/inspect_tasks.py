# -*- coding: utf-8 -*-
import json
d=json.load(open(r'C:/Users/XOS/Desktop/自定义/塔科夫地图/tasks.json',encoding='utf-8'))
print(list(d.keys()))
tasks = d.get('tasks') or d
print(type(tasks), len(tasks))
fz=[]
for x in (tasks if isinstance(tasks,list) else tasks.values()):
    for o in x.get('objectives') or []:
        if not isinstance(o,dict): continue
        for z in o.get('zones') or []:
            if isinstance(z,dict) and z.get('map')=='factory4_day':
                fz.append((x['id'], x['name'], (o.get('desc') or '')[:40], z.get('image')))
print('factory zone count', len(fz))
seen={}
for r in fz:
    seen.setdefault(r[0], [r[1], 0])
    seen[r[0]][1]+=1
for k,v in list(seen.items())[:15]: print(k, v)
print('sample', fz[:5])
