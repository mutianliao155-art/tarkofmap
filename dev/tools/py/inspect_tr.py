
import json, os
W = r'C:/Users/XOS/Documents/deepseek-harness/default-workspace'
trzh = json.load(open(os.path.join(W,'td_traders_zh.json'), encoding='utf-8'))['data']
print('trzh keys sample', [k for k in trzh][:12])
tr = json.load(open(os.path.join(W,'td_traders.json'), encoding='utf-8'))
print('traders top', list(tr.keys())[:5])
d = tr.get('data', tr)
print('traders data keys', list(d.keys())[:5] if isinstance(d, dict) else type(d))
if isinstance(d, dict) and 'traders' in d:
    tt = d['traders']
    k = list(tt)[:2]
    for kk in k: print('trader', kk, json.dumps(tt[kk], ensure_ascii=False)[:300])
