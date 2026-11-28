import json, collections, os
D = r'C:/Users/XOS/Desktop/自定义/塔科夫地图'
ex = json.load(open(os.path.join(D,'extracts.json.new'), encoding='utf-8'))
for k, items in ex.items():
    if not items: continue
    c = collections.Counter(i.get('faction') for i in items)
    sh = [i['name'] for i in items if i.get('faction')=='shared']
    sc = [i['name'] for i in items if i.get('faction')=='scav']
    print(k, dict(c), '| scav:', sc[:6], '| shared:', sh[:6])