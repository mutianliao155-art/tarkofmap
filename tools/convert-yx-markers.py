"""把塔科夫科夫滢汐助手（滢汐整理）的地图点位搬成我们自己的图层数据。

她的点位存 svg 像素坐标，我们存 0..1 归一化坐标，两边都源自 tarkov.dev 的 world 坐标，
所以走 world 中转可以无损换算：
    她的 (x, y) --locator 反解--> world (wx, wz) --maps.json 标定正解--> 我们的 (u, v)

她那边 locator 允许带旋转（xFromZ / yFromX），所以用 2x2 线性方程组解，不写死海关那组常数。

用法：python tools/convert-yx-markers.py
输出：yx-markers.json（{mapID: [{u, v, c, n, d}]}）+ 控制台统计
"""
import json
import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(HERE)
HER_MAPS = os.path.join('D:\\', 'dsh-work', 'yx-helper', 'app', 'data', 'maps')

# 她的地图 id -> 我们的 mapID
MAP_MAP = {
    'customs': 'bigmap',
    'factory': 'factory',
    'ground-zero': 'sandbox',
    'icebreaker': 'icebreaker',
    'interchange': 'interchange',
    'labs': 'laboratory',
    'labyrinth': 'labyrinth',
    'lighthouse': 'lighthouse',
    'reserve': 'rezervbase',
    'shoreline': 'shoreline',
    'streets': 'tarkovstreets',
    'terminal': 'terminal',
    'woods': 'woods',
}

# 「任务地点」她已经有 721 个，我们自己的任务点图层已经覆盖，默认跳过以免完全重叠
SKIP_CATEGORIES = {'任务地点'}

BOSS_WORDS = ('Killa', 'Reshala', 'Sanitar', 'Tagilla', 'Shturman', 'Glukhar', 'Knight',
              'Kollontay', 'Zryachiy', 'Kaban', 'Wedge', 'Partisan', 'Big Pipe', 'Bird Eye',
              '邪教徒', '黑色军团', '俄军', '狙击手', 'Shadow of Tagilla')


def group_of(cat):
    """把她的几十个分类归成 6 组，前端一个组一个开关。"""
    c = cat or ''
    if '钥匙' in c or '钥匙卡' in c or '刷点' in c:
        return 'key'
    if '文档' in c or '文件' in c or '档案' in c:
        return 'doc'
    if c.upper().startswith('PMC') or c.upper().startswith('SCAV') or c == 'SCAV':
        return 'side'
    for w in BOSS_WORDS:
        if w in c:
            return 'boss'
    if '标注' in c or '地点' in c or '停车' in c or '转移点' in c:
        return 'mark'
    return 'misc'


def solve_world(x, y, loc):
    """从她的 svg 像素反解 world 坐标。"""
    ox = float(loc.get('originX', 0))
    oy = float(loc.get('originY', 0))
    ax = float(loc.get('xFromX', 1))
    az = float(loc.get('xFromZ', 0))
    bx = float(loc.get('yFromX', 0))
    bz = float(loc.get('yFromZ', 1))
    # [ax az][wx]   [x-ox]
    # [bx bz][wz] = [y-oy]
    det = ax * bz - az * bx
    if abs(det) < 1e-12:
        return None
    dx, dy = x - ox, y - oy
    wx = (dx * bz - dy * az) / det
    wz = (ax * dy - bx * dx) / det
    return wx, wz


