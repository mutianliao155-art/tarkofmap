# plan: items entry shape
import json
d=json.load(open(r'C:/Users/XOS/Documents/deepseek-harness/default-workspace/td_items.json',encoding='utf-8'))['data']
its=d['items']
print(type(its), len(its))
k='5909d50c86f774659e6aaebe'
print(json.dumps(its.get(k), ensure_ascii=False)[:600])
print('categories sample', list(d['itemCategories'])[:3])
ks=json.load(open(r'C:/Users/XOS/Desktop/自定义/塔科夫地图/keys.json',encoding='utf-8'))
print('keys maps', list(ks)[:5])
print(json.dumps(ks.get('bigmap',[])[:5], ensure_ascii=False))
