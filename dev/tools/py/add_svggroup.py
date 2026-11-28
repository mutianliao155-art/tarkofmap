
import json, os
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
p = os.path.join(D, "maps.json")
maps = json.load(open(p, encoding="utf-8"))
m = {"Basement": "basement", "Ground_Floor": "main", "Second_Floor": "level2", "Third_Floor": "level3"}
n = 0
for mid in ("factory4_day", "factory4_night"):
    for f in maps[mid].get("Floors") or []:
        g = m.get(f.get("Group"))
        if g:
            f["SvgGroup"] = g; n += 1
json.dump(maps, open(p, "w", encoding="utf-8"), ensure_ascii=False, indent=2)
print("updated floors:", n)
