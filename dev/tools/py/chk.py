import json,os
D=r'C:/Users/XOS/Desktop/自定义/塔科夫地图'
d=json.load(open(os.path.join(D,'tasks.json'),encoding='utf-8'))
t=d['tasks']
print('n',len(t),'updated',d.get('updated'))
print('keys',list(t[0].keys()))
print('objectives sample',json.dumps([o for o in t[0]['objectives']][:1],ensure_ascii=False)[:200])
car=[x for x in t if x['id']=='657315e270bb0b8dba00cc48']
print('car found',len(car))
if car:
    c=car[0]; print('name',c['name'],'maps',c['maps'],'objs',json.dumps(c['objectives'],ensure_ascii=False)[:300],'prereq',c.get('prereq'))
print('no-zone',sum(1 for x in t if not any(o['zones'] for o in x['objectives'])))
print('size',os.path.getsize(os.path.join(D,'tasks.json')))
