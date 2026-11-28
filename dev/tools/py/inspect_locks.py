import json, os
W = r'C:/Users/XOS/Documents/deepseek-harness/default-workspace'
raw = json.load(open(os.path.join(W,'td_maps_full.json'), encoding='utf-8'))['data']['maps']
ms = {mp['normalizedName']: mp for mp in raw.values()}
mp = ms['customs']
print('accessKeys', json.dumps(mp.get('accessKeys'), ensure_ascii=False)[:400])
print('locks', len(mp.get('locks') or []))
for l in (mp.get('locks') or [])[:6]:
    print(json.dumps(l, ensure_ascii=False)[:500])