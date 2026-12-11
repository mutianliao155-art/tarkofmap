# -*- coding: utf-8 -*-
"""从 eftarkov（中文 Wiki）抓任务的攻略：目标下挂的做法提示、钥匙需求、物品收集、奖励。

产出 task-guides.json：{ "任务id": { name, trader, intro, unlock, goals:[{text, tip, imgs, map}],
keys:[], items:[{name,kind}], rewards:[], dialogue } }

用法：
  python tools/fetch-eftarkov-guides.py --dir "C:\\...\\塔科夫地图"            # 全量，已有的跳过
  python tools/fetch-eftarkov-guides.py --dir .  --limit 10 --sleep 0.4
"""
import io
import json
import os
import re
import sys
import time
import urllib.request

BASE = 'https://www.eftarkov.com/task/'
UA = ('Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 '
      '(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36')


def fetch(url, timeout=30, retry=3):
    last = None
    for i in range(retry):
        try:
            req = urllib.request.Request(url, headers={
                'User-Agent': UA,
                'Accept': 'text/html,application/xhtml+xml',
                'Accept-Language': 'zh-CN,zh;q=0.9',
            })
            with urllib.request.urlopen(req, timeout=timeout) as r:
                raw = r.read()
            return raw.decode('utf-8', 'replace')
        except Exception as e:  # noqa: BLE001
            last = e
            time.sleep(1.5 * (i + 1))
    raise last


def strip_tags(s):
    s = re.sub(r'<script[\s\S]*?</script>', ' ', s)
    s = re.sub(r'<style[\s\S]*?</style>', ' ', s)
    s = re.sub(r'<br\s*/?>', ' ', s)
    s = re.sub(r'<[^>]+>', ' ', s)
    s = (s.replace('&nbsp;', ' ').replace('&amp;', '&').replace('&lt;', '<')
         .replace('&gt;', '>').replace('&quot;', '"').replace('&#39;', "'"))
    return re.sub(r'\s+', ' ', s).strip()


def cut(html, start_pat, end_pat='</section>'):
    m = re.search(start_pat, html)
    if not m:
        return ''
    i = m.end()
    j = html.find(end_pat, i)
    return html[i:] if j < 0 else html[i:j]


def parse(html):
    out = {}

    # 任务名
    m = re.search(r'<h1[^>]*>([\s\S]*?)</h1>', html)
    if m:
        out['name'] = strip_tags(m.group(1))

    # 简介：用 meta description（正文里任务委托段落没有稳定 class）
    m = re.search(r'<meta name="description" content="([^"]*)"', html)
    if m:
        intro = strip_tags(m.group(1)).replace('...', '').strip()
        if intro:
            out['intro'] = intro

    # 解锁条件：只认「完成 … 解锁本任务」/「等级 N+」，不要把委托正文尾巴带进来
    plain = strip_tags(html)
    m = re.search(r'(完成[^。！？<>]{1,40}?解锁本任务|等级\s*\d+\s*\+)', plain)
    if m:
        out['unlock'] = m.group(1).strip()

    # 目标卡片：每条目标一个 article，提示挂在 .task-og-desc，攻略图挂在 .task-og-images
    goals = []
    sec = cut(html, r'<section class="task-og-section">')
    for art in re.findall(r'<article class="task-og-card"[\s\S]*?</article>', sec):
        g = {}
        m = re.search(r'class="task-og-name">([\s\S]*?)</div>', art)
        if not m:
            continue
        g['text'] = strip_tags(m.group(1))
        m = re.search(r'class="task-og-desc">([\s\S]*?)</div>', art)
        if m:
            tip = strip_tags(m.group(1))
            if tip:
                g['tip'] = tip
        imgs = re.findall(r'<img src="(/uploads/infoImg/[^"]+)"', art)
        if imgs:
            g['imgs'] = ['https://www.eftarkov.com' + x for x in imgs]
        m = re.search(r'href="(/map/[^"?]+)\?marker=([0-9a-f]+)"', art)
        if m:
            g['map'] = 'https://www.eftarkov.com' + m.group(1) + '?marker=' + m.group(2)
        if g.get('text'):
            goals.append(g)
    if goals:
        out['goals'] = goals

    # 钥匙需求 / 物品收集：先记下两个区块各自的起点，再判断每个物品名属于哪一个。
    # 注意 key 区块内部的列表容器叫 task-item-requirements-list，正则要排除掉它，否则归属全被它抢走。
    marks = [(mm.start(), 'key' if 'key-requirements' in mm.group(0) else 'item')
             for mm in re.finditer(r'class="task-(?:key|item)-requirements(?=[ "])', html)]
    keys, items = [], []
    for m in re.finditer(r'<a[^>]*class="task-required-item-name">([\s\S]*?)</a>', html):
        pos = m.start()
        owner = ''
        for p, kind_of_block in marks:
            if p < pos:
                owner = kind_of_block
        nm = strip_tags(m.group(1))
        if not nm:
            continue
        seg = html[pos:pos + 1200]
        m2 = re.search(r'class="task-required-item-type">([\s\S]*?)</span>', seg)
        kind = strip_tags(m2.group(1)) if m2 else ''
        rec = {'name': nm, 'kind': kind}
        (keys if owner == 'key' else items).append(rec)
    if keys:
        out['keys'] = keys
    if items:
        out['items'] = items

    # 奖励：区块内部就含 task-reward-group，不能拿它当结束标记，直接取一段
    i = html.find('task-rewards-card')
    if i > 0:
        rew = html[i:i + 4000]
        rw = []
        for grp in re.findall(r'class="[^"]*task-reward-group"[^>]*>([\s\S]*?)</div>\s*</div>', rew):
            t = strip_tags(grp)
            if t:
                rw.append(t)
        if rw:
            out['rewards'] = rw

    # 完成对话
    m = re.search(r'任务完成对话([\s\S]{0,1200}?)(?:任务状态|<div class="mt)', plain)
    if m:
        d = m.group(1).strip()
        if d:
            out['dialogue'] = d[:600]

    return out


