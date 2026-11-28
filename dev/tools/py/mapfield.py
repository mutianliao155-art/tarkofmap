
import json,os
W=r"C:/Users/XOS/Documents/deepseek-harness/default-workspace"
D=r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
tasks=json.load(open(os.path.join(W,'td_tasks_new.json'),encoding='utf-8'))['data']['tasks']
zh=json.load(open(os.path.join(W,'td_tasks_zh_new.json'),encoding='utf-8'))['data']
full=json.load(open(os.path.join(W,'td_maps_full.json'),encoding='utf-8'))['data']['maps']
namemap={mid:(m.get('normalizedName') or '').lower() for mid,m in full.items()}
OFF2OUR={'factory':'factory4_day','night-factory':'factory4_night','customs':'bigmap','reserve':'rezervbase','the-lab':'laboratory','the-lab-dark':'the-lab-dark','the-labyrinth':'labyrinth','streets-of-tarkov':'tarkovstreets','ground-zero':'sandbox','ground-zero-21':'sandbox_high','ground-zero-tutorial':'sandbox','woods':'woods','interchange':'interchange','shoreline':'shoreline','lighthouse':'lighthouse','terminal':'terminal','icebreaker':'icebreaker','laboratory':'laboratory'}
our_maps=set(json.load(open(os.path.join(D,'maps.json'),encoding='utf-8')))
ours=json.load(open(os.path.join(D,'tasks.json'),encoding='utf-8'))['tasks']
ours_ids={x['id'] for x in ours}
from collections import Counter
c=Counter(); missing=Counter()
for tid,t in tasks.items():
    key=OFF2OUR.get(namemap.get(t.get('map'),''))
    if key and key in our_maps:
        c[key]+=1
        if tid not in ours_ids: missing[key]+=1
print("tasks by map field:", dict(c))
print("missing when using map field:", dict(missing), "total missing", sum(missing.values()))
# ours per map for comparison
oc=Counter()
for x in ours:
    for m in x['maps']: oc[m]+=1
print("ours per map:", dict(oc))
# check 中心区 sample names via file
smp=[ (tid, zh.get(tid+' name','')) for tid,t in tasks.items() if OFF2OUR.get(namemap.get(t.get('map'),''))=='sandbox']
open(os.path.join(W,'gz_list.txt'),'w',encoding='utf-8').write('\n'.join('%s %s %s'%(tid, n, tid in ours_ids) for tid,n in smp))
print("sandbox official count", len(smp))
