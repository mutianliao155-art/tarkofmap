# -*- coding: utf-8 -*-
import json, io
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
n = json.load(open(D + "/dev/sources/nep_maps_dump.json", encoding="utf-8"))
out = io.StringIO(); p = lambda *a: print(*a, file=out)
for mp in n["maps"]:
    d = mp["detail"]
    ex = d.get("extracts") or []
    p(f'== {d.get("normalizedName")} name={d.get("name")} exits={len(ex)}')
    for e in ex[:6]:
        p("   ", json.dumps(e, ensure_ascii=False)[:300])
p("total exits", sum(len((x["detail"].get("extracts") or [])) for x in n["maps"]))
open(D + "/dev/reports/nep-extracts.txt", "w", encoding="utf-8").write(out.getvalue())
print("ok", len(out.getvalue()))
