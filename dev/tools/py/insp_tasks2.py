
import json,os
D=r"C:\Users\XOS\Desktop\自定义\塔科夫地图"
t=json.load(open(os.path.join(D,"tasks.json"),encoding="utf-8"))["tasks"]
from collections import Counter
print("per map:", dict(Counter(x.get("map") for x in t)))
sb=[x for x in t if x.get("map") in ("sandbox","sandbox_high")]
for x in sb: print(x.get("id"), x.get("name"), "| prereq", len(x.get("prereq") or []))
print("---- example task keys", list(t[0].keys()))
