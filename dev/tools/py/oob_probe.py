# -*- coding: utf-8 -*-
import json
W = r"C:/Users/XOS/Documents/deepseek-harness/default-workspace"
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
maps = json.load(open(D + "/maps.json", encoding="utf-8"))
full = json.load(open(W + "/td_maps_full.json", encoding="utf-8"))["data"]["maps"]
byname = {}
for oid, om in full.items():
    nn = om.get("normalizedName")
    if nn: byname[nn] = om
alias = {"factory4_day":"factory","factory4_night":"night-factory","bigmap":"customs","rezervbase":"reserve","laboratory":"the-lab","labyrinth":"the-labyrinth","tarkovstreets":"streets-of-tarkov","sandbox":"ground-zero","sandbox_high":"ground-zero-21","terminal":"terminal","icebreaker":"icebreaker"}
donor = {"the-lab-dark":"the-lab","infected-lab":"the-lab","infected-factory":"factory","ground-zero-tutorial":"ground-zero"}
for mid, mp in maps.items():
    name = alias.get(mid, donor.get(mid, mid))
    om = byname.get(name)
    if not om: continue
    rows = []
    for e in om.get("extracts", []):
        p = e.get("position") or {}
        if "x" not in p: continue
        u = mp["A"]*p["x"] + mp["B"]*p["z"] + mp["C"]
        v = mp["D"]*p["x"] + mp["E"]*p["z"] + mp["F"]
        if not (-0.06 <= u <= 1.06 and -0.06 <= v <= 1.06) or u < 0 or u > 1 or v < 0 or v > 1:
            rows.append((e["name"], round(u,4), round(v,4), e.get("faction")))
    if rows: print(mid, json.dumps(rows, ensure_ascii=True))
