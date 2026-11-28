import json,io
d=json.load(io.open(r'C:/Users/XOS/Desktop/自定义/塔科夫地图/tasks.json',encoding='utf-8'))
lines=[]
for t in d['tasks']:
    if 'factory4_day' not in t['maps']: continue
    fl=set()
    for o in t['objectives']:
        for z in o['zones']:
            if z['map']=='factory4_day': fl.add(z.get('floor'))
    if len(fl)>1:
        lines.append(t['id']+' | '+t['name']+' | '+','.join(sorted(x.split('#')[-1] for x in fl)))
io.open(r'C:/Users/XOS/Documents/deepseek-harness/default-workspace/multi.txt','w',encoding='utf-8').write('\n'.join(lines))
print(len(lines))
