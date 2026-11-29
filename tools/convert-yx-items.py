# -*- coding: utf-8 -*-
"""把「塔科夫滢汐助手」的物品库数据转成本程序用的精简格式。

源：D:\\dsh-work\\yx-helper\\app\\data\\items.json（9.5MB，4993 件）
     D:\\dsh-work\\yx-helper\\app\\data\\images\\items\\*.webp（4992 张，41MB）

产出：程序目录 items.json（精简，供 embed）+ item-icons\\*.webp（外部图标库）

字段压缩说明（前端只管读，不参与逻辑）：
  n 名称 / e 英文 / s 简称 / c 分类 / ic 图标文件名 / w 重量(kg) / sl 占格 / d 描述
  q 需要交的任务 [{n,t,c,o}] / ct 可能刷出的容器
  pv / pve 两套价格：b 基础 f 跳蚤 sv 每格 av 24h均价 lo 最低 hi 最高 fc 挂单数
                     buy [{t,ll,s,p}] / sell [{t,p}]
  barters / crafts 单独成表（按 r=reward 物 id 索引，前端反查）
  hideout 藏身处产出 {id: {tot, src:[{st,lv,c}]}}
"""
import glob
import io
import json
import os
import re
import shutil
import sys
import time
import zipfile

OUT_DIR = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
OUT_JSON = os.path.join(OUT_DIR, "items.json")
ICON_DST = os.path.join(OUT_DIR, "item-icons")


def pick_source(explicit):
    """源可以是安装包 zip，也可以是解开的 app\\data 目录。"""
    if explicit:
        return explicit
    cands = [p for p in sorted(glob.glob(r"D:\Users\XOS\Downloads\*.zip"))
             if "1.0.7" in p or "1.0.8" in p]
    if cands:
        return cands[-1]
    return r"D:\dsh-work\yx-helper\app\data"


SRC = pick_source(sys.argv[1] if len(sys.argv) > 1 else "")
IS_ZIP = SRC.lower().endswith(".zip")


def read_json(name):
    if IS_ZIP:
        with zipfile.ZipFile(SRC) as z:
            return json.loads(z.read("app/data/" + name).decode("utf-8", "replace"))
    with io.open(os.path.join(SRC, name), encoding="utf-8") as fh:
        return json.load(fh)


def icon_source():
    """返回 {文件名: zip 内条目名 或 本地绝对路径}。"""
    if IS_ZIP:
        with zipfile.ZipFile(SRC) as z:
            return {n.rsplit("/", 1)[-1]: n for n in z.namelist()
                    if n.startswith("app/data/images/items/") and n.lower().endswith(".webp")}
    d = os.path.join(SRC, "images", "items")
    return {fn: os.path.join(d, fn) for fn in os.listdir(d) if fn.lower().endswith(".webp")}

WEIGHT_RE = re.compile(r"([\d.]+)")


def weight_kg(s):
    if not s:
        return 0.0
    m = WEIGHT_RE.search(str(s))
    if not m:
        return 0.0
    try:
        return round(float(m.group(1)), 3)
    except ValueError:
        return 0.0


def norm_slots(s):
    if not s:
        return ""
    return str(s).replace("х", "x").replace("Х", "x").strip()


def price_bundle(p):
    if not isinstance(p, dict):
        return None
    out = {
        "b": p.get("basePrice") or 0,
        "f": p.get("flea") or 0,
        "sv": p.get("slotValue") or 0,
        "av": p.get("avg24") or 0,
        "lo": p.get("low24") or 0,
        "hi": p.get("high24") or 0,
        "fc": p.get("fleaCount") or 0,
    }
    buy = []
    for b in p.get("buyFrom") or []:
        buy.append({"t": b.get("trader") or "", "ll": b.get("ll") or "", "s": b.get("stock") or 0, "p": b.get("price") or 0})
    sell = []
    for s in p.get("sellTo") or []:
        sell.append({"t": s.get("trader") or "", "p": s.get("price") or 0})
    if buy:
        out["buy"] = buy
    if sell:
        out["sell"] = sell
    return out


