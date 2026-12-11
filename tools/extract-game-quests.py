#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
从塔科夫客户端资源里提取「任务相关数据」。

用途
----
1) 提取任务 ID -> 多语言名称（resources.assets 里的 locale TextAsset，明文 JSON 片段）。
2) 提取客户端内嵌的 QA 档案（Test/开发档案），用来确认 Quests 数据结构与状态取值。
3) 与项目里的 tasks.json 对照，列出「游戏里有、tasks.json 没有」的任务 ID。

用法
----
    python tools/extract-game-quests.py
    python tools/extract-game-quests.py --game "D:\\Battlestate Games" --out .

输出
----
    quest-locale.json           {lang: {questId: name}}
    quests-gamefile-report.txt  对照报告

原理
----
新版本 EFT（1.0+，Unity 6000.x）把任务名称表以明文 JSON 打包进
    <游戏目录>\\EscapeFromTarkov_Data\\resources.assets
形如  "5a68661a86f774500f48afb0 name": "Проба пера",
同一个 ID 在不同语言块里各出现一次（ru / de / en ...），按偏移聚块即可分语言。
正式任务模板（条件、奖励、前置）已不在客户端，客户端只剩示例 schema
（TextAsset "Quests"）和 QA 档案；玩家自己的进度由服务端下发，不落盘。
"""

import argparse
import io
import json
import mmap
import os
import re
import sys

QUEST_NAME_RE = re.compile(rb'"([0-9a-f]{24}) name": "((?:[^"\\]|\\.)*)"')
# locale 键在 resources.assets 里的偏移范围（1.3.5 实测 88M-247M，留足余量）
SCAN_LO, SCAN_HI = 80_000_000, 260_000_000
BLOCK_GAP = 300_000            # 相邻键间隔超过 300KB 视为另一个语言块（过大会把 de/en 合成一块）
PROFILE_HINTS = [b'"TaskConditionCounters"', b'"Quests":']


def lang_of(name):
    """逐条按值判断语言：西里尔=ru，德语字符/虚词=de，其余=en。

    历史教训：靠偏移聚块会把 de 和 en 合成一块（两者间隔很小），
    en 桶里因此混进 179 条德语名；逐条判值更稳。
    """
    if not name or not name.strip():
        return None
    if re.search(r"[\u0400-\u04FF]", name):
        return "ru"
    if re.search(r"[äöüßÄÖÜ]", name) or re.search(r"\b(der|die|das|und|Teil|Auftrag|Büchsenmacher|Entschlüsselung)\b", name):
        return "de"
    return "en"


def read_names(m):
    """遍历 locale 键，逐条分语言；同时收集 ID 全集（含未翻译的空名条目）。"""
    out = {"ru": {}, "de": {}, "en": {}}
    ids = set()
    for mm in QUEST_NAME_RE.finditer(m, SCAN_LO, min(SCAN_HI, len(m))):
        qid = mm.group(1).decode()
        name = mm.group(2).decode("utf-8", "replace")
        ids.add(qid)
        lang = lang_of(name)
        if lang is not None:
            out[lang][qid] = name
    return {k: v for k, v in out.items() if v}, ids


def pull_json_object(m, off):
    """从某个字节偏移向前后扩到 NUL 边界，再按大括号配平截出 JSON。"""
    s = off
    while s > 0 and m[s - 1] != 0:
        s -= 1
    e = off
    while e < len(m) and m[e] != 0:
        e += 1
    txt = m[s:e].decode("utf-8", "replace").strip()
    i = txt.find("{")
    if i < 0:
        return None
    depth, instr, esc = 0, False, False
    for k in range(i, len(txt)):
        c = txt[k]
        if instr:
            if esc:
                esc = False
            elif c == "\\":
                esc = True
            elif c == '"':
                instr = False
        else:
            if c == '"':
                instr = True
            elif c == "{":
                depth += 1
            elif c == "}":
                depth -= 1
                if depth == 0:
                    return json.loads(txt[i:k + 1])
    return None


def find_profiles(m):
    """扫描客户端内嵌的档案 JSON（QA/开发档案），返回 [(nick, json)]。"""
    found, seen = [], set()
    for kw in PROFILE_HINTS:
        pos = 0
        while True:
            pos = m.find(kw, pos + 1)
            if pos < 0:
                break
            key = pos >> 20          # 1MB 粒度去重，避免同一份档案命中两次
            if key in seen:
                continue
            seen.add(key)
            try:
                j = pull_json_object(m, pos)
            except Exception:
                continue
            if j and "Quests" in j and "Info" in j:
                found.append((j.get("Info", {}).get("Nickname") or j.get("_id"), j))
    return found


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--game", default=r"D:\Battlestate Games", help="塔科夫安装根目录")
    ap.add_argument("--out", default=".", help="输出目录（默认当前目录）")
    args = ap.parse_args()

    assets = os.path.join(args.game, "EscapeFromTarkov_Data", "resources.assets")
    if not os.path.exists(assets):
        sys.exit("找不到 resources.assets: " + assets)

    print("[1/4] 打开资源", assets, f"({os.path.getsize(assets)/1048576:.0f} MB)")
    with open(assets, "rb") as f:
        m = mmap.mmap(f.fileno(), 0, access=mmap.ACCESS_READ)

        print("[2/4] 提取任务名称表 ...")
        locale, all_ids = read_names(m)
        named = len(set().union(*[set(v) for v in locale.values()])) if locale else 0
        print("      各语言有名条数:", {k: len(v) for k, v in locale.items()},
              "| ID 全集:", len(all_ids), "| 其中至少一种语言有名:", named)

        print("[3/4] 提取客户端内嵌档案 ...")
        profiles = find_profiles(m)
        for nick, j in profiles:
            q = j.get("Quests", [])
            from collections import Counter
            print(f"      档案 {nick}: Quests {len(q)} 条, 状态 {dict(Counter(x.get('status') for x in q))}")

    print("[4/4] 对照 tasks.json ...")
    tpath = os.path.join(args.out, "tasks.json")
    known = set()
    if os.path.exists(tpath):
        with io.open(tpath, encoding="utf-8") as fh:
            tj = json.load(fh)
        known = {t["id"] for t in tj.get("tasks", [])}
    game_ids = set()
    for j in [p[1] for p in profiles]:
        game_ids |= {x.get("qid") for x in j.get("Quests", [])}

    with io.open(os.path.join(args.out, "quest-locale.json"), "w", encoding="utf-8") as fh:
        json.dump(locale, fh, ensure_ascii=False, indent=1)

    loc_ids = all_ids
    report = io.open(os.path.join(args.out, "quests-gamefile-report.txt"), "w", encoding="utf-8")
    report.write(f"locale 任务 ID 总数: {len(loc_ids)}\n")
    report.write(f"tasks.json 任务数: {len(known)}\n")
    report.write(f"档案 Quests 任务数(并集): {len(game_ids)}\n")
    if known:
        report.write(f"游戏 locale 有 / tasks.json 没有: {len(loc_ids - known)}\n")
        report.write(f"tasks.json 有 / 游戏 locale 没有: {len(known - loc_ids)}\n")
        report.write("\n-- tasks.json 缺的前 50 个（英文名）--\n")
        en = locale.get("en", {})
        for qid in list(loc_ids - known)[:50]:
            report.write(f"  {qid}  {en.get(qid, '')}\n")
    report.close()
    print("完成：quest-locale.json / quests-gamefile-report.txt")


if __name__ == "__main__":
    main()