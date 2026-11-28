import json, os
D = r"C:\Users\XOS\Desktop\自定义\塔科夫地图"
d = json.load(open(os.path.join(D, "maps.json"), encoding="utf-8"))
for k in ("laboratory", "the-lab"):
    v = d.get(k) or {}
    print("==", k, v.get("Title"), "top:", v.get("Image"), v.get("Name"))
    for f in v.get("Floors") or []:
        print("  ", f.get("Image"), "|", f.get("Name"), "|", f.get("Low"), f.get("High"))
