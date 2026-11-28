# -*- coding: utf-8 -*-
"""把 eftarkov 的补充细节追加到已有 need 后面（跳过与已有条件同义的模板行）。可重跑。"""
import json, io, sys, re, difflib, shutil
sys.stdout = io.TextIOWrapper(sys.stdout.buffer, encoding='utf-8')

SRC = 'dev/sources/eftarkov-exits.json'
DST = 'extracts.json'
LOG = 'dev/reports/eftarkov-enrich-log.txt'
TEMPLATE = [
    r'^合作撤离点需要 PMC \+ SCAV 一起撤离$',
    r'^隐藏撤离点，需要有专属撤离纸条才能激活使用$',
    r'^信号棒撤离点，需要在信号区域打绿色信号棒撤离$',
    r'黑车(不是|是)百分百刷新，需要上交卢布撤离$',
]

def norm(s):
    return re.sub(r'[\s（）()\[\]【】·、,，.。\-—_/]', '', s).replace('的', '')

def bigrams(s):
    s = norm(s)
    return {s[i:i+2] for i in range(len(s) - 1)}

CAT = {'PMC': 'pmc', 'SCAV': 'scav', '转移点': 'shared'}

src = json.load(open(SRC, encoding='utf-8'))
ours = json.load(open(DST, encoding='utf-8'))
shutil.copyfile(DST, DST + '.bak-enrich')

log = []
changed = 0
for key, S in src.items():
    if not ours.get(key):
        continue
    for row in S['rows']:
        desc = (row.get('desc') or '').replace('\r\n', '\n')
        if not desc or desc.startswith('马拉松转移点'):
            continue
        fac = CAT.get(row['cat'], 'shared')
        nt = norm(row['title'])
        best, bs = None, 0.0
        for e in ours[key]:
            ef = e.get('faction') or 'pmc'
            if ef not in (fac, 'shared'):
                continue
            r = difflib.SequenceMatcher(None, nt, norm(e['name'])).ratio()
            if r > bs:
                bs, best = r, e
        if best is None or bs < 0.8:
            continue
        have = best.get('need') or []
        if not have:
            continue  # 空条件交给 eftarkov_fill.py
        token = set()
        for ln in have:
            token |= bigrams(ln)
        added = []
        for raw in desc.split('\n'):
            ln = re.sub(r'\s+', ' ', raw).strip()
            if not ln:
                continue
            if any(re.search(p, ln) for p in TEMPLATE):
                continue
            g = bigrams(ln)
            if g and len(g & token) / len(g) >= 0.45:
                continue
            if any(difflib.SequenceMatcher(None, norm(ln), norm(h)).ratio() >= 0.62 for h in have):
                continue
            if len(ln) > 180:
                ln = ln[:178] + '…'
            if ln in have or ln in added:
                continue
            added.append(ln)
            token |= g
        if added:
            best['need'] = list(have) + added
            changed += 1
            log.append(f'ENRICH {key:14s} {best["name"]}\n    + ' + '\n    + '.join(added))

json.dump(ours, open(DST, 'w', encoding='utf-8'), ensure_ascii=False, separators=(',', ':'))
open(LOG, 'w', encoding='utf-8').write('\n'.join(log) + '\n')
print('enriched entries', changed, 'exits', sum(len(v) for v in ours.values()),
      'conditional', sum(1 for v in ours.values() for e in v if e.get('need')))
print(log[0] if log else '(none)')
