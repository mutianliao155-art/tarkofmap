# plan: zh key format
import json
zh=json.load(open(r'C:/Users/XOS/Documents/deepseek-harness/default-workspace/td_items_zh.json',encoding='utf-8'))['data']
ks=[k for k in zh if '5909d50c' in k or '578f87a3' in k]
print('hits',ks[:5])
print('total keys',len(zh))
print([ (k,zh[k]) for k in list(zh)[:3] ])
