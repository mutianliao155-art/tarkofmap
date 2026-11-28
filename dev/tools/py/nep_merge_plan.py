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
p("=== per map: ours vs nep ===")
tot = collections.Counter()
disagree = []
for mid, mine in ours.items():
    mp = maps.get(mid); off = nep.get(conv.get(mid, mid))
    if not off:
        p(f'{mid:16s} NO NEP MAP'); continue
    cand = []
    for e in off.get("extracts") or []:
        q = e.get("position") or {}
        if "x" not in q: continue
        u = mp["A"]*q["x"] + mp["B"]*q["z"] + mp["C"]; v = mp["D"]*q["x"] + mp["E"]*q["z"] + mp["F"]
        if -0.08 <= u <= 1.08 and -0.08 <= v <= 1.08: cand.append((u, v, e))
    near = 0; far = []
    for it in mine:
        best = min(cand, key=lambda c: math.hypot(c[0]-it["u"], c[1]-it["v"]), default=None)
        d = math.hypot(best[0]-it["u"], best[1]-it["v"]) if best else 9
        if d <= 0.02:
            near += 1
            fn = best[2].get("faction"); fo = it.get("faction") or "pmc"
            if fn and fn != fo:
                disagree.append((mid, it["name"], fo, fn, best[2]["name"], round(d, 4)))
        else:
            far.append((it["name"], it.get("faction"), round(d, 3)))
    p(f'{mid:16s} ours={len(mine):3d} nep={len(cand):3d} near={near:3d} far={far}')
    tot["near"] += near; tot["ours"] += len(mine)
p("total near", tot["near"], "/", tot["ours"])
p("")
p("=== faction disagreements ===")
for x in disagree: p("  ", x)
p("")
p("=== our duplicate positions (same uv within 0.002) ===")
for mid, mine in ours.items():
    for i in range(len(mine)):
        for j in range(i+1, len(mine)):
            a, b = mine[i], mine[j]
            d = math.hypot(a["u"]-b["u"], a["v"]-b["v"])
            if d <= 0.002:
                p(f'  {mid:16s} {a["name"]:24s}[{a.get("faction")}] == {b["name"]:24s}[{b.get("faction")}] d={d:.4f}')
p("")
p("=== entries with condition-looking names but empty need ===")
pat = ["信号", "合作", "钥匙", "卡", "雷", "情报", "纸条", "卢布", "欧元", "美元", "V-Ex", "V Ex"]
for mid, mine in ours.items():
    for it in mine:
        if it.get("need"): continue
        if any(k in it["name"] for k in pat):
            p(f'  {mid:16s} {it["name"]:26s} f={it.get("faction")}')
open(D + "/dev/reports/nep-merge-plan.txt", "w", encoding="utf-8").write(out.getvalue())
print("ok", len(out.getvalue()))
