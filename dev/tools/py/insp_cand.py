# plan: candidate ids in items db
import json
d=json.load(open(r'C:/Users/XOS/Documents/deepseek-harness/default-workspace/td_items.json',encoding='utf-8'))['data']
print('data keys',list(d))
its=d['items']
for cid in ['5d6d2bb386f774785b07a77a','5d6d2b5486f774785c2ba8ea','5d6fd45b86f774317075ed43','6582e6d7b14c3f72eb071420']:
    print(cid, cid in its, json.dumps(its.get(cid),ensure_ascii=False)[:200])
print('translations keys', list(d.get('translations') or {})[:5])
