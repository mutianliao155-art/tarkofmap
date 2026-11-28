import json
d = json.load(open(r'C:/Users/XOS/Desktop/自定义/塔科夫地图/tasks.json', encoding='utf-8'))
ts = d['tasks']
print('n', len(ts))
t = ts[0]
print('keys', sorted(t.keys()))
print('sample', json.dumps(t, ensure_ascii=True)[:900])
from collections import Counter
c = Counter()
for t in ts:
    c[tuple(sorted(t.keys()))] += 1
for k, v in c.items():
    print(v, k)
