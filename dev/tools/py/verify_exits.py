# -*- coding: utf-8 -*-
import json
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
d = json.load(open(D + "/extracts.json", encoding="utf-8"))
print(json.dumps({"factory": d["factory4_day"], "flare": [e for e in d["bigmap"] if e["name"]=="信号枪撤离点"], "inter": [e for e in d["interchange"] if e["name"] in ("狙击手撤离点","EMERCOM 检查站")], "lab": d["laboratory"][:3]}, ensure_ascii=True, indent=1))
