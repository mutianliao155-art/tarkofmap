
import json, os, collections, re
D = r'C:/Users/XOS/Desktop/自定义/塔科夫地图/keys.json'
d = json.load(open(D, encoding='utf-8'))
print('sentinel gone:', all('测试哨兵' not in v for v in d.values()))
print('ids', len(d), 'entries', sum(len(v) for v in d.values()))
names = set()
for v in d.values():
    for x in v:
        names.add(re.sub(r'（\d+ 处）$', '', x))
print('distinct keys', len(names))
for k in ('bigmap','tarkovstreets','rezervbase','shoreline','laboratory','icebreaker','terminal','labyrinth','woods','sandbox','interchange','lighthouse'):
    print(k, len(d.get(k, [])), d.get(k, [])[:3])
