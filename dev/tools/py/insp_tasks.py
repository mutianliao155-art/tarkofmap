
import json,os
D=r"C:\Users\XOS\Desktop\自定义\塔科夫地图"
t=json.load(open(os.path.join(D,"tasks.json"),encoding="utf-8"))
print(type(t), len(t))
if isinstance(t,dict):
    ks=list(t.keys())[:5]; print("keys",ks)
    first=t[ks[0]]
    print("first type",type(first))
    if isinstance(first,list):
        print(json.dumps(first[0],ensure_ascii=False)[:400])
    counts={k:(len(v) if isinstance(v,list) else v) for k,v in t.items()}
    print(json.dumps(counts,ensure_ascii=False))
    s=json.dumps(t,ensure_ascii=False)
    print("has 黑车:", "黑车" in s)