def main():
    import argparse
    ap = argparse.ArgumentParser()
    ap.add_argument('--dir', default='.')
    ap.add_argument('--limit', type=int, default=0)
    ap.add_argument('--ids', default='', help='只抓这些 id，逗号分隔')
    ap.add_argument('--sleep', type=float, default=0.35)
    ap.add_argument('--out', default='task-guides.json')
    ap.add_argument('--force', action='store_true')
    a = ap.parse_args()

    d = os.path.abspath(a.dir)
    with io.open(os.path.join(d, 'tasks.json'), encoding='utf-8') as f:
        tasks = json.load(f)['tasks']

    outp = os.path.join(d, a.out)
    data = {}
    if os.path.exists(outp) and not a.force:
        with io.open(outp, encoding='utf-8') as f:
            data = json.load(f)

    todo = [t for t in tasks if a.force or t['id'] not in data]
    if a.ids:
        want = [x.strip() for x in a.ids.split(',') if x.strip()]
        byid = {t['id']: t for t in tasks}
        todo = [byid[x] for x in want if x in byid]
    if a.limit:
        todo = todo[:a.limit]
    print('tasks=%d 已有=%d 待抓=%d' % (len(tasks), len(data), len(todo)))

    for i, t in enumerate(todo, 1):
        tid, name = t['id'], t.get('name', '')
        try:
            html = fetch(BASE + tid)
            g = parse(html)
            g['wiki'] = BASE + tid
            if not g.get('name'):
                g['name'] = name
            data[tid] = g
            gs = len(g.get('goals') or [])
            tips = sum(1 for x in (g.get('goals') or []) if x.get('tip'))
            print('[%d/%d] %s  %s  goals=%d tips=%d keys=%d items=%d'
                  % (i, len(todo), name, tid[:8], gs, tips,
                     len(g.get('keys') or []), len(g.get('items') or [])))
        except Exception as e:  # noqa: BLE001
            print('[%d/%d] %s FAIL %s' % (i, len(todo), name, e))
        time.sleep(a.sleep)

    with io.open(outp, 'w', encoding='utf-8') as f:
        json.dump(data, f, ensure_ascii=False, indent=1)
    print('written %s  entries=%d' % (outp, len(data)))


if __name__ == '__main__':
    main()