# -*- coding: utf-8 -*-
import json, math, collections, io
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
n = json.load(open(D + "/dev/sources/nep_maps_dump.json", encoding="utf-8"))
maps = json.load(open(D + "/maps.json", encoding="utf-8"))
ours = json.load(open(D + "/extracts.json", encoding="utf-8"))
conv = {"bigmap":"customs","sandbox":"ground-zero","sandbox_high":"ground-zero-21","tarkovstreets":"streets-of-tarkov",
        "rezervbase":"reserve","laboratory":"the-lab","labyrinth":"the-labyrinth","factory4_day":"factory",
        "factory4_night":"night-factory"}
nep = {x["detail"].get("normalizedName"): x["detail"] for x in n["maps"]}
out = io.StringIO(); p = lambda *a: print(*a, file=out)
for mid, mine in ours.items():
    off = nep.get(conv.get(mid, mid))
    if not off: continue
    ne = off.get("extracts") or []
    p(f'== {mid} ours={len(mine)} nep={len(ne)}')
    oursnames = collections.defaultdict(list)
    for it in mine: oursnames[it["name"]].append(it)
    nepnames = collections.defaultdict(list)
    for e in ne: nepnames[e["name"]].append(e)
    for nm, lst in oursnames.items():
        if nm in nepnames:
            fo = sorted({(x.get("faction") or "pmc") for x in lst})
            fn = sorted({(e.get("faction") or "?") for e in nepnames[nm]})
            if fo != fn: p(f'   NAME-MATCH {nm!r:26s} ours={fo} nep={fn}  nepn={len(nepnames[nm])}')
        else:
            p(f'   ONLY-OURS {nm!r:26s} f={[x.get("faction") for x in lst]} need={[bool(x.get("need")) for x in lst]}')
    for nm, lst in nepnames.items():
        if nm not in oursnames:
            p(f'   ONLY-NEP  {nm!r:26s} f={[e.get("faction") for e in lst]}')
open(D + "/dev/reports/name-compare.txt", "w", encoding="utf-8").write(out.getvalue())
print("ok", len(out.getvalue()))
