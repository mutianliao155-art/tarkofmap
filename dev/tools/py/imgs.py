import json,os
D=r'C:/Users/XOS/Desktop/自定义/塔科夫地图'
m=json.load(open(os.path.join(D,'maps.json'),encoding='utf-8'))
for k,v in m.items():
    imgs=[v.get('Image')] if v.get('Image') else []
    for f in (v.get('Floors') or []): imgs.append(f.get('Image'))
    print(k, sorted({i for i in imgs if i}))
