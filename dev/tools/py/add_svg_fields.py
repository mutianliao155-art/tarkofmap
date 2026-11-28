
import json, os
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
p = os.path.join(D, "maps.json")
maps = json.load(open(p, encoding="utf-8"))
lab = maps["laboratory"]
lab["Svg"] = "maps/Lab-First.svg"
byimg = {"maps/floor-17.png": "maps/Lab-Underground.svg", "maps/floor-18.png": "maps/Lab-First.svg", "maps/floor-16.png": "maps/Lab-Second.svg"}
for f in lab["Floors"]:
    f["Svg"] = byimg[f["Image"]]
maps["labyrinth"]["Svg"] = "maps/Labyrinth.svg"
json.dump(maps, open(p, "w", encoding="utf-8"), ensure_ascii=False, indent=1)
for mid in ("laboratory", "labyrinth"):
    mp = maps[mid]
    print(mid, "Svg", mp.get("Svg"))
    for f in mp.get("Floors") or []:
        print("   ", f["Image"], "->", f.get("Svg"))
