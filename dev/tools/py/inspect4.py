import json, os
W = r'C:/Users/XOS/Documents/deepseek-harness/default-workspace'
raw = json.load(open(os.path.join(W,'td_maps_full.json'), encoding='utf-8'))['data']['maps']
ms = {mp['normalizedName']: mp for mp in raw.values()}
for k in ('factory4_day','night-factory','ground-zero','ground-zero-21'):
    mp = ms.get(k)
    print('==', k, mp and mp['id'])
    for e in (mp.get('extracts') or []):
        p = e['position']; print('   ', e['name'], '|', e.get('faction'), '|', p['x'], p['y'], p['z'])