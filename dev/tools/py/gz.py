
import json,os
W=r"C:/Users/XOS/Documents/deepseek-harness/default-workspace"
D=r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
maps=json.load(open(os.path.join(D,'maps.json'),encoding='utf-8'))
tasks_raw=json.load(open(os.path.join(W,'td_tasks.json'),encoding='utf-8'))['data']['tasks']
zh=json.load(open(os.path.join(W,'td_tasks_zh.json'),encoding='utf-8'))['data']
print("zh entries", len(zh), "sample keys", list(zh)[:6])
hits=[(k,v) for k,v in zh.items() if isinstance(v,str) and ('黑车' in v)]
print("blackcar hits:", hits[:10])
ours=json.load(open(os.path.join(D,'tasks.json'),encoding='utf-8'))['tasks']
ours_ids={x['id'] for x in ours}
full=json.load(open(os.path.join(W,'td_maps_full.json'),encoding='utf-8'))['data']['maps']
namemap={mid:(m.get('normalizedName') or '').lower() for mid,m in full.items()}
OFF2OUR={'factory':'factory4_day','night-factory':'factory4_night','customs':'bigmap','reserve':'rezervbase','the-lab':'laboratory','the-lab-dark':'the-lab-dark','the-labyrinth':'labyrinth','streets-of-tarkov':'tarkovstreets','ground-zero':'sandbox','ground-zero-21':'sandbox_high','ground-zero-tutorial':'sandbox','woods':'woods','interchange':'interchange','shoreline':'shoreline','lighthouse':'lighthouse','terminal':'terminal','icebreaker':'icebreaker','laboratory':'laboratory'}
gz=[]
for tid,t in tasks_raw.items():
    has_gz=False
    for o in t.get('objectives') or []:
        for z in o.get('zones') or []:
            if OFF2OUR.get(namemap.get(z.get('map'),'')) in ('sandbox','sandbox_high'):
                has_gz=True
    if has_gz:
        gz.append((tid, zh.get(tid+' name') or t.get('name'), tid in ours_ids))
print("ground-zero tasks official:", len(gz), "ours:", sum(1 for g in gz if g[2]))
for tid,name,mine in gz:
    print(("OK " if mine else "MISS "), tid, name)
