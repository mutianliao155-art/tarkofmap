
import json, re, statistics, os
W = r"C:/Users/XOS/Documents/deepseek-harness/default-workspace"
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
maps = json.load(open(os.path.join(D, "maps.json"), encoding="utf-8"))
extracts = json.load(open(os.path.join(D, "extracts.json"), encoding="utf-8"))
loc = open(os.path.join(W, "eft_locator.js"), encoding="utf-8").read()

cfg = {}
for m in re.finditer(r"'([0-9a-f]{24})':\s*\{([\s\S]*?)\n    \},?", loc):
    body = m.group(2)
    def g(k):
        mm = re.search(k + r":\s*(-?[0-9.]+)", body)
        return float(mm.group(1)) if mm else None
    cfg[m.group(1)] = dict(
        ox=g("originX"), oy=g("originY"),
        sxx=g("xFromX") if g("xFromX") is not None else g("scaleX"),
        sxz=g("xFromZ") if g("xFromZ") is not None else 0.0,
        syx=g("yFromX") if g("yFromX") is not None else 0.0,
        syz=g("yFromZ") if g("yFromZ") is not None else g("scaleZ"))

alias = {
 "maps/Customs.svg": "56f40101d2720b2a4d8b45d6",
 "maps/Factory.svg": "55f2d3fd4bdc2d5f408b4567",
 "maps/GroundZero.svg": "653e6760052c01c1c805532f",
 "maps/Interchange.svg": "5714dbc024597771384a510d",
 "maps/Lighthouse.svg": "5704e4dad2720bb55b8b4567",
 "maps/Reserve.svg": "5704e5fad2720bc05b8b4567",
 "maps/Shoreline.svg": "5704e554d2720bac5b8b456e",
 "maps/StreetsOfTarkov.svg": "5714dc692459777137212e12",
 "maps/Terminal.svg": "65cc8f81a9aac3e77d0cfd3e",
 "maps/Woods.svg": "5704e3c2d2720bac5b8b4567",
}
names = {v: k for k, v in alias.items()}

def world_from_uv(mp, u, v):
    A, B, C, Dd, E, F = (mp[k] for k in "ABCDEF")
    det = A * E - B * Dd
    du, dv = u - C, v - F
    x = (E * du - B * dv) / det
    z = (-Dd * du + A * dv) / det
    return x, z

def svg_from_world(c, x, z):
    return c["ox"] + c["sxx"] * x + c["sxz"] * z, c["oy"] + c["syx"] * x + c["syz"] * z

# gather our extract points per image
byimg = {}
for e in extracts:
    # extracts.json format: dict mapid -> list? or list of dicts
    pass
print("extracts type", type(extracts), (list(extracts)[:3] if isinstance(extracts, dict) else extracts[:3]))

mjson = {}
for mid in os.listdir(os.path.join(W, "eft_mapjson")):
    if mid.endswith(".json"):
        try:
            j = json.load(open(os.path.join(W, "eft_mapjson", mid), encoding="utf-8"))
        except Exception:
            continue
        mjson[j["mapId"]] = j
print("configs", len(mjson))

# compare by title for maps where markers exist
for image, tid in alias.items():
    mp = None
    for k, v in maps.items():
        if v.get("Image") == image:
            mp = v
            break
    if not mp or tid not in cfg or tid not in mjson:
        print(image, "skip"); continue
    c = cfg[tid]
    mk = [m for m in mjson[tid]["markers"] if m["marker_type"] in ("point", "area") and m.get("title")]
    # pick ground floor markers
    ground = [m for m in mk if m.get("floor_key") == "1"]
    # our extracts for this image
    ours = []
    ee = extracts if isinstance(extracts, list) else sum(extracts.values(), [])
    for e in ee:
        if isinstance(e, dict) and e.get("image") == image:
            ours.append(e)
    if not ours:
        print(image, "no extracts (fmt)", type(ee[0]) if ee else None); continue
    ournames = {e["name"]: e for e in ours}
    dists = []
    for m in ground:
        e = ournames.get(m["title"])
        if not e: continue
        x, z = world_from_uv(mp, e["u"], e["v"])
        sx, sy = svg_from_world(c, x, z)
        scale = (abs(c["sxx"]) + abs(c["syz"])) / 2 or 1
        dists.append(((sx - float(m["x"])) ** 2 + (sy - float(m["y"])) ** 2) ** 0.5 / scale)
    print(image, "matched", len(dists), "median_m", round(statistics.median(dists), 2) if dists else None, "max_m", round(max(dists), 2) if dists else None)
