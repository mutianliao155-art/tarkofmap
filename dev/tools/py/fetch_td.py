import json, urllib.request
def get(u):
    r = urllib.request.Request(u, headers={'User-Agent':'Mozilla/5.0'})
    return urllib.request.urlopen(r, timeout=60).read()
a = get('https://json.tarkov.dev/regular/maps')
b = get('https://json.tarkov.dev/regular/maps_zh')
open(r'C:/Users/XOS/Documents/deepseek-harness/default-workspace/td_maps_raw.json','wb').write(a)
open(r'C:/Users/XOS/Documents/deepseek-harness/default-workspace/td_maps_zh_raw.json','wb').write(b)
m = json.loads(a)
e = m['factory4_day']
print('bytes', len(a), len(b))
print('map keys', sorted(e.keys()))
print('extracts sample', json.dumps(e.get('extracts', [])[:3], ensure_ascii=False)[:800])
z = json.loads(b)
print('zh keys', sorted(z.keys())[:8])
print('zh sample', json.dumps({k: z[k] for k in list(z.keys())[:3]}, ensure_ascii=False)[:500])