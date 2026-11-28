
import json, os
W = r'C:/Users/XOS/Documents/deepseek-harness/default-workspace'
D = r'C:/Users/XOS/Desktop/自定义/塔科夫地图'
maps = json.load(open(os.path.join(D,'maps.json'), encoding='utf-8'))
lab = maps['laboratory']
print('lab Floors', json.dumps(lab['Floors'], ensure_ascii=False)[:600])
print('lab Low/High', lab.get('Low'), lab.get('High'))
zh = json.load(open(os.path.join(W,'td_tasks_zh.json'), encoding='utf-8'))['data']
tk = [k for k in zh if k.startswith('54cb5777')]
print('trader-ish keys', tk[:10])
raw = json.load(open(os.path.join(W,'td_tasks.json'), encoding='utf-8'))['data']['tasks']
traders = sorted({t['trader'] for t in raw.values()})
print('trader ids', len(traders), traders[:8])
print('any zh for them?', {tr: zh.get(tr + ' Nickname') or zh.get(tr+' nickname') or zh.get(tr+' name') for tr in traders[:6]})
