
import json, os
W = r'C:/Users/XOS/Documents/deepseek-harness/default-workspace'
D = r'C:/Users/XOS/Desktop/自定义/塔科夫地图'
t = json.load(open(os.path.join(W,'td_tasks.json'), encoding='utf-8'))['data']['tasks']
zh = json.load(open(os.path.join(W,'td_tasks_zh.json'), encoding='utf-8'))['data']
task = t[0]
tid = task['id']
print('task name key', tid + ' name', '->', zh.get(tid + ' name'))
oid = task['objectives'][0]['id']
print('obj key', oid, '->', zh.get(oid), '| alt', zh.get(oid + ' description'))
print('trader', task['trader'], '->', zh.get(task['trader'] + ' nickname'), zh.get(task['trader'] + ' name'))
maps = json.load(open(os.path.join(D,'maps.json'), encoding='utf-8'))
mp = maps.get('icebreaker') or maps.get('laboratory')
print('map keys', sorted(mp.keys()))
print(json.dumps({k:v for k,v in mp.items() if k not in ('A','B','C','D','E','F')}, ensure_ascii=False)[:600])
