# -*- coding: utf-8 -*-
import json
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
bak = json.load(open(D + "/extracts.json.bak-now", encoding="utf-8"))
maps = json.load(open(D + "/maps.json", encoding="utf-8"))
print(json.dumps({"bakKeys": sorted(bak.keys()), "n": len(bak), "mapKeys": sorted(maps.keys())}, ensure_ascii=True))
