import json,random
d=json.load(open(r'C:/Users/XOS/Desktop/自定义/塔科夫地图/tasks.json',encoding='utf-8'))
names=[t['name'] for t in d['tasks']]
pick=[n for n in names if 4<=len(n)<=12]
random.seed(7)
sel=random.sample(pick,12)
open(r'C:/Users/XOS/Desktop/自定义/塔科夫地图/dev/reports/task-names-sample.txt','w',encoding='utf-8').write("\n".join(sel))
print(len(names),len(pick),len(sel))