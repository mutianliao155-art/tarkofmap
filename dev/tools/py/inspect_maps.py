import json
d=json.load(open(r'C:\Users\XOS\Documents\deepseek-harness\default-workspace\td_maps.json',encoding='utf-8'))
for m in d: print(m.get('id'), '|', m.get('name'), '|', m.get('normalizedName'), '|', list(m)[:12])
print('---sample---')
m=d[0]
print(json.dumps(m, ensure_ascii=False)[:800])