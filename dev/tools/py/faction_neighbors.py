# -*- coding: utf-8 -*-
import json, math, io
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
fresh = json.load(open(D + "/dev/sources/td_maps_fresh.json", encoding="utf-8"))
maps = json.load(open(D + "/maps.json", encoding="utf-8"))
ours = json.load(open(D + "/extracts.json", encoding="utf-8"))
m = fresh["data"]["maps"]; byname = {v.get("normalizedName"): v for v in m.values()}
alias = {"factory4_day":"factory","factory4_night":"night-factory","bigmap":"customs","rezervbase":"reserve",
         "laboratory":"the-lab","labyrinth":"the-labyrinth","tarkovstreets":"streets-of-tarkov","sandbox":"ground-zero",
         "sandbox_high":"ground-zero-21","the-lab-dark":"the-lab-dark","infected-lab":"infected-lab",
         "infected-factory":"infected-factory","ground-zero-tutorial":"ground-zero-tutorial"}
targets = [("bigmap",), ("interchange",), ("lighthouse",), ("shoreline",), ("woods",), ("sandbox_high",), ("factory4_night",)]
out = io.StringIO(); p = lambda *a: print(*a, file=out)
for (mid,) in targets:
    mp = maps.get(mid); off = byname.get(alias.get(mid, mid))
    if not mp or not off: continue
    official = []
    for e in off.get("extracts") or []:
        q = e.get("position") or {}
        if "x" not in q or "z" not in q: continue
        u = mp["A"]*q["x"] + mp["B"]*q["z"] + mp["C"]; v = mp["D"]*q["x"] + mp["E"]*q["z"] + mp["F"]
        if -0.06 <= u <= 1.06 and -0.06 <= v <= 1.06: official.append((u, v, e))
    p("==", mid)
    for it in ours.get(mid) or []:
        # only report ours whose faction disagrees with nearest upstream
        best = min(official, key=lambda o: math.hypot(o[0]-it["u"], o[1]-it["v"]), default=None)
        if not best: continue
        fu = best[2].get("faction")
        if (it.get("faction") or "pmc") == (fu or "pmc"): continue
        p(f'  OURS {it["name"]} [{(it.get("faction") or "pmc")}] u={it["u"]} v={it["v"]}')
        for u, v, e in official:
            d = math.hypot(u-it["u"], v-it["v"])
            if d < 0.03: p(f'     up {e["name"]:35s} f={str(e.get("faction")):6s} d={d:.4f}')
        for it2 in ours.get(mid) or []:
            if it2 is it: continue
            d = math.hypot(it2["u"]-it["u"], it2["v"]-it["v"])
            if d < 0.03: p(f'     our {it2["name"]:35s} f={(it2.get("faction") or "pmc"):6s} d={d:.4f}')
open(D + "/dev/reports/faction-neighbors.txt", "w", encoding="utf-8").write(out.getvalue())
print("ok", len(out.getvalue()))
