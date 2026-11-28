import json, math, os
W = r'C:/Users/XOS/Documents/deepseek-harness/default-workspace'
raw = json.load(open(os.path.join(W,'td_maps_full.json'), encoding='utf-8'))
zh = json.load(open(os.path.join(W,'td_maps_zh_full.json'), encoding='utf-8'))['data']
ours = json.load(open(r'C:/Users/XOS/Desktop/自定义/塔科夫地图/maps.json', encoding='utf-8'))
ex = json.load(open(r'C:/Users/XOS/Desktop/自定义/塔科夫地图/extracts.json', encoding='utf-8'))
maps = raw['data']['maps']
for mid, mp in maps.items():
    print(mid[:8], '|', repr(mp.get('normalizedName'))[:40], '|', repr(zh.get(mp.get('name')))[:20])