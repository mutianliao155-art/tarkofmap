# -*- coding: utf-8 -*-
import json
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
nep = json.load(open(D + "/dev/sources/nep_maps_dump.json", encoding="utf-8"))
print("type", type(nep["maps"]).__name__, len(nep["maps"]))
m0 = nep["maps"][0]
print("map keys", list(m0))
def short(o, n=700):
    s = json.dumps(o, ensure_ascii=False)
    return s[:n]
print("sample map", short({k: m0[k] for k in list(m0)[:8]}))
for k in m0:
    if "exit" in k.lower() or "leav" in k.lower() or "撤离" in k:
        print("EXITKEY", k, type(m0[k]).__name__, short(m0[k], 900))
