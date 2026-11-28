# -*- coding: utf-8 -*-
import json
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
zh = json.load(open(D + "/dev/sources/td_maps_fresh_zh.json", encoding="utf-8"))
print("zh top", list(zh)[:3], len(zh))
def walk(o, p="", out=None):
    if out is None: out = []
    if isinstance(o, dict):
        for k, v in o.items():
            walk(v, p + "/" + str(k), out)
    elif isinstance(o, list):
        for i, v in enumerate(o):
            walk(v, p + f"[{i}]", out)
    else:
        out.append((p, o))
    return out
flat = walk(zh)
print("zh flat entries", len(flat))
for p, v in flat[:6]: print(" ", p, "=", v)
ex = [(p, v) for p, v in flat if "extract" in p.lower()]
print("extract entries", len(ex))
for p, v in ex[:8]: print("  ", p, "=", v)
nep = json.load(open(D + "/dev/sources/nep_maps_dump.json", encoding="utf-8"))
print("nep meta", nep.get("source"), nep.get("version"), nep.get("gameMode"), nep.get("lang"), len(nep["maps"]))
one = next(iter(nep["maps"].values()))
print("nep map keys", list(one)[:20])
print("nep extracts sample", json.dumps((one.get("extracts") or [])[:2], ensure_ascii=False)[:600])
