# -*- coding: utf-8 -*-
import json, math, io
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
n = json.load(open(D + "/dev/sources/nep_maps_dump.json", encoding="utf-8"))
mp = json.load(open(D + "/maps.json", encoding="utf-8"))["bigmap"]
ours = json.load(open(D + "/extracts.json", encoding="utf-8"))["bigmap"]
nep = [x for x in n["maps"] if x["detail"].get("normalizedName") == "customs"][0]["detail"]["extracts"]
rows = []
for e in nep:
    q = e["position"]; u = mp["A"]*q["x"]+mp["B"]*q["z"]+mp["C"]; v = mp["D"]*q["x"]+mp["E"]*q["z"]+mp["F"]
    rows.append((u, v, e["name"], e.get("faction"), [s for s in (e.get("switches") or [])]))
out = io.StringIO(); p = lambda *a: print(*a, file=out)
p("--- NEP customs (sorted by v,u)")
for u, v, nm, f, sw in sorted(rows, key=lambda r: (r[1], r[0])):
    p(f'  {u:.4f},{v:.4f}  {nm:28s} f={f} sw={len(sw)}')
p("--- OURS customs (sorted by v,u)")
for it in sorted(ours, key=lambda x: (x["v"], x["u"])):
    p(f'  {it["u"]:.4f},{it["v"]:.4f}  {it["name"]:28s} f={it.get("faction")} need={it.get("need")} sw={bool(it.get("sw"))} ver={it.get("verified")}')
open(D + "/dev/reports/customs-side.txt", "w", encoding="utf-8").write(out.getvalue())
print("ok")
