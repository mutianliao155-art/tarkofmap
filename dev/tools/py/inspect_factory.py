import json
d=json.load(open(r'C:\Users\XOS\Documents\deepseek-harness\default-workspace\td_maps.json',encoding='utf-8'))
g=[x for x in d if x['normalizedName']=='factory'][0]
for m in g['maps']:
    print('MAP', m.get('key'), '| fields:', [k for k in m])
    for k in ('extracts','locks','transits','lootContainers'):
        v=m.get(k)
        print('  ',k, len(v) if isinstance(v,list) else v)
    lk=m.get('locks')
    if lk: print(json.dumps(lk[:3], ensure_ascii=False)[:500])
    ex=m.get('extracts')
    if ex: print(json.dumps(ex[:2], ensure_ascii=False)[:500])