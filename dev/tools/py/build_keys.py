
import json, os, collections
W = r'C:/Users/XOS/Documents/deepseek-harness/default-workspace'
D = r'C:/Users/XOS/Desktop/自定义/塔科夫地图'
raw = json.load(open(os.path.join(W,'td_maps_full.json'), encoding='utf-8'))['data']['maps']
zh = json.load(open(os.path.join(W,'td_items_zh.json'), encoding='utf-8'))['data']
items = json.load(open(os.path.join(W,'td_items.json'), encoding='utf-8'))['data']['items']
ours = json.load(open(os.path.join(D,'maps.json'), encoding='utf-8'))
by = {mp['normalizedName']: mp for mp in raw.values()}
alias = {'factory4_day':'factory','factory4_night':'night-factory','bigmap':'customs','rezervbase':'reserve','laboratory':'the-lab','labyrinth':'the-labyrinth','tarkovstreets':'streets-of-tarkov','sandbox':'ground-zero','sandbox_high':'ground-zero-21'}
def keyname(kid):
    nm = zh.get(kid + ' Name')
    if nm:
        return nm
    it = items.get(kid) or {}
    n = it.get('name','')
    if n.endswith(' Name'):
        n = it.get('wikiLink','').rsplit('/',1)[-1].replace('_',' ')
    return n or kid
types = collections.Counter()
out = {}
unresolved = 0
for key, m in ours.items():
    norm = alias.get(key, key)
    mp = by.get(norm)
    if not mp:
        continue
    c = collections.Counter()
    for l in mp.get('locks') or []:
        types[l.get('lockType')] += 1
        kid = l.get('key')
        if not kid:
            unresolved += 1
            continue
        c[keyname(kid)] += 1
    if c:
        out[key] = [n if k == 1 else n + '(' + str(k) + ')' for n, k in c.most_common()]
print('types', dict(types))
print('unresolved', unresolved)
for k, v in out.items():
    print(k, len(v), v[:6])
json.dump(out, open(os.path.join(W,'keys_authoritative.json'),'w',encoding='utf-8'), ensure_ascii=False, indent=2)
