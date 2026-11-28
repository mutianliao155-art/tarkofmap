
import json, re, os, glob
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
maps = json.load(open(os.path.join(D, "maps.json"), encoding="utf-8"))
seen = {}
for mid, mp in maps.items():
    fl = mp.get("Floors") or []
    img = mp.get("Image")
    grp = [(f.get("Name"), f.get("Image"), f.get("Group"), f.get("Low"), f.get("High")) for f in fl]
    if grp:
        print(mid, img, "floors:")
        for g in grp: print("   ", g)
    if img and img.endswith(".svg") and img not in seen:
        seen[img] = 1
        t = open(os.path.join(D, img), encoding="utf-8").read()
        ids = re.findall(r'<g[^>]*\bid="([^"]+)"[^>]*>', t)
        tops = re.findall(r'<g[^>]*\bid="([^"]+)"[^>]*(?:display:[^;\"]*)?[^>]*>', t[:4000])
        print("SVG", img, "groups(first 12)", ids[:12])
