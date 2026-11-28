
import json, os
W = r'C:/Users/XOS/Documents/deepseek-harness/default-workspace'
tr = json.load(open(os.path.join(W,'td_traders.json'), encoding='utf-8'))['data']
for k, v in tr.items():
    print(k, '|', v.get('name'), '|', v.get('normalizedName'), '|', v.get('nickname'))
