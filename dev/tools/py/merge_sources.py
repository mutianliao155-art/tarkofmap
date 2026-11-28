# -*- coding: utf-8 -*-
import json, math, shutil, collections, io, os
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
n = json.load(open(D + "/dev/sources/nep_maps_dump.json", encoding="utf-8"))
maps = json.load(open(D + "/maps.json", encoding="utf-8"))
shutil.copyfile(D + "/extracts.json.bak-merge", D + "/extracts.json")
ours = json.load(open(D + "/extracts.json", encoding="utf-8"))
conv = {"bigmap":"customs","sandbox":"ground-zero","sandbox_high":"ground-zero-21","tarkovstreets":"streets-of-tarkov",
        "rezervbase":"reserve","laboratory":"the-lab","labyrinth":"the-labyrinth","factory4_day":"factory",
        "factory4_night":"night-factory"}
nep = {x["detail"].get("normalizedName"): x["detail"] for x in n["maps"]}
out = io.StringIO(); p = lambda *a: print(*a, file=out)
CL = lambda t: round(min(max(t, 0.006), 0.994), 4)
RENAME = {("bigmap","信号枪撤离点"): "铁路通道（信号弹）",
          ("bigmap","Scav检查站"): "军事基地检查站",
          ("lighthouse","海岸线免费撤离点"): "通往海岸线的路（PMC）",
          ("tarkovstreets","Primorsky大道载具撤离点"): "Primorsky大道出租车载具撤离点"}
DROP = {("bigmap","老加油站铁路门"), ("bigmap","通往储备站的铁路")}
FACTION_FIX = {("laboratory","医疗区电梯"): "pmc"}
FLARE = "需要先打信号枪（信号弹）"
COOP = "PMC 与 Scav 一起撤离（合作出口）"
def cond_need(name, faction):
    if "信号" in name: return [FLARE]
    if faction == "shared" and "合作" in name: return [COOP]
    return None
res = {}; stats = collections.Counter(); log = []
for mid, mine in ours.items():
    mp = maps.get(mid); off = nep.get(conv.get(mid, mid))
    items = [dict(e) for e in mine]
    if mid == "bigmap":
        items = [x for x in items if x["name"] not in {d[1] for d in DROP} or x["name"] == "老加油站铁路门"]
        items = [x for x in items if x["name"] != "通往储备站的铁路"]
        keep = [x for x in items if x["name"] == "铁路到军事基地"]
        if keep: keep[0]["name"] = "通往军事基地的铁路"; keep[0]["faction"] = "scav"
        items = [x for x in items if x["name"] != "老加油站铁路门"]
        log.append("DROP bigmap 老加油站铁路门 / 通往储备站的铁路；铁路到军事基地->通往军事基地的铁路 scav")
        stats["dropped"] += 1
    for it in items:
        new = RENAME.get((mid, it["name"]))
        if new and new != it["name"]:
            log.append(f'RENAME {mid} {it["name"]} -> {new}'); it["name"] = new; stats["renamed"] += 1
    if off:
        sharednames = {e["name"] for e in off.get("extracts") or [] if e.get("faction") == "shared"}
        byname = collections.defaultdict(list)
        for it in items: byname[it["name"]].append(it)
        drop = set()
        for nm, lst in byname.items():
            if nm not in sharednames or len(lst) < 2: continue
            if {(x.get("faction") or "pmc") for x in lst} != {"pmc","scav"}: continue
            if max(math.hypot(a["u"]-b["u"], a["v"]-b["v"]) for a in lst for b in lst) > 0.003: continue
            k = lst[0]; k["faction"] = "shared"
            n0 = cond_need(nm, "shared")
            if n0 and not k.get("need"): k["need"] = n0
            for x in lst[1:]: drop.add(id(x))
            log.append(f'MERGE-SHARED {mid} {nm} x{len(lst)} -> shared'); stats["merged"] += 1
        items = [x for x in items if id(x) not in drop]
    for it in items:
        fx = FACTION_FIX.get((mid, it["name"]))
        if fx and it.get("faction") != fx:
            log.append(f'FACTION {mid} {it["name"]} {it.get("faction")} -> {fx}'); it["faction"] = fx; stats["faction"] += 1
    for it in items:
        if it.get("need"): continue
        n0 = cond_need(it["name"], it.get("faction") or "pmc")
        if n0: it["need"] = n0; log.append(f'NEED {mid} {it["name"]}'); stats["need"] += 1
    if off and mp:
        for e in off.get("extracts") or []:
            q = e.get("position") or {}
            if "x" not in q or "z" not in q: continue
            u = CL(mp["A"]*q["x"] + mp["B"]*q["z"] + mp["C"]); v = CL(mp["D"]*q["x"] + mp["E"]*q["z"] + mp["F"])
            fnew = e.get("faction") or "pmc"
            same = [x for x in items if x["name"] == e["name"]]
            same = [x for x in same if (x.get("faction") or "pmc") == fnew]
            if same:
                dmin = min(math.hypot(x["u"]-u, x["v"]-v) for x in same)
                log.append(f'SKIP-DUP-NAME {mid} {e["name"]} d={dmin:.3f}'); stats["dupname"] += 1
                continue
            if any(math.hypot(x["u"]-u, x["v"]-v) <= 0.01 for x in items):
                log.append(f'SKIP-DUP-POS {mid} {e["name"]} @{u},{v}'); stats["duppos"] += 1
                continue
            f = e.get("faction") or "pmc"
            entry = {"name": e["name"], "image": mine[0].get("image") if mine else mp.get("Image"),
                     "u": u, "v": v, "faction": f}
            n0 = cond_need(entry["name"], f)
            if n0: entry["need"] = n0
            entry["src"] = "kaedeori"
            items.append(entry); stats["added"] += 1
            log.append(f'ADD {mid} {entry["name"]} f={f} @{u},{v}')
    for it in items:
        if not isinstance(it.get("need"), list): it["need"] = []
    order = {"pmc":0, "scav":1, "shared":2}
    items.sort(key=lambda x: (order.get(x.get("faction"), 0), x["u"], x["v"]))
    res[mid] = items
p("stats", dict(stats)); p("")
for l in log: p(" ", l)
p("")
for mid in sorted(res): p(f'  {mid:16s} {len(ours.get(mid) or [])} -> {len(res[mid])}')
with open(D + "/extracts.json", "w", encoding="utf-8") as f:
    json.dump(res, f, ensure_ascii=False, separators=(",", ":"))
open(D + "/dev/reports/merge-log.txt", "w", encoding="utf-8").write(out.getvalue())
print("ok", os.path.getsize(D + "/extracts.json"))