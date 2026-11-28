
import json, os, collections
W = r'C:/Users/XOS/Documents/deepseek-harness/default-workspace'
D = r'C:/Users/XOS/Desktop/自定义/塔科夫地图'
raw = json.load(open(os.path.join(W,'td_maps_full.json'), encoding='utf-8'))['data']['maps']
zh = json.load(open(os.path.join(W,'td_items_zh.json'), encoding='utf-8'))['data']
items = json.load(open(os.path.join(W,'td_items.json'), encoding='utf-8'))['data']['items']
ours = json.load(open(os.path.join(D,'maps.json'), encoding='utf-8'))
by = {mp['normalizedName']: mp for mp in raw.values()}
alias = {'factory4_day':'factory','factory4_night':'night-factory','bigmap':'customs','rezervbase':'reserve',
 'laboratory':'the-lab','labyrinth':'the-labyrinth','tarkovstreets':'streets-of-tarkov',
 'sandbox':'ground-zero','sandbox_high':'ground-zero-21'}
donor = {'the-lab-dark':'the-lab','infected-lab':'the-lab','infected-factory':'factory',
 'ground-zero-tutorial':'ground-zero','the-labyrinth':'the-labyrinth'}
def keyname(kid):
    nm = zh.get(kid + ' Name')
    if nm:
        return nm
    it = items.get(kid) or {}
    n = it.get('name','')
    if n.endswith(' Name'):
        n = it.get('wikiLink','').rsplit('/',1)[-1].replace('_',' ')
    return n or kid
def locks_for(norm):
    mp = by.get(norm)
    keys = []
    if mp:
        for l in mp.get('locks') or []:
            if l.get('lockType') == 'door' and l.get('key'):
                keys.append(l['key'])
    if not keys and norm in donor:
        keys = locks_for(donor[norm])
    return keys
out = {}
for key in ours:
    norm = alias.get(key, key)
    c = collections.Counter(keyname(k) for k in locks_for(norm))
    if c:
        out[key] = [n if v == 1 else n + '（' + str(v) + ' 处）' for n, v in c.most_common()]
json.dump(out, open(os.path.join(D,'keys.json'),'w',encoding='utf-8'), ensure_ascii=False, indent=2)
print('maps', len(out), 'entries', sum(len(v) for v in out.values()))
print('the-lab-dark', out.get('the-lab-dark'))
print('all ids', sorted(out))
print('sizes', {k: len(v) for k, v in out.items()})
