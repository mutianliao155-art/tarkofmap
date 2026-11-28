import json
m = json.load(open(r'C:/Users/XOS/Documents/deepseek-harness/default-workspace/td_maps_full.json', encoding='utf-8'))
maps = m['data']['maps']
print('maps', len(maps))
first = next(iter(maps.values()))
print('map keys', sorted(first.keys()))
print('sample extracts', json.dumps(first.get('extracts', [])[:2], ensure_ascii=False)[:600])
for mid, mp in list(maps.items())[:6]:
    print(mid, '|', mp.get('name'), '|', len(mp.get('extracts') or []))
zh = json.load(open(r'C:/Users/XOS/Documents/deepseek-harness/default-workspace/td_maps_zh_full.json', encoding='utf-8'))
print('zh type', type(zh).__name__, 'keys', list(zh.keys())[:5] if isinstance(zh, dict) else len(zh))
print('zh sample', json.dumps(zh, ensure_ascii=False)[:400])