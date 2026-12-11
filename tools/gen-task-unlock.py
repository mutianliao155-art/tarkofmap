#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""生成 task-unlock.json：任务的商人好感 / 声望解锁门槛。

为什么要单独一个文件：
  tasks.json（我们自己的）里没有商人门槛字段；滢汐的 task-limits.json 的 notes
  只有 23 条「Fence 好感 -1 解锁」这种 anecdote，不是结构化门槛。
  tarkov.dev 的 tasks 端点带 traderRequirements（requirementType=level / reputation），
  正好是游戏里「该商人 XX 好感 3 级才能接」那句话，直接搬过来。

用法：
  python tools/gen-task-unlock.py                 # 现抓 json.tarkov.dev
  python tools/gen-task-unlock.py --cache _probe/td-tasks-zh.json _probe/td-traders-zh.json

产物：task-unlock.json
  {"updated":"YYYY-MM-DD","source":"json.tarkov.dev","tasks":{
      "<taskId>":[{"t":"level","tr":"医生","op":">=","v":3,"txt":"医生 好感 >= 3 级"}]}}
"""
import json
import os
import sys
import io
import argparse
import datetime
import urllib.request

sys.stdout = io.TextIOWrapper(sys.stdout.buffer, encoding='utf-8', errors='replace')

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))

# 与 update.go 的 traderNames 保持一致：normalizedName -> 我们的中文名
ZH = {
    "prapor": "普拉波", "therapist": "医生", "fence": "黑市商人 Fence", "skier": "滑雪者",
    "peacekeeper": "和事佬", "mechanic": "技工", "ragman": "收破烂的", "jaeger": "猎人",
    "lightkeeper": "灯塔看守人", "taran": "塔兰", "radio-station": "广播站",
    "btr-driver": "BTR 司机", "ref": "Ref", "mr-kerman": "克曼先生", "voevoda": "沃耶沃达",
}
URL_TASKS = 'https://json.tarkov.dev/regular/tasks?lang=zh'
URL_TRADERS = 'https://json.tarkov.dev/regular/traders?lang=zh'


def fetch(url, path):
    if path and os.path.exists(path):
        with open(path, encoding='utf-8') as f:
            return json.load(f)
    req = urllib.request.Request(url, headers={'User-Agent': 'tarkovmap/1.0'})
    with urllib.request.urlopen(req, timeout=60) as resp:
        raw = resp.read()
    doc = json.loads(raw.decode('utf-8', 'replace'))
    if path:
        os.makedirs(os.path.dirname(path) or '.', exist_ok=True)
        with open(path, 'wb') as f:
            f.write(raw)
    return doc


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--cache', nargs=2, metavar=('TASKS', 'TRADERS'),
                    help='复用已下载的两个 json（tasks / traders）')
    args = ap.parse_args()
    cache_t = cache_r = None
    if args.cache:
        cache_t = args.cache[0] if os.path.isabs(args.cache[0]) else os.path.join(ROOT, args.cache[0])
        cache_r = args.cache[1] if os.path.isabs(args.cache[1]) else os.path.join(ROOT, args.cache[1])

    tasks = fetch(URL_TASKS, cache_t)['data']['tasks']
    traders = fetch(URL_TRADERS, cache_r)['data']

    out = {}
    kinds = {}
    for tid, t in tasks.items():
        rows = []
        for q in (t.get('traderRequirements') or []):
            tr = traders.get(q.get('trader') or '') or {}
            nn = (tr.get('normalizedName') or '').lower()
            name = ZH.get(nn) or nn or (q.get('trader') or '')
            typ = q.get('requirementType') or ''
            val = q.get('value')
            op = q.get('compareMethod') or '>='
            if typ == 'level':
                txt = '%s 好感 %s %s 级' % (name, op, val)
            elif typ == 'reputation':
                txt = '%s 声望 %s %s' % (name, op, val)
            else:
                txt = '%s %s %s' % (name, typ, val)
            rows.append({'t': typ, 'tr': name, 'op': op, 'v': val, 'txt': txt})
            kinds[typ] = kinds.get(typ, 0) + 1
        if rows:
            out[tid] = rows

    doc = {
        'updated': datetime.date.today().isoformat(),
        'source': 'json.tarkov.dev traderRequirements',
        'tasks': out,
    }
    path = os.path.join(ROOT, 'task-unlock.json')
    with open(path, 'w', encoding='utf-8') as f:
        json.dump(doc, f, ensure_ascii=False, separators=(',', ':'))
    print('任务数 %d，带门槛 %d，明细 %s，%d 字节'
          % (len(tasks), len(out), kinds, os.path.getsize(path)))
    for tid in list(out)[:3]:
        print(' ', tid, [r['txt'] for r in out[tid]])


if __name__ == '__main__':
    main()
