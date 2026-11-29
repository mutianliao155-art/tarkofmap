#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""把滢汐助手的任务树 + 任务详情搬到本程序目录。

源（二选一，脚本自动挑）：
  1) 新版安装包 zip：D:\\Users\\XOS\\Downloads\\*1.0.7*.zip
  2) 已解开的目录：D:\\dsh-work\\yx-helper\\app\\data

源文件：
  tree-custom.default.pvp.json  树布局（坐标/连线/区块）
  tasks.json                    873 条任务基础信息
  task-overrides.json           人工补充（攻略/需求行/视频/奖励/解锁条件/富文本）
  task-guides.json              图文攻略（对白/步骤/配图）
  stories.json                  剧情线

产物（程序目录）：
  yx-tree.json     树布局 + 卡片简信息
  yx-tasks.json    任务详情
  guide-images\\    攻略配图缩略图（宽 640 webp）

用法：
  python tools/convert-yx-tasks.py                 # 全量
  python tools/convert-yx-tasks.py --limit 30      # 只转前 30 张图
  python tools/convert-yx-tasks.py --no-images     # 跳过图片
  python tools/convert-yx-tasks.py --src PATH      # 指定 zip 或 data 目录
"""
import json
import os
import sys
import io
import glob
import zipfile
import argparse

sys.stdout = io.TextIOWrapper(sys.stdout.buffer, encoding='utf-8', errors='replace')

SRC_DIR = r'D:\dsh-work\yx-helper\app\data'
DST = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
IMG_SUBS = ('guide', 'task', 'season')


class Source:
    """统一读 zip 或目录。"""

    def __init__(self, path):
        self.path = path
        self.zip = None
        if path.lower().endswith('.zip'):
            self.zip = zipfile.ZipFile(path)
        self.kind = 'zip' if self.zip else 'dir'

    def json(self, name):
        if self.zip:
            return json.loads(self.zip.read('app/data/' + name).decode('utf-8', 'replace'))
        with open(os.path.join(self.path, name), encoding='utf-8') as f:
            return json.load(f)

    def image(self, name):
        """按名字在各图片子目录里找，返回 (BytesIO, sub) 或 (None, None)。"""
        if not name:
            return None, None
        if self.zip:
            for sub in IMG_SUBS:
                p = 'app/data/images/%s/%s' % (sub, name)
                try:
                    return io.BytesIO(self.zip.read(p)), sub
                except KeyError:
                    continue
            return None, None
        for sub in IMG_SUBS:
            sp = os.path.join(self.path, 'images', sub, name)
            if os.path.exists(sp):
                with open(sp, 'rb') as f:
                    return io.BytesIO(f.read()), sub
        return None, None


def pick_source(explicit=''):
    if explicit:
        return Source(explicit)
    cands = sorted(glob.glob(r'D:\Users\XOS\Downloads\*.zip'))
    cands = [p for p in cands if '1.0.7' in p or '1.0.8' in p]
    if cands:
        return Source(cands[-1])
    return Source(SRC_DIR)


def icon_name(path):
    if not path:
        return ''
    return os.path.basename(path)


def num(v, default=0):
    try:
        return int(round(float(v)))
    except (TypeError, ValueError):
        return default


def convert_tree(src, tasks_by_id):
    t = src.json('tree-custom.default.pvp.json')
    cards = {}
    positions = t.get('taskPositions') or {}
    for tid, pos in positions.items():
        if not isinstance(pos, dict):
            continue
        base = tasks_by_id.get(tid) or {}
        cards[tid] = {
            'x': num(pos.get('left')),
            'y': num(pos.get('top')),
            't': base.get('name') or tid,
            'tr': base.get('trader') or '',
            'm': base.get('map') or '',
            'lv': base.get('level') or '',
            'c': base.get('category') or '',
        }

    links = []
    for l in (t.get('links') or []):
        if not isinstance(l, list) or len(l) < 2:
            continue
        side = l[2] if len(l) > 2 else 'right'
        links.append([l[0], l[1], side])

    junctions = {}
    for j in (t.get('junctions') or []):
        if isinstance(j, dict) and j.get('id'):
            junctions[j['id']] = [num(j.get('x')), num(j.get('y'))]

    notes = []
    for n in (t.get('nodes') or []):
        notes.append({
            'x': num(n.get('x')), 'y': num(n.get('y')),
            'w': num(n.get('w'), 260), 'h': num(n.get('h'), 44),
            'title': n.get('title') or '',
        })

    def rect_map(src_map):
        out = {}
        for k, v in (src_map or {}).items():
            if isinstance(v, dict):
                out[k] = [num(v.get('left')), num(v.get('top')), num(v.get('width')), num(v.get('height'))]
        return out

    headers = {}
    for k, v in (t.get('headPositions') or {}).items():
        if isinstance(v, dict):
            headers[k] = [num(v.get('left')), num(v.get('top'))]

    xs, ys, xe, ye = [], [], [], []
    for c in cards.values():
        xs.append(c['x']); ys.append(c['y'])
        xe.append(c['x'] + 260); ye.append(c['y'] + 278)
    frames = rect_map(t.get('frameRects'))
    for r in frames.values():
        xs.append(r[0]); ys.append(r[1]); xe.append(r[0] + r[2]); ye.append(r[1] + r[3])
    for r in rect_map(t.get('sectionRects')).values():
        xs.append(r[0]); ys.append(r[1]); xe.append(r[0] + r[2]); ye.append(r[1] + r[3])
    for n in notes:
        xs.append(n['x']); ys.append(n['y']); xe.append(n['x'] + n['w']); ye.append(n['y'] + n['h'])
    bounds = [min(xs or [0]), min(ys or [0]), max(xe or [1000]), max(ye or [1000])]

    return {
        'bounds': bounds,
        'cards': cards,
        'links': links,
        'junctions': junctions,
        'notes': notes,
        'headers': headers,
        'frames': frames,
        'sections': rect_map(t.get('sectionRects')),
        'hiddenLines': t.get('hiddenLines') or [],
        'hiddenSections': t.get('hiddenSections') or [],
        'hiddenJunctions': t.get('hiddenJunctions') or [],
        'originX': num(t.get('originX')),
    }


def conv_rewards(r):
    """奖励：声望/经验/金钱/物品/其它。"""
    if not isinstance(r, dict):
        return None
    out = {}
    rep = []
    for x in (r.get('reputation') or []):
        if isinstance(x, dict):
            rep.append({'t': x.get('trader') or x.get('name') or '', 'v': x.get('value') or x.get('amount') or 0})
        else:
            rep.append({'t': '', 'v': x})
    if rep:
        out['rp'] = rep
    if num(r.get('exp')):
        out['exp'] = num(r.get('exp'))
    if num(r.get('money')):
        out['mn'] = num(r.get('money'))
        out['cur'] = r.get('moneyCurrency') or 'RUB'
    items = []
    for x in (r.get('items') or []):
        if isinstance(x, dict):
            items.append({'n': x.get('name') or '', 'c': x.get('count') or x.get('qty') or 0,
                          'ic': icon_name(x.get('icon')), 'k': x.get('kind') or ''})
        elif x:
            items.append({'n': str(x), 'c': 0, 'ic': '', 'k': ''})
    if items:
        out['it'] = items
    other = [str(x) for x in (r.get('other') or []) if x]
    if other:
        out['ot'] = other
    return out or None


def conv_rich(lt):
    """locationTexts：段落 + 内联物品 + 「需要携带」提示（1.0.7 新增）。"""
    if not isinstance(lt, dict):
        return None
    out = []
    for key in sorted(lt.keys(), key=lambda k: (len(str(k)), str(k))):
        seg = lt[key] or {}
        parts = seg.get('parts') or []
        line = []
        for p in parts:
            if not isinstance(p, dict):
                continue
            if p.get('t') == 'item':
                it = p.get('item') or {}
                line.append({'k': 'i', 'n': it.get('name') or '', 's': it.get('short') or '',
                             'ic': icon_name(it.get('icon')), 'c': it.get('count') or 0,
                             'id': it.get('id') or ''})
            else:
                line.append({'k': 't', 'v': p.get('v') or ''})
        if not line:
            continue
        entry = {'p': line}
        tx = seg.get('text')
        if tx:
            entry['tx'] = tx
        carry = [str(x) for x in (seg.get('carry') or []) if x]
        if carry:
            entry['cy'] = carry
        out.append(entry)
    return out or None


def convert_tasks(src):
    tasks = src.json('tasks.json')
    ov = (src.json('task-overrides.json').get('tasks') or {})
    guides = src.json('task-guides.json')

    out = {}
    for t in (tasks.get('tasks') or []):
        tid = t.get('id')
        if not tid:
            continue
        item = {
            'n': t.get('name') or '',
            'e': t.get('en') or '',
            'tr': t.get('trader') or '',
            'm': t.get('map') or '',
            'lv': t.get('level') or '',
            'c': t.get('category') or '',
            'd': t.get('desc') or '',
            'h': t.get('hint') or '',
            'ob': [o for o in (t.get('objectives') or []) if isinstance(o, str)],
            'pre': [p for p in (t.get('prereqIds') or []) if p],
            'sv': t.get('servers') or [],
        }
        if t.get('daily'):
            item['daily'] = 1
        if t.get('killOnly'):
            item['killOnly'] = 1
        if t.get('killCount'):
            item['killCount'] = t.get('killCount')

        o = ov.get(tid)
        if o:
            if o.get('name'):
                item['n'] = o['name']
            if o.get('desc'):
                item['d'] = o['desc']
            if o.get('objectives'):
                item['ob'] = [x for x in o['objectives'] if isinstance(x, str)]
            if o.get('attention'):
                item['att'] = [x for x in o['attention'] if x]
            if o.get('special'):
                item['sp'] = [{'k': s.get('kind'), 'l': s.get('label'), 'd': s.get('detail')} for s in o['special'] if isinstance(s, dict)]
            if o.get('images'):
                item['img'] = [img_name for img_name in (icon_name(x if isinstance(x, str) else (x.get('src') or '')) for x in o['images']) if img_name]
            if o.get('video'):
                item['vid'] = o['video']
            if o.get('fields'):
                item['fl'] = [{'l': f.get('label') or f.get('name') or '', 'v': f.get('value') or f.get('text') or ''} for f in o['fields'] if isinstance(f, dict)]
            need_hidden = set(o.get('needHidden') or [])
            if o.get('needRows'):
                rows = []
                for r in o['needRows']:
                    if not isinstance(r, dict):
                        continue
                    rows.append({
                        'id': r.get('id') or '',
                        'k': r.get('kind') or '',
                        'n': r.get('name') or '',
                        's': r.get('short') or '',
                        'ic': icon_name(r.get('icon')),
                        'ct': r.get('category') or '',
                        'c': r.get('count') or 0,
                        'pre': r.get('pre') or '',
                        'post': r.get('post') or '',
                    })
                item['need'] = rows
            if need_hidden:
                item['nh'] = sorted(need_hidden)
            if o.get('killRows'):
                item['kill'] = [{'n': r.get('name') or r.get('target') or '', 'c': r.get('count') or 0} for r in o['killRows'] if isinstance(r, dict)]
            if o.get('locationRows'):
                item['loc'] = [{'n': r.get('name') or r.get('map') or '', 'd': r.get('desc') or r.get('detail') or ''} for r in o['locationRows'] if isinstance(r, dict)]
            if o.get('relatedRows'):
                item['rel'] = [{'n': r.get('name') or '', 's': r.get('short') or '', 'ic': icon_name(r.get('icon')), 'ct': r.get('category') or '', 'c': r.get('count') or 0} for r in o['relatedRows'] if isinstance(r, dict)]
            rw = conv_rewards(o.get('rewards'))
            if rw:
                item['rw'] = rw
            if o.get('unlockConditions'):
                uc = []
                for x in o['unlockConditions']:
                    if isinstance(x, dict):
                        uc.append({'k': x.get('kind') or '', 'l': x.get('label') or '', 'd': x.get('detail') or x.get('value') or '', 't': x.get('trader') or ''})
                if uc:
                    item['uc'] = uc
            rt = conv_rich(o.get('locationTexts'))
            if rt:
                item['rt'] = rt
            if isinstance(o.get('maps'), list) and len(o['maps']) > 1:
                item['mm'] = o['maps']
            blk = o.get('block')
            if isinstance(blk, dict) and blk:
                item['blk'] = blk
            g = o.get('guide')
            if isinstance(g, dict):
                gs = []
                for s in (g.get('objectives') or []):
                    if isinstance(s, dict):
                        gs.append({'t': s.get('text') or '', 'd': s.get('desc') or '',
                                   'i': [icon_name(x) for x in (s.get('images') or []) if x]})
                if gs:
                    item['og'] = gs

        g = guides.get(tid)
        if g:
            if g.get('dialogue'):
                item['dlg'] = g['dialogue']
            if g.get('keys'):
                item['keys'] = [k for k in g['keys'] if k]
            if g.get('items'):
                item['gitems'] = [k for k in g['items'] if k]
            if g.get('poster'):
                item['poster'] = icon_name(g['poster'])
            if g.get('objectives'):
                steps = []
                for s in g['objectives']:
                    if not isinstance(s, dict):
                        continue
                    steps.append({
                        't': s.get('text') or '',
                        'm': s.get('map') or '',
                        'd': s.get('desc') or '',
                        'i': [icon_name(x) for x in (s.get('images') or []) if x],
                    })
                item['go'] = steps

        out[tid] = item
    return out


def convert_stories(src):
    s = src.json('stories.json')
    out = []
    for sl in (s.get('storylines') or []):
        out.append({
            'n': sl.get('name') or '',
            'cv': icon_name(sl.get('cover')),
            'ob': [{
                't': o.get('title') or '',
                'g': o.get('guide') or '',
                'i': [icon_name(x) for x in (o.get('images') or []) if x],
                'm': o.get('maps') or [],
                'r': o.get('requirements') or {},
            } for o in (sl.get('objectives') or [])],
        })
    return out


def copy_images(src, names, width, quality, limit=0):
    from PIL import Image
    dst_dir = os.path.join(DST, 'guide-images')
    os.makedirs(dst_dir, exist_ok=True)
    todo = sorted(n for n in names if n)
    if limit:
        todo = todo[:limit]
    total = 0
    done = 0
    missing = 0
    for i, name in enumerate(todo):
        dp = os.path.join(dst_dir, name)
        if os.path.exists(dp) and os.path.getsize(dp) > 0:
            total += os.path.getsize(dp)
            done += 1
            continue
        buf, sub = src.image(name)
        if not buf:
            missing += 1
            continue
        try:
            im = Image.open(buf)
            if im.width > width:
                h = int(round(im.height * width / im.width))
                im = im.resize((width, h), Image.LANCZOS)
            if im.mode not in ('RGB', 'RGBA'):
                im = im.convert('RGB')
            im.save(dp, 'WEBP', quality=quality, method=6)
            total += os.path.getsize(dp)
            done += 1
        except Exception as exc:  # noqa: BLE001
            print('  跳过', name, exc)
        if (i + 1) % 300 == 0:
            print(f'  ...{i + 1}/{len(todo)}  {total / 1024 / 1024:.1f} MB')
    print(f'  图片: {done} 张 / {total / 1024 / 1024:.1f} MB（缺 {missing}，宽 {width}, q{quality}）')
    return done, total


def collect_images(tasks, stories):
    names = set()
    for t in tasks.values():
        for im in (t.get('img') or []):
            if im:
                names.add(im)
        if t.get('poster'):
            names.add(t['poster'])
        for s in (t.get('go') or []):
            for im in (s.get('i') or []):
                if im:
                    names.add(im)
        for s in (t.get('og') or []):
            for im in (s.get('i') or []):
                if im:
                    names.add(im)
    for sl in stories:
        if sl.get('cv'):
            names.add(sl['cv'])
        for o in (sl.get('ob') or []):
            for im in (o.get('i') or []):
                if im:
                    names.add(im)
    return names


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--limit', type=int, default=0)
    ap.add_argument('--width', type=int, default=640)
    ap.add_argument('--quality', type=int, default=72)
    ap.add_argument('--no-images', action='store_true')
    ap.add_argument('--src', default='')
    args = ap.parse_args()

    src = pick_source(args.src)
    print('源:', src.path or src.kind, '(', src.kind, ')')

    base_tasks = {t['id']: t for t in src.json('tasks.json').get('tasks') or [] if t.get('id')}
    print('tasks.json:', len(base_tasks))

    tree = convert_tree(src, base_tasks)
    tree_path = os.path.join(DST, 'yx-tree.json')
    with open(tree_path, 'w', encoding='utf-8') as f:
        json.dump(tree, f, ensure_ascii=False, separators=(',', ':'))
    print(f'yx-tree.json: {len(tree["cards"])} 卡片, {len(tree["links"])} 连线, {len(tree["frames"])} 区块框, '
          f'{os.path.getsize(tree_path) / 1024:.0f} KB')

    tasks = convert_tasks(src)
    stories = convert_stories(src)
    payload = {'updated': src.json('tasks.json').get('fetchedAt') or '', 'tasks': tasks, 'stories': stories}
    tasks_path = os.path.join(DST, 'yx-tasks.json')
    with open(tasks_path, 'w', encoding='utf-8') as f:
        json.dump(payload, f, ensure_ascii=False, separators=(',', ':'))
    print(f'yx-tasks.json: {len(tasks)} 任务 / {len(stories)} 剧情, {os.path.getsize(tasks_path) / 1024 / 1024:.2f} MB')

    stats = {
        'go 攻略步骤': sum(1 for t in tasks.values() if t.get('go')),
        'og 补充攻略': sum(1 for t in tasks.values() if t.get('og')),
        'rw 奖励': sum(1 for t in tasks.values() if t.get('rw')),
        'uc 解锁条件': sum(1 for t in tasks.values() if t.get('uc')),
        'rt 富文本': sum(1 for t in tasks.values() if t.get('rt')),
        'need 上交/携带': sum(1 for t in tasks.values() if t.get('need')),
        'mm 多地图': sum(1 for t in tasks.values() if t.get('mm')),
    }
    print('  字段覆盖:', ', '.join(f'{k} {v}' for k, v in stats.items()))

    if not args.no_images:
        names = collect_images(tasks, stories)
        print('引用配图:', len(names), '张')
        copy_images(src, names, args.width, args.quality, args.limit)


if __name__ == '__main__':
    main()