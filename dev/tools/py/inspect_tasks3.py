
import json, os
W = r'C:/Users/XOS/Documents/deepseek-harness/default-workspace'
D = r'C:/Users/XOS/Desktop/自定义/塔科夫地图'
t = json.load(open(os.path.join(W,'td_tasks.json'), encoding='utf-8'))['data']['tasks']
zh = json.load(open(os.path.join(W,'td_tasks_zh.json'), encoding='utf-8'))['data']
tid, task = next(iter(t.items()))
print('task id', tid, '| name key:', zh.get(tid + ' name'), '| name(lower):', zh.get(tid + ' Name'))
oid = task['objectives'][0]['id']
print('obj', oid, '->', repr(zh.get(oid)))
print('trader', task['trader'], '->', repr(zh.get(task['trader'] + ' nickname')), repr(zh.get(task['trader'] + ' name')))
maps = json.load(open(os.path.join(D,'maps.json'), encoding='utf-8'))
for key in ('icebreaker','laboratory'):
    mp = maps.get(key)
    if mp: print(key, sorted(mp.keys()))
