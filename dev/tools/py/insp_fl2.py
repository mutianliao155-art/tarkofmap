# plan: Floors presence
import json
D=r'C:/Users/XOS/Desktop/自定义/塔科夫地图'
m=json.load(open(D+'/maps.json',encoding='utf-8'))
for k,v in m.items():
    fl=v.get('Floors') or v.get('floors')
    if fl: print(k, json.dumps(fl,ensure_ascii=False)[:220])
