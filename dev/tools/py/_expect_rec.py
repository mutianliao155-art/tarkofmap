import json, urllib.request
root = r'C:/Users/XOS/Desktop/自定义/塔科夫地图'
sel = json.load(urllib.request.urlopen('http://127.0.0.1:52915/tasks-selected'))
d = json.load(open(root + '/tasks.json', encoding='utf-8'))['tasks']
names = {t['id']: t['name'] for t in d}
done = set(sel.get('done') or []); chosen = set(sel.get('ids') or [])
per = {}
locked = 0
for t in d:
    if t['id'] not in chosen or t['id'] in done: continue
    if any(p['id'] not in done for p in (t.get('prereq') or [])): locked += 1; continue
    maps = {}
    for m in (t.get('maps') or []): maps.setdefault(m, 0)
    for o in (t.get('objectives') or []):
        for z in (o.get('zones') or []):
            if z.get('map'): maps[z['map']] = maps.get(z['map'], 0) + 1
    for m, z in maps.items():
        it = per.setdefault(m, {'tasks': 0, 'zones': 0, 'names': []})
        it['tasks'] += 1; it['zones'] += z; it['names'].append(t['name'])
rows = sorted(per.items(), key=lambda kv: (-kv[1]['tasks'], -kv[1]['zones'], kv[0]))
print('selected', len(chosen), 'done', len(done), 'locked', locked)
for m, v in rows[:8]:
    print(m, v['tasks'], v['zones'], json.dumps(v['names'][:4], ensure_ascii=True))
