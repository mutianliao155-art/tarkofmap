# 从离线的 tarkov.dev 数据给 tasks.json 补前置任务（prereq），只改 prereq 字段。
import json, shutil, sys
ROOT = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
tasks_path = ROOT + "/tasks.json"
src_path = ROOT + "/dev/sources/td_tasks.json"

data = json.load(open(tasks_path, encoding="utf-8"))
src = json.load(open(src_path, encoding="utf-8"))["data"]["tasks"]

by_id = {t["id"]: t["name"] for t in data["tasks"]}
filled = 0
for t in data["tasks"]:
    s = src.get(t["id"]) or {}
    pre = []
    for r in s.get("taskRequirements") or []:
        if "failed" in (r.get("status") or []):
            continue
        rid = r.get("task")
        if not rid:
            continue
        name = by_id.get(rid)
        if not name:
            name = (src.get(rid) or {}).get("name") or rid
            if name == rid:
                name = rid
        pre.append({"id": rid, "name": name})
    if pre:
        t["prereq"] = pre
        filled += 1

shutil.copy2(tasks_path, tasks_path + ".bak")
json.dump(data, open(tasks_path, "w", encoding="utf-8"), ensure_ascii=False, separators=(",", ":"))
print("tasks", len(data["tasks"]), "with prereq", filled)
sample = next(t for t in data["tasks"] if t.get("prereq") and t["name"] != t["id"])
print("sample:", sample["name"], "<= ", [p["name"] for p in sample["prereq"]][:3])
