import json, os
W = r'C:/Users/XOS/Documents/deepseek-harness/default-workspace'
it = json.load(open(os.path.join(W,'td_items.json'), encoding='utf-8'))
print('top keys', list(it.keys())[:5])
d = it['data'] if 'data' in it else it
print('data keys', list(d.keys())[:6] if isinstance(d, dict) else type(d))
items = d['items'] if isinstance(d, dict) and 'items' in d else d
print('type', type(items).__name__, 'n', len(items))
sample = items['5913915886f774123603c392'] if isinstance(items, dict) else None
print('sample keys', list(sample.keys())[:40] if sample else None)
print('sample', json.dumps({k: sample[k] for k in ('id','name','shortName','types','category','wikiLink') if k in sample}, ensure_ascii=False)[:300] if sample else '')
zh = json.load(open(os.path.join(W,'td_items_zh.json'), encoding='utf-8'))
print('zh top', list(zh.keys())[:4], 'zh sample', list(zh.get('data') or {})[:4] if isinstance(zh.get('data'), dict) else '')