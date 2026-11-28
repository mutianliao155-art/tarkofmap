import json
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
ex = json.load(open(D + "/extracts.json", encoding="utf-8"))
out = []
out.append("factory4_day:")
for e in ex["factory4_day"]:
    out.append("   " + repr((e["name"], e.get("faction"), e.get("u"), e.get("v"), e.get("image"))))
full = json.load(open(r"C:/Users/XOS/Documents/deepseek-harness/default-workspace/td_maps_full.json", encoding="utf-8"))
m = full["data"]["maps"]["55f2d3fd4bdc2d5f408b4567"]
out.append("extract keys: " + repr(sorted(m["extracts"][0].keys())))
cnt = 0
for mid, mp in full["data"]["maps"].items():
    for e in mp.get("extracts", []):
        if e.get("switch") or e.get("switches"):
            cnt += 1
            if cnt <= 12:
                out.append("SW " + mid + " " + e["name"] + " switch=" + repr(e.get("switch")) + " switches=" + json.dumps(e.get("switches"), ensure_ascii=False)[:300] + " keys=" + repr([k for k in e if k not in ("id","name","faction","position","outline","switch","switches")]))
out.append("total switch exits " + str(cnt))
for mid, mp in full["data"]["maps"].items():
    for e in mp.get("extracts", []):
        if e.get("transferItem"):
            out.append("TI " + mid + " " + e["name"] + " " + json.dumps(e["transferItem"], ensure_ascii=False))
open(r"C:/Users/XOS/Documents/deepseek-harness/default-workspace/extract_probe.txt", "w", encoding="utf-8").write("\n".join(out))
