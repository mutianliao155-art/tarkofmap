# -*- coding: utf-8 -*-
"""extracts.json 增强：给已有出口补需求流程（开关/携带道具/合作），并把官方有、我们缺的出口追加进去。
已有条目的中文名、图层、坐标全部保留不动。"""
import json, math, shutil, os

W = r"C:/Users/XOS/Documents/deepseek-harness/default-workspace"
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
maps = json.load(open(D + "/maps.json", encoding="utf-8"))
OUR = json.load(open(D + "/extracts.json.bak-now", encoding="utf-8"))
full = json.load(open(W + "/td_maps_full.json", encoding="utf-8"))["data"]["maps"]
items = json.load(open(W + "/td_items_zh.json", encoding="utf-8"))["data"]

byname = {}
for om in full.values():
    nn = om.get("normalizedName")
    if nn:
        byname[nn] = om

alias = {"factory4_day": "factory", "factory4_night": "night-factory", "bigmap": "customs",
         "rezervbase": "reserve", "laboratory": "the-lab", "labyrinth": "the-labyrinth",
         "tarkovstreets": "streets-of-tarkov", "sandbox": "ground-zero",
         "sandbox_high": "ground-zero-21", "terminal": "terminal", "icebreaker": "icebreaker"}
donor = {"the-lab-dark": "the-lab", "infected-lab": "the-lab", "infected-factory": "factory",
         "ground-zero-tutorial": "ground-zero"}
NEW_NAMES = {"Gate_o": "工厂大门", "ex_customs_pmc_flare": "信号枪撤离点",
             "ex_interchange_pmc_sniper": "狙击手撤离点", "RUAF Gate": "RUAF 大门",
             "Exit_E10_coop": "E10 合作撤离点", "Shorl_free": "海岸线免费撤离点",
             "Road to Customs": "通往海关的路",
             "ex_customs_scav_rail_milbase": "铁路到军事基地",
             "ex_interchange_scav_emercom": "EMERCOM 检查站"}
MONEY = {"5449016a4bdc2d6f028b456f": "卢布", "569668774bdc2da2298b4568": "欧元",
         "5696686a4bdc2da3298b456a": "美元"}
SWITCH_LABEL = {"ae4bdfc1fc5b30100701158b56ae4d20840e0550": "海关电站电闸",
                "5077fd224eb1bb588b65e4d3c0b4b5719bdebb66": "实验室电梯按钮"}

def proj(mp, x, z):
    return (mp["A"] * x + mp["B"] * z + mp["C"],
            mp["D"] * x + mp["E"] * z + mp["F"])

def clamp01(v, lo=0.006, hi=0.994):
    return min(max(v, lo), hi)

def need_of(e):
    out = []
    sid = e.get("switch")
    if sid:
        out.append("需要先按开关：" + SWITCH_LABEL.get(sid, "开关"))
    ti = e.get("transferItem")
    if ti:
        name = items.get(ti["item"] + " Name") or "道具"
        out.append(("需要支付 %d %s" % (ti["count"], name)) if ti["item"] in MONEY else ("需要携带 " + name))
    if e.get("faction") == "shared":
        out.append("PMC 与 Scav 一起撤离（合作出口）")
    return out

def sw_of(om, mp, e):
    sid = e.get("switch")
    if not sid:
        return None
    for s in om.get("switches", []):
        if s.get("id") == sid and s.get("position"):
            p = s["position"]
            su, sv = proj(mp, p["x"], p["z"])
            if 0 <= su <= 1 and 0 <= sv <= 1:
                return {"u": round(su, 4), "v": round(sv, 4), "n": SWITCH_LABEL.get(sid, "开关")}
    return None

def compat(a, b):
    if not a or not b:
        return True
    return a == b

result = {}
report = []
for mid, mp in maps.items():
    if mid not in OUR:
        continue
    mine = [dict(e) for e in OUR[mid]]
    om = byname.get(alias.get(mid, donor.get(mid, mid)))
    if om is None:
        result[mid] = OUR[mid]
        continue
    official = []
    for e in om.get("extracts", []):
        p = e.get("position") or {}
        if "x" not in p or "z" not in p:
            continue
        u, v = proj(mp, p["x"], p["z"])
        if -0.05 <= u <= 1.05 and -0.05 <= v <= 1.05:
            official.append((u, v, e))
    matches = {}          # ours index -> official entry
    matched = set()       # official ids matched
    for i, m in enumerate(mine):
        best, bd, bkey = None, 9.0, None
        for j, (u, v, e) in enumerate(official):
            if j in matched:
                continue
            if not compat(m.get("faction"), e.get("faction")):
                continue
            d = math.hypot(m["u"] - u, m["v"] - v)
            if d < bd:
                best, bd, bkey = j, d, j
        if best is not None and bd <= 0.02:
            matched.add(bkey)
            matches[i] = official[best][2]
    added = []
    for i, m in enumerate(mine):
        e = matches.get(i)
        if e is None:
            continue
        need = need_of(e)
        if need:
            m["need"] = need
        sw = sw_of(om, mp, e)
        if sw:
            m["sw"] = sw
        if not m.get("faction") and e.get("faction"):
            m["faction"] = e["faction"]
    for j, (u, v, e) in enumerate(official):
        if j in matched:
            continue
        cands = [(math.hypot(m["u"] - u, m["v"] - v), m) for m in mine
                 if compat(m.get("faction"), e.get("faction"))]
        near = min(cands, key=lambda c: c[0])[1] if cands else None
        entry = {"name": NEW_NAMES.get(e["name"], e["name"]),
                 "image": (near.get("image") if near else None) or mp["Image"],
                 "u": round(clamp01(u), 4), "v": round(clamp01(v), 4),
                 "faction": e.get("faction") or "pmc"}
        need = need_of(e)
        if need:
            entry["need"] = need
        sw = sw_of(om, mp, e)
        if sw:
            entry["sw"] = sw
        mine.append(entry)
        added.append(entry["name"])
    order = {"pmc": 0, "scav": 1, "shared": 2}
    mine.sort(key=lambda x: (order.get(x.get("faction"), 0), x["u"], x["v"]))
    result[mid] = mine
    report.append({"map": mid, "n": len(mine), "added": added,
                   "need": sum(1 for x in mine if x.get("need")),
                   "sw": sum(1 for x in mine if x.get("sw"))})

tmp = D + "/extracts.json.tmp"
with open(tmp, "w", encoding="utf-8", newline="\n") as f:
    json.dump(result, f, ensure_ascii=False, separators=(",", ":"))
    f.write("\n")
os.replace(tmp, D + "/extracts.json")
print(json.dumps({"report": report, "size": os.path.getsize(D + "/extracts.json")}, ensure_ascii=True))