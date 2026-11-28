import json
d = json.load(open("C:/Users/XOS/Documents/deepseek-harness/default-workspace/td_maps_full.json", encoding="utf-8"))
maps = d["data"]["maps"]
print("maps", len(maps))
for mid, m in maps.items():
    nm = m.get("normalizedName")
    if nm not in ("the-lab", "the-labyrinth", "icebreaker"):
        continue
    print("==", mid, nm, "keys:", [k for k in m.keys()][:40])
    for k, v in m.items():
        if any(s in k.lower() for s in ("tile", "zoom", "height", "width", "projection", "bounds", "svg")):
            print("   ", k, json.dumps(v)[:200])
