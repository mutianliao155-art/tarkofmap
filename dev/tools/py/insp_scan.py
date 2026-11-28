# plan: scan json files
import json,os,glob
for f in sorted(glob.glob(r'C:/Users/XOS/Documents/deepseek-harness/default-workspace/*.json')):
    sz=os.path.getsize(f)
    try:
        o=json.load(open(f,encoding='utf-8'))
    except Exception as e:
        print(os.path.basename(f), sz, 'ERR', e); continue
    root=list(o.keys())[:3] if isinstance(o,dict) else 'list'
    inner=None
    if isinstance(o,dict):
        for k in ('data','items'):
            if isinstance(o.get(k),dict): inner=list(o[k].keys())[:2]; break
    print(os.path.basename(f), sz, 'root',root, 'inner',inner)
