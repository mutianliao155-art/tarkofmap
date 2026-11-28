
import json, os
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
maps = json.load(open(os.path.join(D, "maps.json"), encoding="utf-8"))
for mid in ("laboratory", "icebreaker"):
    mp = maps[mid]
    print("==", mid, "top", mp["Image"], mp["Width"], mp["Height"], [mp[k] for k in "ABCDEF"])
    for f in mp.get("Floors") or []:
        print("  ", f["Image"], f.get("Name"), "Wh", f["Width"], f["Height"], "ABCDEF", [round(f[k],6) for k in "ABCDEF"], "group", f.get("Group"))
