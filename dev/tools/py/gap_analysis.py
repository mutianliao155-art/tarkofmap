# -*- coding: utf-8 -*-
import json, math, collections, io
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
out = io.StringIO()
p = lambda *a: print(*a, file=out)
# global transferItem list
p("=== upstream transferItem exits ===")
for mid, v in m.items():
    for e in v.get("extracts") or []:
        ti = e.get("transferItem")
        if ti:
            p(f'  {v["normalizedName"]:22s} {e["name"]:38s} faction={e.get("faction")} item={ti.get("item")} count={ti.get("count")}')
p("")
# our gap analysis
p("=== our exits missing need: what upstream offers ===")
gap = 0; fillable = collections.Counter()
swmaps = collections.Counter()
for mid, mine in ours.items():
    mp = maps.get(mid); off = byname.get(alias.get(mid, mid))
    if not mp or not off: continue
    official = []
    for e in off.get("extracts") or []:
        q = e.get("position") or {}
        if "x" not in q or "z" not in q: continue
        u = mp["A"]*q["x"] + mp["B"]*q["z"] + mp["C"]; vv = mp["D"]*q["x"] + mp["E"]*q["z"] + mp["F"]
        if -0.06 <= u <= 1.06 and -0.06 <= vv <= 1.06: official.append((u, vv, e))
    swids = {s["id"] for s in (off.get("switches") or [])}
    for it in mine:
        if it.get("need"): continue
        gap += 1
        best = None; bd = 9
        for u, vv, e in official:
            d = math.hypot(it["u"]-u, it["v"]-vv)
            if d < bd: bd, best = d, e
        if best is not None and bd <= 0.03:
            ti = best.get("transferItem"); sw = best.get("switch")
            tag = []
            if ti: tag.append("transferItem:%s x%s" % (ti.get("item"), ti.get("count")))
            if sw and sw in swids: tag.append("switch")
            if best.get("faction") == "shared": tag.append("shared")
            if tag: fillable[mid] += 1; p(f'  {mid:16s} {it["name"]:26s} <- {best["name"]:34s} {tag}')
        else:
            p(f'  {mid:16s} {it["name"]:26s} <- NO MATCH (bd={bd})')
p("")
p("our exits total", sum(len(v) for v in ours.values()), "missing need", gap)
p("fillable from upstream", dict(fillable), "total", sum(fillable.values()))
# faction diffs with swap analysis
p("")
p("=== faction diffs: pair distances (check crossed matching) ===")
for mid, mine in ours.items():
    mp = maps.get(mid); off = byname.get(alias.get(mid, mid))
    if not mp or not off: continue
    official = []
    for e in off.get("extracts") or []:
        q = e.get("position") or {}
        if "x" not in q or "z" not in q: continue
        u = mp["A"]*q["x"] + mp["B"]*q["z"] + mp["C"]; vv = mp["D"]*q["x"] + mp["E"]*q["z"] + mp["F"]
        if -0.06 <= u <= 1.06 and -0.06 <= vv <= 1.06: official.append((u, vv, e))
    for it in mine:
        best = None; bd = 9
        for u, vv, e in official:
            d = math.hypot(it["u"]-u, it["v"]-vv)
            if d < bd: bd, best = d, e
        if best is None or bd > 0.03: continue
        fo = it.get("faction") or "pmc"; fu = best.get("faction") or "pmc"
        if fo == fu: continue
        p(f'{mid:16s} {it["name"]:24s} ours={fo:6s} up={best.get("faction")!s:6s} upname={best["name"]:38s} d={bd:.4f}')
open(D + "/dev/reports/gap-analysis.txt", "w", encoding="utf-8").write(out.getvalue())
print("wrote gap-analysis.txt", len(out.getvalue()))
