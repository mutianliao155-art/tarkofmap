# -*- coding: utf-8 -*-
"""用 eftarkov.com 的中文条件描述补 extracts.json 的 need。可重跑（幂等：只填空 need + 两条人工覆盖）。"""
import json, io, sys, re, difflib, shutil, os
sys.stdout = io.TextIOWrapper(sys.stdout.buffer, encoding='utf-8')

SRC = 'dev/sources/eftarkov-exits.json'
DST = 'extracts.json'
LOG = 'dev/reports/eftarkov-fill-log.txt'
THRESH = 0.8

# 人工处置：我们之前错标的
CLEAR = {('sandbox', 'Nakatani地下室楼梯')}
OVERRIDE = {
    ('lighthouse', '装甲列车'): ['剩 20-15 分钟时装甲列车到达（鸣笛两次，停留 7 分钟）'],
}

def norm(s):
    return re.sub(r'[\s（）()\[\]【】·、,，.。\-—_/]', '', s).replace('的', '')

CAT = {'PMC': 'pmc', 'SCAV': 'scav', '转移点': 'shared'}

def lines_of(desc):
    out = []
    for ln in desc.replace('\r\n', '\n').split('\n'):
        ln = re.sub(r'\s+', ' ', ln).strip()
        if not ln: continue
        if len(ln) > 180: ln = ln[:178] + '…'
        if ln not in out: out.append(ln)
    return out

src = json.load(open(SRC, encoding='utf-8'))
ours = json.load(open(DST, encoding='utf-8'))
shutil.copyfile(DST, DST + '.bak-eftarkov')

log = []
filled = []
already = []
conflict = []

for key, S in src.items():
    if not ours.get(key):
        continue
    for row in S['rows']:
        desc = row.get('desc') or ''
        if not desc or desc.startswith('马拉松转移点'):
            continue
        fac = CAT.get(row['cat'], 'shared')
        nt = norm(row['title'])
        best, bs = None, 0.0
        for e in ours[key]:
            ef = e.get('faction') or 'pmc'
            if ef != fac and ef != 'shared':
                continue
            r = difflib.SequenceMatcher(None, nt, norm(e['name'])).ratio()
            if r > bs:
                bs, best = r, e
        if best is None or bs < THRESH:
            continue
        ident = (key, best['name'])
        new = lines_of(desc)
        if ident in CLEAR:
            if best.get('need'):
                log.append(f'CLEAR   {key:14s} {best["name"]}  原 need={best["need"]}')
                best['need'] = []
            continue
        if ident in OVERRIDE:
            log.append(f'OVERRIDE {key:13s} {best["name"]}  原 need={best.get("need")} -> {OVERRIDE[ident]}')
            best['need'] = list(OVERRIDE[ident])
            filled.append((key, best['name'], OVERRIDE[ident]))
            continue
        if not best.get('need'):
            best['need'] = new
            filled.append((key, best['name'], new))
            log.append(f'FILL    {key:14s} {best["name"]:22s} [{fac}] <- {len(new)} 行')
        else:
            already.append((key, best['name'], best['need'], new))
            if norm(''.join(best['need'])) != norm(''.join(new)):
                conflict.append((key, best['name'], best['need'], new))

json.dump(ours, open(DST, 'w', encoding='utf-8'), ensure_ascii=False, separators=(',', ':'))
with open(LOG, 'w', encoding='utf-8') as f:
    f.write('\n'.join(log) + '\n')
    f.write('\n== 已有 need 但源描述不同（未改动，供人工研判）==\n')
    for key, name, have, new in conflict:
        f.write(f'{key:14s} {name}\n    ours: {have}\n    src : {new}\n')

total = sum(len(v) for v in ours.values())
cond = sum(1 for v in ours.values() for e in v if e.get('need'))
print(f'filled={len(filled)} cleared={len(CLEAR)} conflict_kept={len(conflict)} exits={total} conditional={cond}')
print('log ->', LOG)
