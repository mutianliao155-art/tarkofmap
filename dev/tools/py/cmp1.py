
import json,os
W=r"C:\Users\XOS\Documents\deepseek-harness\default-workspace"
D=r"C:\Users\XOS\Desktop\自定义\塔科夫地图"
ours=json.load(open(os.path.join(D,"tasks.json"),encoding="utf-8"))["tasks"]
ours_ids={x["id"] for x in ours}
raw=json.load(open(os.path.join(W,"td_tasks.json"),encoding="utf-8"))
data=raw.get("data") or raw
tasks=data["tasks"]
print("official tasks", len(tasks), "ours", len(ours))
print("keys", list(tasks[0].keys())[:30])
# names containing car
for t in tasks:
    n=t.get("name") or ""
    if "Car" in n or "car" in n:
        print("CAR:", t["id"], n, t.get("trader",{}).get("name") if isinstance(t.get("trader"),dict) else t.get("trader"))
