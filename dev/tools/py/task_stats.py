import json, os
D = os.path.join(os.environ.get("USERPROFILE", r"C:\Users\XOS"), "Desktop", "自定义", "塔科夫地图")
W = r"C:\Users\XOS\Documents\deepseek-harness\default-workspace"
t = json.load(open(os.path.join(D, "tasks.json"), encoding="utf-8"))["tasks"]
td = json.load(open(os.path.join(W, "td_tasks.json"), encoding="utf-8"))["data"]["tasks"]
zh = json.load(open(os.path.join(W, "td_tasks_zh.json"), encoding="utf-8"))["data"]
ids = {x["id"] for x in t}
print("zh has avg task ids:", sum(1 for i in ids if i in zh), "/", len(ids))
pre = {r["task"] for x in t for r in td.get(x["id"], {}).get("taskRequirements", [])}
print("prereq ids:", len(pre), "in zh:", sum(1 for p in pre if p in zh), "in td:", sum(1 for p in pre if p in td))
miss = [p for p in pre if p not in zh][:4]
for m in miss:
    print("missing", m, td.get(m, {}).get("normalizedName"), (td.get(m, {}).get("objectives") or [{}])[0].get("maps"))
print("zh keys sample with id-like:", [k for k in zh if k[:2] in ("5a","5b","5c","5d","5e","5f","60","61","62","63","64","65","66","67")][:5])