def main():
    t0 = time.time()
    src = read_json("items.json")
    items = src.get("items") or {}
    print("源物品 %d 件" % len(items))

    out_items = {}
    icons = set()
    for iid, it in items.items():
        rec = {
            "n": it.get("name") or "",
            "e": it.get("en") or "",
            "s": it.get("short") or "",
            "c": it.get("category") or "",
            "w": weight_kg(it.get("weight")),
            "sl": norm_slots(it.get("slots")),
        }
        icon = it.get("icon") or ""
        if icon:
            fn = icon.rsplit("/", 1)[-1]
            rec["ic"] = fn
            icons.add(fn)
        desc = (it.get("desc") or "").strip()
        if desc:
            rec["d"] = desc
        q = []
        for x in it.get("quests") or []:
            q.append({"n": x.get("name") or "", "t": x.get("task") or "", "c": x.get("count") or 1, "o": bool(x.get("optional"))})
        if q:
            rec["q"] = q
        ct = it.get("containers") or []
        if ct:
            rec["ct"] = ct
        prices = it.get("prices") or {}
        pv = price_bundle(prices.get("pvp") or {"basePrice": it.get("basePrice"), "flea": it.get("flea"),
                                               "slotValue": it.get("slotValue"), "avg24": it.get("avg24"),
                                               "low24": it.get("low24"), "high24": it.get("high24"),
                                               "fleaCount": it.get("fleaCount"),
                                               "buyFrom": it.get("buyFrom"), "sellTo": it.get("sellTo")})
        pve = price_bundle(prices.get("pve") or prices.get("pvp"))
        if pv:
            rec["pv"] = pv
        if pve:
            rec["pve"] = pve
        out_items[iid] = rec

    # 源数据里同一 reward 会被重复写好几遍（她抓取时没去重），这里按内容去重。
    seen = set()
    barters = []
    for b in src.get("barters") or []:
        rec = {
            "r": b.get("reward") or "", "rn": b.get("rewardName") or "", "q": b.get("qty") or 1,
            "m": [{"i": m.get("id") or "", "n": m.get("name") or "", "c": m.get("count") or 1, "u": m.get("unit") or 0}
                  for m in b.get("materials") or []],
            "t": b.get("trader") or "", "ll": b.get("ll") or "",
            "cost": b.get("cost") or 0, "sell": b.get("sell") or 0,
        }
        key = (rec["r"], rec["q"], rec["t"], rec["ll"], tuple((m["i"], m["c"]) for m in rec["m"]), rec["cost"], rec["sell"])
        if key in seen:
            continue
        seen.add(key)
        barters.append(rec)
    seen = set()
    crafts = []
    for c in src.get("crafts") or []:
        rec = {
            "r": c.get("reward") or "", "rn": c.get("rewardName") or "", "q": c.get("qty") or 1,
            "m": [{"i": m.get("id") or "", "n": m.get("name") or "", "c": m.get("count") or 1, "u": m.get("unit") or 0}
                  for m in c.get("materials") or []],
            "st": c.get("station") or "", "lv": c.get("level") or "",
            "tm": c.get("time") or "", "cost": c.get("cost") or 0, "sell": c.get("sell") or 0,
        }
        key = (rec["r"], rec["q"], rec["st"], rec["lv"], rec["tm"], tuple((m["i"], m["c"]) for m in rec["m"]), rec["cost"], rec["sell"])
        if key in seen:
            continue
        seen.add(key)
        crafts.append(rec)
    hide = {}
    for h in src.get("hideout") or []:
        hide[h.get("id") or ""] = {"tot": h.get("total") or 0,
                                   "src": [{"st": s.get("station") or "", "lv": s.get("level") or 0, "c": s.get("count") or 0}
                                           for s in h.get("sources") or []]}

    upd = src.get("fetchedAt")
    if isinstance(upd, (int, float)):
        upd = time.strftime("%Y-%m-%d", time.localtime(upd))
    if not isinstance(upd, str) or not upd:
        upd = time.strftime("%Y-%m-%d")

    out = {
        "updated": upd,
        "source": src.get("source") or "tarkov.dev",
        "cats": src.get("categories") or [],
        "items": out_items,
        "barters": barters,
        "crafts": crafts,
        "hideout": hide,
    }
    with io.open(OUT_JSON, "w", encoding="utf-8", newline="\n") as f:
        json.dump(out, f, ensure_ascii=False, separators=(",", ":"))
    print("写出 %s  %.2f MB" % (OUT_JSON, os.path.getsize(OUT_JSON) / 1048576.0))

    # 图标：只拷被引用的，扁平化
    if not os.path.isdir(ICON_DST):
        os.makedirs(ICON_DST)
    srcmap = icon_source()
    zf = zipfile.ZipFile(SRC) if IS_ZIP else None
    copied = skipped = 0
    total = 0
    for fn in sorted(icons):
        d = os.path.join(ICON_DST, fn)
        s = srcmap.get(fn)
        if not s:
            skipped += 1
            continue
        if IS_ZIP:
            blob = zf.read(s)
            if os.path.isfile(d) and os.path.getsize(d) == len(blob):
                copied += 1
                continue
            with open(d, "wb") as fh:
                fh.write(blob)
            copied += 1
            total += len(blob)
        else:
            if os.path.isfile(d) and os.path.getsize(d) == os.path.getsize(s):
                copied += 1
                continue
            shutil.copy2(s, d)
            copied += 1
            total += os.path.getsize(s)
    if zf is not None:
        zf.close()
    print("图标 需要 %d 张，就位 %d 张（新拷 %.1f MB），缺 %d 张" % (len(icons), copied, total / 1048576.0, skipped))
    print("耗时 %.1fs" % (time.time() - t0))


if __name__ == "__main__":
    sys.exit(main())