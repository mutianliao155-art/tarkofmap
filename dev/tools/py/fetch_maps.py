import json,urllib.request
u='https://cdn.jsdelivr.net/gh/the-hideout/tarkov-dev@main/src/data/maps.json'
b=urllib.request.urlopen(urllib.request.Request(u, headers={'User-Agent':'Mozilla/5.0'}), timeout=60).read()
open(r'C:\Users\XOS\Documents\deepseek-harness\default-workspace\\td_maps.json','wb').write(b)
d=json.loads(b)
print('maps', len(d))
m=[x for x in d if x.get('normalizedName')=='factory4_day'][0]
print('entry keys:', list(m))
ex=m.get('extracts') or []
print('extract keys:', list(ex[0]) if ex else None)
lk=m.get('locks') or []
print('locks:', len(lk), list(lk[0]) if lk else None)
if lk: print(json.dumps(lk[:2], ensure_ascii=False)[:600])