
import json,os
W=r"C:/Users/XOS/Documents/deepseek-harness/default-workspace"
D=r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
zh=json.load(open(os.path.join(W,'td_tasks_zh_new.json'),encoding='utf-8'))['data']
tasks=json.load(open(os.path.join(W,'td_tasks_new.json'),encoding='utf-8'))['data']['tasks']
ours=json.load(open(os.path.join(D,'tasks.json'),encoding='utf-8'))['tasks']
ours_ids={x['id'] for x in ours}
print("zh name entries", sum(1 for k in zh if k.endswith(' name')))
for k,v in zh.items():
    if k.endswith(' name') and isinstance(v,str) and ('黑' in v or '车' in v):
        print("ZH", k, v, "in_ours=", k[:-5] in ours_ids)
print("---- wiki car")
for tid,t in tasks.items():
    w=(t.get('wikiLink') or '')
    tail=w.rsplit('/',1)[-1]
    if 'Car' in tail or 'car' in tail or 'Taxi' in tail:
        print("WIKI", tid, tail, zh.get(tid+' name'), tid in ours_ids)
