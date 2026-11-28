import json, os
W = r'C:/Users/XOS/Documents/deepseek-harness/default-workspace'
D = r'C:/Users/XOS/Desktop/自定义/塔科夫地图'
raw = json.load(open(os.path.join(W,'td_maps_full.json'), encoding='utf-8'))['data']['maps']
ex = json.load(open(os.path.join(D,'extracts.json'), encoding='utf-8'))
print('our keys', len(ex), 'entries', sum(len(v or []) for v in ex.values()))
for mid, mp in raw.items():
    none = [e['name'] for e in (mp.get('extracts') or []) if not e.get('faction')]
    if none: print(mp['normalizedName'], 'NONE:', none)
for k, v in ex.items():
    if v: print(k, len(v))