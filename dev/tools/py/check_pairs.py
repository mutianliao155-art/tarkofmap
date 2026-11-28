
import json, re, os, statistics
W = r"C:/Users/XOS/Documents/deepseek-harness/default-workspace"
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
maps = json.load(open(os.path.join(D, "maps.json"), encoding="utf-8"))
extracts = json.load(open(os.path.join(D, "extracts.json"), encoding="utf-8"))
loc = open(os.path.join(W, "eft_locator.js"), encoding="utf-8").read()
cfg = {}
for m in re.finditer(r"'([0-9a-f]{24})':\s*\{([\s\S]*?)\n    \},?", loc):
    b = m.group(2)
    def g(k):
        mm = re.search(k + r":\s*(-?[0-9.]+)", b); return float(mm.group(1)) if mm else None
    cfg[m.group(1)] = dict(ox=g("originX"), oy=g("originY"),
        sxx=g("xFromX") if g("xFromX") is not None else g("scaleX"), sxz=g("xFromZ") or 0.0,
        syx=g("yFromX") or 0.0, syz=g("yFromZ") if g("yFromZ") is not None else g("scaleZ"))
alias = {"maps/Factory.svg":"55f2d3fd4bdc2d5f408b4567","maps/Customs.svg":"56f40101d2720b2a4d8b45d6"}
for image, tid in alias.items():
    mp = next(v for v in maps.values() if v.get("Image") == image)
    c = cfg[tid]
    j = json.load(open(os.path.join(W, "eft_mapjson", tid + ".json"), encoding="utf-8"))
    ours = [e for e in extracts.get(next(k for k,v in maps.items() if v.get("Image")==image), [])] if False else None
    # find our map id
    mid = next(k for k, v in maps.items() if v.get("Image") == image)
    ours = extracts.get(mid, [])
    print("==", image, "our extracts", len(ours), "our W,H", mp["Width"], mp["Height"])
    A,B,C,Dd,E,F = (mp[k] for k in "ABCDEF")
    det = A*E - B*Dd
    def pred(u, v):
        x = (E*(u-C) - B*(v-F))/det; z = (-Dd*(u-C) + A*(v-F))/det
        return c["ox"] + c["sxx"]*x + c["sxz"]*z, c["oy"] + c["syx"]*x + c["syz"]*z
    scale = abs(c["sxx"]) or 1
    mk = {m["title"]: m for m in j["markers"] if m.get("floor_key") == "1" and m.get("title")}
    for e in ours:
        m = mk.get(e["name"])
        if not m or e.get("image") != image: continue
        sx, sy = pred(e["u"], e["v"])
        dx, dy = sx - float(m["x"]), sy - float(m["y"])
        print("  %-14s ours(%.3f,%.3f) pred(%.1f,%.1f) theirs(%.1f,%.1f) d=(%.1f,%.1f)px = (%.1f,%.1f)m" % (e["name"], e["u"], e["v"], sx, sy, float(m["x"]), float(m["y"]), dx, dy, dx/scale, dy/scale))
