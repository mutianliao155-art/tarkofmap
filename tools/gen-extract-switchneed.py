#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""找出「要先动开关才能用」的撤离点，产出 extract-switchneed.json。

为什么不在 extracts.json 里直接补开关坐标：
  switches.json 里的开关点**没有名字**（n 只有 "Open"/"Close"），几张图还只有一个点
  （bigmap 全图 1 个）。把某个撤离点硬绑到「最近的开关」上，坐标一错就是错误引导 ——
  玩家按图走反方向。所以这里只做**确定能确定的那一半**：从 need 文案里认出这个出口
  需要拉闸/通电，把原文带出来；「闸在哪」继续交给「开关」图层自己画。

判据（宁可漏，不可错）：
  命中 = 文案里出现 拉闸 / 电闸 / 合闸 / 通电 / 打开电闸 / 开电闸 / 闸门开关
  排除 = 同一句里只提到 钥匙 / 卢布 / 信号 / 纸条 / 冰镐 / 绳索 / 绿烟 / 背包 / 合作 / 分钟
         （那些是别的条件，不是开关）

用法：python tools/gen-extract-switchneed.py
产物：extract-switchneed.json
  {"updated":"YYYY-MM-DD","maps":{"<mapId>":{"<出口名>":["原文句子", …]}}}
"""
import json
import os
import re
import sys
import io
import datetime

sys.stdout = io.TextIOWrapper(sys.stdout.buffer, encoding='utf-8', errors='replace')
ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))

HIT = re.compile(r'拉闸|电闸|合闸|通电|闸门|电力')
MISS = re.compile(r'钥匙|卢布|信号|纸条|冰镐|绳索|绿烟|背包|合作|分钟|时间')


def main():
    with open(os.path.join(ROOT, 'extracts.json'), encoding='utf-8') as f:
        data = json.load(f)

    out = {}
    total = 0
    for map_id, pins in data.items():
        for p in (pins or []):
            hits = []
            for line in (p.get('need') or []):
                if not isinstance(line, str):
                    continue
                if HIT.search(line) and not MISS.search(line):
                    hits.append(line)
            if not hits:
                continue
            name = p.get('name') or ''
            if not name:
                continue
            out.setdefault(map_id, {}).setdefault(name, [])
            for h in hits:
                if h not in out[map_id][name]:
                    out[map_id][name].append(h)
            total += 1

    doc = {
        'updated': datetime.date.today().isoformat(),
        'maps': out,
    }
    path = os.path.join(ROOT, 'extract-switchneed.json')
    with open(path, 'w', encoding='utf-8') as f:
        json.dump(doc, f, ensure_ascii=False, separators=(',', ':'))
    print('命中出口 %d 个，涉及 %d 张图，%d 字节'
          % (total, len(out), os.path.getsize(path)))
    for map_id, exits in out.items():
        print(' ', map_id)
        for name, lines in exits.items():
            print('   -', name, '|', lines[0])


if __name__ == '__main__':
    main()
