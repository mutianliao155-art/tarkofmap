#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""核对 task-unlock.json 的任务 id 是否落在 yx-tasks.json / tasks.json 里。

task-unlock 的 key 是 tarkov.dev 的任务 id（24 位 hex）；yx-tasks.json 使用第三方数据源的
任务表，如果它的 key 是同一套 id，前端 task-tree.js 才能直接 unlock[tid] 取到。
"""
import json
import os
import sys
import io

sys.stdout = io.TextIOWrapper(sys.stdout.buffer, encoding='utf-8', errors='replace')
ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def load(name, key=None):
    with open(os.path.join(ROOT, name), encoding='utf-8') as f:
        doc = json.load(f)
    return doc[key] if key else doc


ul = load('task-unlock.json')['tasks']
yx = load('yx-tasks.json')['tasks']
ts = load('tasks.json')
ts_ids = {t['id'] for t in (ts if isinstance(ts, list) else ts.get('tasks', []))}

yk = set(yx)
uk = set(ul)
print('task-unlock   :', len(uk))
print('yx-tasks      :', len(yk), '  交集:', len(uk & yk))
print('tasks.json    :', len(ts_ids), '  交集:', len(uk & ts_ids))
miss = sorted(uk - yk)[:5]
print('yx 里缺的样例  :', miss)
samp = sorted(yk)[:3]
print('yx 的 key 样例 :', samp, [yx[s].get('n') for s in samp])
