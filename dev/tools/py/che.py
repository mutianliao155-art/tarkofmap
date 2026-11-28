
import json,os
W=r"C:/Users/XOS/Documents/deepseek-harness/default-workspace"
D=r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
zh=json.load(open(os.path.join(W,'td_tasks_zh.json'),encoding='utf-8'))['data']
che=[(k,v) for k,v in zh.items() if isinstance(v,str) and '车' in v]
print("含车的条目数", len(che))
for k,v in che[:40]: print(k, "|", v)
print("=== task-name keys sample")
namekeys=[k for k in zh if k.endswith(' name')]
print(len(namekeys), namekeys[:5])
