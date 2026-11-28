
import json, os
W = r'C:/Users/XOS/Documents/deepseek-harness/default-workspace'
raw = json.load(open(os.path.join(W,'td_maps_full.json'), encoding='utf-8'))['data']['maps']
zh = json.load(open(os.path.join(W,'td_items_zh.json'), encoding='utf-8'))['data']
items = json.load(open(os.path.join(W,'td_items.json'), encoding='utf-8'))['data']['items']
mp = [m for m in raw.values() if m['normalizedName'] == 'customs'][0]
for l in mp['locks']:
    kid = l.get('key')
    if not kid or l.get('lockType') != 'door':
        continue
    nm = zh.get(kid + ' Name')
    if nm == '未知钥匙':
        it = items.get(kid) or {}
        print(kid, '| zh:', nm, '| en:', it.get('name'), '| wiki:', it.get('wikiLink'), '| short:', it.get('shortName'), '| pos', l['position'])
