import json, os
W = r'C:/Users/XOS/Documents/deepseek-harness/default-workspace'
it = json.load(open(os.path.join(W,'td_items.json'), encoding='utf-8'))
tr = it.get('translations')
print('translations type', type(tr).__name__, 'top', list(tr.keys())[:5] if isinstance(tr, dict) else '')
tid = '5913915886f774123603c392 Name'
if isinstance(tr, dict):
    for k, v in list(tr.items())[:3]: print('  tr', k, type(v).__name__, str(v)[:120])
    print('  has id?', tid in tr, '| sample', str(tr.get(tid))[:120])
zh = json.load(open(os.path.join(W,'td_items_zh.json'), encoding='utf-8'))
zd = zh['data']
print('zh data n', len(zd), 'has id?', tid in zd, '|', zd.get(tid))
print('zh keys sample', [k for k in list(zd)[:8]])