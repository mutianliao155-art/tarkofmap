import json, io, os
root = os.path.dirname(os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__)))))
p = os.path.join(root, "extracts.json")
data = json.load(io.open(p, encoding="utf-8"))
COMMON = ["老加油站", "拖车停车场", "十字路口", "RUAF路障", "宿舍载具撤离点", "ZB-1011"]
def fake(s):
    return ("电闸" in s) or ("电站" in s)
rows = data.get("bigmap", [])
for r in rows:
    need = r.get("need")
    if isinstance(need, str):
        if fake(need): r["need"] = []
    elif isinstance(need, list):
        kept = [n for n in need if not (isinstance(n, str) and fake(n))]
        if kept: r["need"] = kept
        else: r["need"] = []
    sw = r.get("sw")
    if isinstance(sw, dict) and isinstance(sw.get("n"), str) and fake(sw["n"]):
        r.pop("sw", None)
    if r.get("name") in COMMON:
        r["verified"] = True
io.open(p, "w", encoding="utf-8", newline="\n").write(json.dumps(data, ensure_ascii=False, separators=(",", ":")))
left = [r for r in rows if "电闸" in json.dumps(r, ensure_ascii=False)]
cond = [r for r in rows if r.get("need")]
print("rows", len(rows), "left_fake", len(left), "conditional", len(cond), "verified", len([r for r in rows if r.get("verified")]))
