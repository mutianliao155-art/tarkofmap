import json, os
D = r"C:\Users\XOS\Desktop\自定义\塔科夫地图"
W = r"C:\Users\XOS\Documents\deepseek-harness\default-workspace"
o = json.load(open(os.path.join(D, "tasks.json"), encoding="utf-8"))
td = json.load(open(os.path.join(W, "td_tasks.json"), encoding="utf-8"))["data"]["tasks"]
name_by_id = {t["id"]: t["name"] for t in o["tasks"]}
SMALL = {"of", "the", "and", "in", "on", "at", "to", "for", "a", "an", "with", "by", "part"}
ACR = {"pvp": "PvP", "pve": "PvE", "btr": "BTR", "svd": "SVD", "usec": "USEC", "bear": "BEAR", "nato": "NATO", "ak": "AK", "m4a1": "M4A1", "lmg": "LMG", "hmg": "HMG", "smg": "SMG", "dmr": "DMR"}

def pretty(tid):
    info = td.get(tid) or {}
    n = info.get("normalizedName")
    if not n:
        w = (info.get("wikiLink") or "").rstrip("/")
        n = w.split("/")[-1] if w else tid
    words = n.replace("-", " ").replace("_", " ").split()
    out = []
    for i, w in enumerate(words):
        low = w.lower()
        if low in ACR:
            out.append(ACR[low])
        elif i > 0 and low in SMALL:
            out.append(low)
        elif w.islower():
            out.append(w.capitalize())
        else:
            out.append(w)
    return " ".join(out)

cnt = edges = 0
for t in o["tasks"]:
    info = td.get(t["id"]) or {}
    pre = []
    for r in info.get("taskRequirements") or []:
        if "failed" in (r.get("status") or []):
            continue
        pid = r["task"]
        pre.append({"id": pid, "name": name_by_id.get(pid) or pretty(pid)})
    if pre:
        t["prereq"] = pre
        cnt += 1
        edges += len(pre)
o["updated"] = "2026-11-15"
data = json.dumps(o, ensure_ascii=False, separators=(",", ":"))
open(os.path.join(D, "tasks.json"), "w", encoding="utf-8").write(data)
print("tasks", len(o["tasks"]), "with_prereq", cnt, "edges", edges, "bytes", len(data))
for s in [t for t in o["tasks"] if t.get("prereq")][:3]:
    print(s["id"], [p["name"] for p in s["prereq"]])
