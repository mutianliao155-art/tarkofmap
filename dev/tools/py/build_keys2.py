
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
 'sandbox':'ground-zero','sandbox_high':'ground-zero-21','factory':'factory','the-lab':'the-lab',
 'the-lab-dark':'the-lab-dark','infected-lab':'infected-lab','infected-factory':'infected-factory',
 'ground-zero-tutorial':'ground-zero-tutorial','terminal':'terminal','icebreaker':'icebreaker',
 'laboratory_dark':'the-lab-dark','laboratorydark':'the-lab-dark','factory4_event':'factory',
 'factory4_infected':'infected-factory','laboratory_infected':'infected-lab','laboratory_event':'the-lab',
 'lab':'the-lab','labs':'the-lab','labirint':'the-labyrinth','labyrint':'the-labyrinth',
 'ground_zero':'ground-zero','ground_zero_21':'ground-zero-21'}
def keyname(kid):
    nm = zh.get(kid + ' Name')
    if nm:
        return nm
    it = items.get(kid) or {}
    n = it.get('name','')
    if n.endswith(' Name'):
        n = it.get('wikiLink','').rsplit('/',1)[-1].replace('_',' ')
    return n or kid
out = {}
for key in ours:
    norm = alias.get(key, key)
    mp = by.get(norm)
    c = collections.Counter()
    if mp:
        for l in mp.get('locks') or []:
            if l.get('lockType') != 'door':
                continue
            kid = l.get('key')
            if kid:
                c[keyname(kid)] += 1
    out[key] = [n if k == 1 else n + '（' + str(k) + ' 处）' for n, k in c.most_common()]
json.dump(out, open(os.path.join(D,'keys.json'),'w',encoding='utf-8'), ensure_ascii=False, indent=2)
print('maps', len(out), 'with keys', sum(1 for v in out.values() if v), 'total entries', sum(len(v) for v in out.values()))
print('factory4_day', out['factory4_day'])
print('bigmap sample', [x for x in out['bigmap'] if '314' in x or '218' in x or '加油站' in x][:6])
print('empty', [k for k,v in out.items() if not v])
