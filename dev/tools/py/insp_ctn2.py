# plan: container id -> item name
import json
d=json.load(open(r'C:/Users/XOS/Documents/deepseek-harness/default-workspace/td_items.json',encoding='utf-8'))['data']
its=d['items']
print('sample item keys', list(its)[:5])
for cid in ['5909d50c86f774659e6aaebe','578f87a3245977356274f2cb','5909d5ef86f77467974efbd8','59139c2186f77411564f8e42']:
    print(cid, json.dumps(its.get(cid), ensure_ascii=False)[:300])
