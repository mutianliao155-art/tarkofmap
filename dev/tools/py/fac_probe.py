# -*- coding: utf-8 -*-
import json, math
W = r"C:/Users/XOS/Documents/deepseek-harness/default-workspace"
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
maps = json.load(open(D + "/maps.json", encoding="utf-8"))
our = json.load(open(D + "/extracts.json", encoding="utf-8"))
full = json.load(open(W + "/td_maps_full.json", encoding="utf-8"))["data"]["maps"]
mp = maps["factory4_day"]
def proj(x, z):
    return mp["A"]*x + mp["B"]*z + mp["C"], mp["D"]*x + mp["E"]*z + mp["F"]
off = full["55f2d3fd4bdc2d5f408b4567"]["extracts"]
print("our factory:", json.dumps([(e["name"], e["faction"], round(e["u"],4), round(e["v"],4), e.get("image")) for e in our["factory4_day"]], ensure_ascii=True))
print("official:")
for e in off:
    p = e["position"]; u, v = proj(p["x"], p["z"])
    print(json.dumps({"name": e["name"], "faction": e.get("faction"), "u": round(u,4), "v": round(v,4), "y": p["y"], "top": e.get("top"), "bottom": e.get("bottom")}, ensure_ascii=True))
