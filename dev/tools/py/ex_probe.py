# -*- coding: utf-8 -*-
import json, math, sys
W = r"C:/Users/XOS/Documents/deepseek-harness/default-workspace"
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
maps = json.load(open(D + "/maps.json", encoding="utf-8"))
our = json.load(open(D + "/extracts.json", encoding="utf-8"))
full = json.load(open(W + "/td_maps_full.json", encoding="utf-8"))["data"]["maps"]
items = json.load(open(W + "/td_items_zh.json", encoding="utf-8"))["data"]
byname = {}
for oid, om in full.items():
    nn = om.get("normalizedName")
    if nn: byname[nn] = om
alias = {"factory4_day":"factory","factory4_night":"night-factory","bigmap":"customs","rezervbase":"reserve","laboratory":"the-lab","labyrinth":"the-labyrinth","tarkovstreets":"streets-of-tarkov","sandbox":"ground-zero","sandbox_high":"ground-zero-21","terminal":"terminal","icebreaker":"icebreaker"}
donor = {"the-lab-dark":"the-lab","infected-lab":"the-lab","infected-factory":"factory","ground-zero-tutorial":"ground-zero"}
# all exits using switches, and transferItems
out = []
for mid, mp in maps.items():
    name = alias.get(mid, donor.get(mid, mid))
    om = byname.get(name)
    if not om: continue
    for e in om.get("extracts", []):
        sid = e.get("switch")
        ti = e.get("transferItem")
        if sid or ti:
            out.append({"map":mid,"name":e["name"],"faction":e.get("faction"),"switch":sid if sid else None,"item":ti})
sw_all = {}
for oid, om in full.items():
    for s in om.get("switches", []):
        if s.get("id"): sw_all[s["id"]] = (om.get("normalizedName"), s.get("name"), s.get("switchType"), s.get("position"))
used = {}
for o in out:
    if o["switch"]: used[o["switch"]] = sw_all.get(o["switch"])
res = {"exits": out, "switches": used, "euro": items.get("569668774bdc2da2298b4568 Name"), "rouble": items.get("5449016a4bdc2d6f408b4567 Name"), "dollar": items.get("5696686a4bdc2da3298b456a Name")}
print(json.dumps(res, ensure_ascii=True))
