
import json, os, re
W = r"C:/Users/XOS/Documents/deepseek-harness/default-workspace"
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
loc = open(os.path.join(W,"eft_locator.js"), encoding="utf-8").read()
for tid,label in [("5b0fc42d86f7744a585f9105","lab"),("69af492a4819ea4ba10a69c5","ice"),("6733700029c367a3d40b02af","laby")]:
    i = loc.find(tid)
    print("==", label, "found", i)
    if i < 0: continue
    seg = loc[i:i+2400]
    print(seg[:1200].replace("\n"," "))
print()
maps = json.load(open(os.path.join(D,"maps.json"), encoding="utf-8"))
for mid in ("laboratory","the_lab","the_lab_dark","labyrinth","icebreaker"):
    if mid not in maps: print(mid, "MISSING"); continue
    mp = maps[mid]
    print("==", mid, "Image", mp["Image"], "Wh", mp["Width"], mp["Height"], "Floors", len(mp.get("Floors") or []), "keys", list(mp.keys()))
    for f in (mp.get("Floors") or [])[:20]:
        print("   ", f.get("Image"), "|", f.get("Name"), "|", f.get("Low"), f.get("High"), "| group", f.get("Group"), "| svg", f.get("Svg"))
