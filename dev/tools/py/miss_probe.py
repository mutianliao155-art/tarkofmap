import json, math
W = r"C:/Users/XOS/Documents/deepseek-harness/default-workspace"
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
maps = json.load(open(D + "/maps.json", encoding="utf-8"))
our = json.load(open(D + "/extracts.json", encoding="utf-8"))
full = json.load(open(W + "/td_maps_full.json", encoding="utf-8"))["data"]["maps"]
byname = {}
for oid, om in full.items():
    nn = om.get("normalizedName")
    if nn: byname[nn] = om
alias = {"factory4_day":"factory","factory4_night":"night-factory","bigmap":"customs","rezervbase":"reserve","laboratory":"the-lab","labyrinth":"the-labyrinth","tarkovstreets":"streets-of-tarkov","sandbox":"ground-zero","sandbox_high":"ground-zero-21","terminal":"terminal","icebreaker":"icebreaker"}
donor = {"the-lab-dark":"the-lab","infected-lab":"the-lab","infected-factory":"factory","ground-zero-tutorial":"ground-zero","laboratory_dark":"the-lab","laboratorydark":"the-lab","labyrinthlocation":"the-labyrinth","factory4_event":"factory","factory4_infected":"factory","laboratory_infected":"the-lab","laboratory_event":"the-lab","lab":"the-lab","labs":"the-lab","labirint":"the-labyrinth","labyrint":"the-labyrinth"}
def proj(mp, x, z):
    return mp["A"]*x + mp["B"]*z + mp["C"], mp["D"]*x + mp["E"]*z + mp["F"]
missing_total = 0
for mid, mp in maps.items():
    name = alias.get(mid, donor.get(mid, mid))
    om = byname.get(name)
    if om is None:
        print(mid, "NOMAP for", name); continue
    exs = om.get("extracts", [])
    have = our.get(mid, [])
    miss = []
    for e in exs:
        p = e.get("position") or {}
        if "x" not in p or "z" not in p: continue
        u, v = proj(mp, p["x"], p["z"])
        if not (-0.03 <= u <= 1.03 and -0.03 <= v <= 1.03): continue
        d = min([math.hypot(e2["u"]-u, e2["v"]-v) for e2 in have] or [9])
        if d > 0.02: miss.append((e["name"], round(u,3), round(v,3), e["faction"]))
    missing_total += len(miss)
    print(mid, "official", len(exs), "ours", len(have), "missing", json.dumps(miss, ensure_ascii=False) if miss else "[]")
print("total missing", missing_total)
