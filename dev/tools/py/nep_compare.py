# -*- coding: utf-8 -*-
import json, math, collections, io
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
n = json.load(open(D + "/dev/sources/nep_maps_dump.json", encoding="utf-8"))
out = io.StringIO(); p = lambda *a: print(*a, file=out)
p("meta", {k: n.get(k) for k in ("fetchedAt","source","version","gameMode","lang")})
keys = collections.Counter(); ti = 0; sw = 0
for mp in n["maps"]:
    for e in mp["detail"].get("extracts") or []:
        keys.update(e.keys()); ti += bool(e.get("transferItem")); sw += bool(e.get("switches"))
p("fields", dict(keys)); p("transferItem", ti, "switches", sw)
p("maps:", [(x["detail"].get("normalizedName"), len(x["detail"].get("extracts") or [])) for x in n["maps"]])
# compare faction
maps = json.load(open(D + "/maps.json", encoding="utf-8"))
ours = json.load(open(D + "/extracts.json", encoding="utf-8"))
alias = {"factory4_day":"factory4_day","factory4_night":"factory4_night","bigmap":"bigmap","rezervbase":"rezervbase",
         "laboratory":"laboratory","labyrinth":"labyrinth","tarkovstreets":"tarkovstreets","sandbox":"sandbox",
         "sandbox_high":"sandbox_high","terminal":"terminal","icebreaker":"icebreaker"}
nep = {x["detail"].get("normalizedName"): x["detail"] for x in n["maps"]}
p("")
p("=== ours vs nep: faction disagreements (d<=0.02) ===")
cnt = collections.Counter()
for mid, mine in ours.items():
    mp = maps.get(mid); off = nep.get(mid)
    if not mp or not off: 
        p("skip", mid); continue
    cand = []
    for e in off.get("extracts") or []:
        q = e.get("position") or {}
        u = mp["A"]*q["x"] + mp["B"]*q["z"] + mp["C"]; v = mp["D"]*q["x"] + mp["E"]*q["z"] + mp["F"]
        if -0.06 <= u <= 1.06 and -0.06 <= v <= 1.06: cand.append((u, v, e))
    for it in mine:
        best = min(cand, key=lambda c: math.hypot(c[0]-it["u"], c[1]-it["v"]), default=None)
        if not best: p("  NOMATCH", mid, it["name"]); continue
        d = math.hypot(best[0]-it["u"], best[1]-it["v"])
        if d > 0.02: p(f'  FAR {mid} {it["name"]} d={d:.3f}'); continue
        fo = it.get("faction") or "pmc"; fn = best[2].get("faction")
        if fn and fo != fn:
            cnt[(mid, fo, fn)] += 1
            p(f'  {mid:16s} {it["name"]:26s} ours={fo:6s} nep={fn:6s} nepname={best[2]["name"]} d={d:.4f}')
p("summary", dict(cnt), "total", sum(cnt.values()))
open(D + "/dev/reports/nep-compare.txt", "w", encoding="utf-8").write(out.getvalue())
print("ok", len(out.getvalue()))
