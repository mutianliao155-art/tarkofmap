import json,collections
d=json.load(open(r'C:/Users/XOS/Desktop/自定义/塔科夫地图/tasks.json',encoding='utf-8'))
print(type(d), len(d))
t=d[0] if isinstance(d,list) else d
print(list(t.keys())[:40])
s=json.dumps(t,ensure_ascii=False)[:800]
print(s)