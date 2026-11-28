# plan: floors casing
import json
D=r'C:/Users/XOS/Desktop/自定义/塔科夫地图'
m=json.load(open(D+'/maps.json',encoding='utf-8'))
c=m['bigmap']
print('map keys',list(c.keys()))
print('floors',json.dumps(c.get('Floors') or c.get('floors'), ensure_ascii=False)[:500])
d=json.load(open(r'C:/Users/XOS/Documents/deepseek-harness/default-workspace/doors.json',encoding='utf-8'))
l=json.load(open(r'C:/Users/XOS/Documents/deepseek-harness/default-workspace/loot.json',encoding='utf-8'))
print('door sample',json.dumps(d['bigmap'][:2],ensure_ascii=False))
print('f values doors',set(x['f'] for x in d['bigmap']))
print('f values loot',set(x['f'] for x in l['bigmap']))
