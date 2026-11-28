import json
from collections import Counter
d = json.load(open(r'C:/Users/XOS/Desktop/自定义/塔科夫地图/tasks.json', encoding='utf-8'))['tasks']
nm = Counter(); zm = Counter(); noMap = 0; zoneMaps=Counter()
for t in d:
    ms = set(t.get('maps') or [])
    zs = set()
    for o in t.get('objectives') or []:
        for z in o.get('zones') or []:
            if z.get('map'): zs.add(z['map']); zoneMaps[z['map']] += 1
    if not ms and not zs: noMap += 1
    for m in ms: nm[m] += 1
    for m in zs: zm[m] += 1
print('tasks', len(d), 'no map info', noMap)
print('by task.maps', json.dumps(nm.most_common(), ensure_ascii=True))
print('by zone maps', json.dumps(zm.most_common(), ensure_ascii=True))
print('zone occurrences', json.dumps(zoneMaps.most_common(), ensure_ascii=True))
# terms of maps field types
types = Counter(type(t.get('maps')).__name__ for t in d)
print('maps types', types)
