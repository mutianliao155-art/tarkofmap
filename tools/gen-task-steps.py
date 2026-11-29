# -*- coding: utf-8 -*-
"""把我们自己的 tasks.json 里每个 objective 的 zones 拆成「任务步骤点位」。

数据来自 tarkov.dev（我们 update.go 拉的），每个 zone 是任务某一步在地图上的一块区域：
    {"map":"woods","image":"maps/Woods.svg","poly":[[u,v]x4],"c":[u,v],"top":-1.69,"bottom":-3.69}
poly/c 已经是归一化图像坐标（0..1），和 yx 那套 u/v 完全同一个坐标系，
所以前端直接按容器尺寸铺就行，不用管底图是哪一版。

输出 task-steps.json：
    {updated, tasks:{id:名字}, maps:{地图id: [{t,i,d,ty,o,u,v,p,h,k,tt,g}]}}
k  = 这一步在这张图上的第几个点（1..tt），同一任务的点按 k 连线成路线
tt = 这个任务在这张图上一共有几个点
"""
import io, json, os, re, collections

W = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
TASKS = os.path.join(W, "tasks.json")
GUIDE = os.path.join(W, "yx-tasks.json")
OUT = os.path.join(W, "task-steps.json")

# 攻略图：从滢汐那份 yx-tasks.json 里按「这一步的文字」匹配，命中就用她那一步的实拍图。
# go[] 的 t 是这一步的标题（和 objective 的 desc 几乎逐字相同，只差前导的 ">1 "）。
PUNCT = re.compile(r"[\s，。、：；！？\"'（）\[\]·—…,.!?:;()<>*#-]+")


def norm(s):
    return PUNCT.sub("", s or "").lower()


guide = {}
if os.path.isfile(GUIDE):
    gd = json.load(io.open(GUIDE, encoding="utf-8"))
    for tid, t in (gd.get("tasks") or {}).items():
        steps = []
        for s in (t.get("go") or []):
            imgs = [x for x in (s.get("i") or []) if x]
            if imgs:
                steps.append((norm(s.get("t")), imgs[0]))
        guide[tid] = (steps, (t.get("img") or [None])[0])


def pick_img(tid, desc, idx=None, total=None):
    """按这一步的文字去她的攻略里找实拍图。

    三级兜底：
      1) 去掉标点后逐字相同，或前 10 字相同（她的标题常带 ">1 " 之类前缀）
      2) 前 16 字相同
      3) 整个任务「步骤数和她的一致」时按序号直接取 —— 她的 go[] 顺序就是任务顺序，
         这种任务用序号比她标题的措辞更准
    """
    g = guide.get(tid)
    if not g:
        return None
    steps, fallback = g
    nd = norm(desc)
    if nd:
        for nt, img in steps:
            if nt and (nt == nd or (len(nd) >= 10 and (nt.startswith(nd[:10]) or nd.startswith(nt[:10])))):
                return img
        for nt, img in steps:
            if nt and (nt[:16] == nd[:16]):
                return img
    if idx is not None and total is not None and total == len(steps):
        return steps[idx - 1][1]
    return fallback

d = json.load(io.open(TASKS, encoding="utf-8"))
tasks = d["tasks"]

names = {}
maps = collections.defaultdict(list)
n_step = 0
n_zone = 0
skipped_type = collections.Counter()

for t in tasks:
    tid = t.get("id")
    tname = (t.get("name") or "").strip()
    if not tid or not tname:
        continue
    names[tid] = tname
    objs = t.get("objectives") or []
    for i, o in enumerate(objs, 1):
        zones = o.get("zones") or []
        if not zones:
            continue
        desc = (o.get("desc") or "").strip()
        ty = o.get("type") or ""
        opt = bool(o.get("optional"))
        for z in zones:
            m = z.get("map")
            if not m:
                continue
            c = z.get("c") or [0, 0]
            poly = z.get("poly") or []
            if len(poly) < 3:
                poly = []
            rec = {
                "t": tid,
                "i": i,
                "d": desc,
                "ty": ty,
                "o": opt,
                "u": round(float(c[0]), 4),
                "v": round(float(c[1]), 4),
            }
            g = pick_img(tid, desc, i, len(objs))
            if g:
                rec["g"] = g
            if poly:
                rec["p"] = [[round(float(a), 4), round(float(b), 4)] for a, b in poly[:8]]
            h = [z.get("top"), z.get("bottom")]
            if h[0] is not None and h[1] is not None:
                rec["h"] = [h[0], h[1]]
            maps[m].append(rec)
            n_zone += 1
        n_step += 1

# 同一个任务同一步骤在同一张图上可能重复（多 zone 拆开写），去重靠 (t,i,u,v)；
# 顺便给每一步排一个「在这张图上的第几个点」k（1..tt），前端据此连线成路线。
for mid in list(maps.keys()):
    seen = set()
    per_task = collections.OrderedDict()
    keep = []
    for rec in maps[mid]:
        key = (rec["t"], rec["i"], rec["u"], rec["v"])
        if key in seen:
            continue
        seen.add(key)
        per_task.setdefault(rec["t"], []).append(rec)
        keep.append(rec)
    maps[mid] = keep
    for tid, recs in per_task.items():
        tt = len(recs)
        for n, rec in enumerate(recs, 1):
            rec["k"] = n
            rec["tt"] = tt

out = {
    "updated": d.get("updated") or "",
    "tasks": names,
    "maps": {k: v for k, v in sorted(maps.items())},
}

with io.open(OUT, "w", encoding="utf-8", newline="") as f:
    json.dump(out, f, ensure_ascii=False, separators=(",", ":"))

size = os.path.getsize(OUT)
print("tasks with name:", len(names))
print("objectives with zones:", n_step, " zones written:", n_zone)
print("maps:", len(maps))
for k in sorted(maps, key=lambda x: -len(maps[x])):
    print("   %-16s %d" % (k, len(maps[k])))
n_img = sum(1 for v in maps.values() for r in v if r.get("g"))
print("steps with guide image:", n_img, "/", n_zone)
print("bytes:", size)