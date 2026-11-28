import json,os
from collections import Counter
W=r'C:/Users/XOS/Documents/deepseek-harness/default-workspace'
D=r'C:/Users/XOS/Desktop/自定义/塔科夫地图'
tasks=json.load(open(os.path.join(W,'td_tasks_new.json'),encoding='utf-8'))['data']['tasks']
full=json.load(open(os.path.join(W,'td_maps_full.json'),encoding='utf-8'))['data']['maps']
ours={x['id'] for x in json.load(open(os.path.join(D,'tasks.json'),encoding='utf-8'))['tasks']}
namemap={mid:(m.get('normalizedName') or '') for mid,m in full.items()}
OFF2OUR={'factory':'factory4_day','night-factory':'factory4_night','customs':'bigmap','reserve':'rezervbase','the-lab':'laboratory','the-lab-dark':'the-lab-dark','the-labyrinth':'labyrinth','streets-of-tarkov':'tarkovstreets','ground-zero':'sandbox','ground-zero-21':'sandbox_high','ground-zero-tutorial':'sandbox','woods':'woods','interchange':'interchange','shoreline':'shoreline','lighthouse':'lighthouse','terminal':'terminal','icebreaker':'icebreaker','laboratory':'laboratory'}
c=Counter()
for tid,t in tasks.items():
    if tid in ours: continue
    nm=namemap.get(t.get('map'),'') or '(no-map)'
    c[nm]+=1
print(json.dumps(c,indent=1))