def main():
    ours_path = os.path.join(ROOT, 'maps.json')
    with open(ours_path, encoding='utf-8-sig') as f:
        ours = json.load(f)

    out = {}
    stats = []
    total_kept = total_skip = total_out = total_area_pts = 0

    for her_id, our_id in MAP_MAP.items():
        src = os.path.join(HER_MAPS, her_id + '.json')
        if not os.path.exists(src):
            stats.append((her_id, our_id, 0, 0, 0, '缺文件'))
            continue
        with open(src, encoding='utf-8') as f:
            doc = json.load(f)
        cal = ours.get(our_id)
        if not cal:
            stats.append((her_id, our_id, 0, 0, 0, '我们没这张图'))
            continue
        loc = doc.get('locator') or {}
        if not loc:
            stats.append((her_id, our_id, 0, 0, 0, '她没有 locator'))
            continue

        # 我们的标定一律是六系数仿射（地图被旋转过，A/E 可以接近 0，B/D 才是主轴）：
        #   u = wx*A + wz*B + C     v = wx*D + wz*E + F
        # 老图只写 X0/Z0/X1/Z1 的，先化成同一组系数。
        try:
            if 'A' in cal:
                a = float(cal['A'])
                b = float(cal.get('B') or 0)
                cc = float(cal['C'])
                d = float(cal.get('D') or 0)
                e = float(cal['E'])
                f_ = float(cal['F'])
            else:
                x0 = float(cal['X0'])
                z0 = float(cal['Z0'])
                x1 = float(cal['X1'])
                z1 = float(cal['Z1'])
                if abs(x1 - x0) < 1e-9 or abs(z1 - z0) < 1e-9:
                    stats.append((her_id, our_id, 0, 0, 0, '标定退化'))
                    continue
                a, b, cc = 1.0 / (x1 - x0), 0.0, -x0 / (x1 - x0)
                d, e, f_ = 0.0, 1.0 / (z1 - z0), -z0 / (z1 - z0)
        except (KeyError, ValueError, TypeError):
            stats.append((her_id, our_id, 0, 0, 0, '标定缺字段'))
            continue
        if abs(a) + abs(b) < 1e-12 or abs(d) + abs(e) < 1e-12:
            stats.append((her_id, our_id, 0, 0, 0, '标定退化'))
            continue

        kept = []
        skip = outn = area_pts = 0
        for m in doc.get('markers') or []:
            cat = (m.get('category') or '').strip()
            if cat in SKIP_CATEGORIES:
                skip += 1
                continue
            if m.get('type') == 'area':
                # 区域标注是多边形，逐点转换，前端画成折线
                pts = m.get('areaPoints') or []
                conv = []
                bad = False
                for pt in pts:
                    px = pt.get('x') if isinstance(pt, dict) else None
                    py = pt.get('y') if isinstance(pt, dict) else None
                    if px is None or py is None:
                        bad = True
                        break
                    w = solve_world(float(px), float(py), loc)
                    if not w:
                        bad = True
                        break
                    u = w[0] * a + w[1] * b + cc
                    v = w[0] * d + w[1] * e + f_
                    if not (-0.02 <= u <= 1.02 and -0.02 <= v <= 1.02):
                        bad = True
                        break
                    conv.append([round(u, 5), round(v, 5)])
                if bad or len(conv) < 2:
                    outn += 1
                    continue
                area_pts += 1
                kept.append({'t': 'a', 'c': cat, 'g': group_of(cat), 'n': m.get('title') or '', 'p': conv})
                continue

            x = m.get('x')
            y = m.get('y')
            if x is None or y is None:
                outn += 1
                continue
            w = solve_world(float(x), float(y), loc)
            if not w:
                outn += 1
                continue
            u = w[0] * a + w[1] * b + cc
            v = w[0] * d + w[1] * e + f_
            if not (-0.02 <= u <= 1.02 and -0.02 <= v <= 1.02):
                outn += 1
                continue
            item = {'u': round(u, 5), 'v': round(v, 5), 'c': cat, 'g': group_of(cat), 'n': m.get('title') or ''}
            desc = (m.get('description') or '').strip()
            if desc:
                item['d'] = desc[:180]
            kept.append(item)

        if kept:
            out[our_id] = kept
        total_kept += len(kept)
        total_skip += skip
        total_out += outn
        total_area_pts += area_pts
        stats.append((her_id, our_id, len(kept), skip, outn, ''))

    dst = os.path.join(ROOT, 'yx-markers.json')
    with open(dst, 'w', encoding='utf-8') as f:
        json.dump(out, f, ensure_ascii=False, separators=(',', ':'))

    print('%-14s %-14s %6s %6s %6s %s' % ('她的图', '我们的', '保留', '跳过', '越界', '备注'))
    for row in stats:
        print('%-14s %-14s %6d %6d %6d %s' % row)
    print('-' * 60)
    print('合计保留 %d 个（其中区域 %d 个），跳过任务地点 %d 个，越界丢弃 %d 个'
          % (total_kept, total_area_pts, total_skip, total_out))
    print('输出 %s（%d KB）' % (dst, os.path.getsize(dst) // 1024))

    cats = {}
    for rows in out.values():
        for it in rows:
            cats[it['c'] or '(无)'] = cats.get(it['c'] or '(无)', 0) + 1
    print('\n分类分布（前 26）：')
    for name, n in sorted(cats.items(), key=lambda kv: -kv[1])[:26]:
        print('  %-18s %d' % (name, n))


if __name__ == '__main__':
    sys.exit(main())