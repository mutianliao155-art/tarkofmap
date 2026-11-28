# -*- coding: utf-8 -*-
import json, math, collections
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
fresh = json.load(open(D + "/dev/sources/td_maps_fresh.json", encoding="utf-8"))
m = fresh["data"]["maps"]
keys = collections.Counter()
ti = 0; sw = 0
for v in m.values():
    for e in v.get("extracts") or []:
        keys.update(e.keys())
        if e.get("transferItem"): ti += 1
        if e.get("switch"): sw += 1
print("exit field freq:", dict(keys))
print("with transferItem", ti, "with switch", sw)
# translation targets
print("tr targets:", json.dumps(fresh.get("translations"), ensure_ascii=False)[:400])
# nep dump structure
try:
    nep = json.load(open(D + "/dev/sources/nep_maps_dump.json", encoding="utf-8"))
    print("nep type", type(nep).__name__, list(nep)[:6] if isinstance(nep, dict) else len(nep))
    if isinstance(nep, dict) and "data" in nep:
        print("nep data keys", list(nep["data"])[:6])
except Exception as e:
    print("nep err", e)
