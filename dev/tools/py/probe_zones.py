import json,io
p=r'C:/Users/XOS/Desktop/自定义/塔科夫地图/tasks.json'
d=json.load(io.open(p,encoding='utf-8'))
tasks = d['tasks'] if isinstance(d,dict) else d
for t in tasks:
    if '幽闭' in t.get('name',''):
        print(t['id'], t['name'])
        for o in t.get('objectives',[]):
            print('  obj:', o.get('desc','')[:40], 'zones:', len(o.get('zones',[])))
            for z in o.get('zones',[]):
                print('    ', z.get('map'), z.get('image'), z.get('c'), (z.get('bbox') or z.get('bounds')))
