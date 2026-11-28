import json
W = r"C:/Users/XOS/Documents/deepseek-harness/default-workspace"
zh = json.load(open(W + "/td_maps_zh_full.json", encoding="utf-8"))
print("zh top keys:", list(zh.keys())[:5])
d = zh.get("data", zh)
maps = d.get("maps", d)
k = list(maps)[0]
print("zh map keys:", list(maps[k].keys()) if isinstance(maps[k], dict) else type(maps[k]))
fac = maps.get("55f2d3fd4bdc2d5f408b4567")
print("factory zh keys:", list(fac.keys())[:10] if fac else None)
if fac and "extracts" in fac:
    for e in fac["extracts"]:
        print("  zh:", json.dumps(e, ensure_ascii=False)[:200])
full = json.load(open(W + "/td_maps_full.json", encoding="utf-8"))
fm = full["data"]["maps"]["55f2d3fd4bdc2d5f408b4567"]
print("factory switches sample:", json.dumps(fm.get("switches", [])[:2], ensure_ascii=False)[:400])
print("factory switch count", len(fm.get("switches", [])))
print("extract Gate_o full:", json.dumps([e for e in fm["extracts"] if e["name"].startswith("Gate_o")], ensure_ascii=False)[:500])
