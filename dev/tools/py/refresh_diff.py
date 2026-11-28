# -*- coding: utf-8 -*-
import json, math, collections
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
fresh = json.load(open(D + "/dev/sources/td_maps_fresh.json", encoding="utf-8"))
maps = json.load(open(D + "/maps.json", encoding="utf-8"))
ours = json.load(open(D + "/extracts.json", encoding="utf-8"))
m = fresh["data"]["maps"]
byname = {v.get("normalizedName"): v for v in m.values()}
alias = {"factory4_day":"factory","factory4_night":"night-factory","bigmap":"customs","rezervbase":"reserve",
         "laboratory":"the-lab","labyrinth":"the-labyrinth","tarkovstreets":"streets-of-tarkov","sandbox":"ground-zero",
         "sandbox_high":"ground-zero-21","the-lab-dark":"the-lab-dark","infected-lab":"infected-lab",
         "infected-factory":"infected-factory","ground-zero-tutorial":"ground-zero-tutorial"}
print("fresh maps", len(m), "exits", sum(len(v.get("extracts") or []) for v in m.values()))
print("ours maps", len(ours), "exits", sum(len(v) for v in ours.values()))
print("translations top:", json.dumps(fresh.get("translations"))[:200])
report = {}
for mid, mine in ours.items():
    mp = maps.get(mid)
    norm = alias.get(mid, mid)
    off = byname.get(norm)
    if not mp or not off:
        report[mid] = {"note": "no map/off", "ours": len(mine)}
        continue
    official = []
    for e in off.get("extracts") or []:
        p = e.get("position") or {}
        if "x" not in p or "z" not in p: continue
        u = mp["A"]*p["x"] + mp["B"]*p["z"] + mp["C"]
        v = mp["D"]*p["x"] + mp["E"]*p["z"] + mp["F"]
        if -0.05 <= u <= 1.05 and -0.05 <= v <= 1.05:
            official.append((u, v, e))
    used = set(); pairs = []
    unmatched = []
    for it in mine:
        best = None; bd = 9
        for j, (u, v, e) in enumerate(official):
            if j in used: continue
            d = math.hypot(it["u"] - u, it["v"] - v)
            if d < bd: bd, best = d, j
        if best is not None and bd <= 0.02:
            used.add(best); pairs.append((it, official[best][2], round(bd, 4)))
        else:
            unmatched.append(it)
    fdiff = [(it["name"], it.get("faction"), e.get("faction"), e["name"]) for it, e, d in pairs if (it.get("faction") or "pmc") != (e.get("faction") or "pmc")]
    swids = {s["id"] for s in (off.get("switches") or [])}
    extra = []
    for j, (u, v, e) in enumerate(official):
        if j in used: continue
        sw = e.get("switch")
        extra.append({"name": e.get("name"), "faction": e.get("faction"), "u": round(u,4), "v": round(v,4),
                      "switch_in_map": bool(sw and sw in swids), "transferItem": e.get("transferItem")})
    needcand = 0
    for it, e, d in pairs:
        ti = e.get("transferItem")
        sw = e.get("switch")
        if not it.get("need") and (ti or (sw and sw in swids) or e.get("faction") == "shared"):
            needcand += 1
    report[mid] = {"ours": len(mine), "official": len(official), "matched": len(pairs),
                   "unmatched_ours": [{"name": x["name"], "f": x.get("faction"), "u": x["u"], "v": x["v"], "need": x.get("need")} for x in unmatched],
                   "faction_diff": fdiff, "src_only": extra, "need_candidates": needcand}
    print(f'{mid:16s} ours={len(mine):3d} off={len(official):3d} match={len(pairs):3d} unmatched={len(unmatched):2d} src_only={len(extra):2d} fdiff={len(fdiff):2d} needcand={needcand:2d}')
json.dump(report, open(D + "/dev/reports/refresh-diff.json", "w", encoding="utf-8"), ensure_ascii=False, indent=1)
print("wrote dev/reports/refresh-diff.json")
