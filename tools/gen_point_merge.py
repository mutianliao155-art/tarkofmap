"""把两份任务点位合成一份 task-points.json。

输入（都在项目根）：
  task-steps.json   我们自己的（tarkov.dev objectives.zones），字段 {t,i,d,ty,o,u,v,p,h,k,tt}
  yx-taskpoints.json 另一份现成数据，字段 {task,n,d,fl,u,v,k,p?}
  tasks.json        任务库（要任务名、要服务器归属）
  items.json        物品库（给点算「这一步可能是什么物品」的 id，供前端点击跳物价）

输出：
  task-points.json  {updated, maps:{<图 id>:[point...]}, tasks:{<任务 id>:<任务名>}}

统一后的点字段：
  t   任务 id（24 位）
  u,v 归一化坐标
  f   楼层字符串（"1" / "-1" / ""）
  d   这一步做什么
  p   区域多边形 [[u,v]...]（没有就不写）
  s   来源位图：1=我们的 zones、2=她那份、4=名字反推的补充
  i   我们那边的步骤序号（只对我们有的点有意义）
  ty  目标类型（giveItem / plantItem …）
  o   可选目标
  it  这一步涉及的物品 id（前端点击跳物价用）

合并规则：
  - 键是 (图, 任务 id, 楼层)。同一任务同一层，两边的点按 2‰ 图宽做归并：
    互相在半径内的点合成一个，坐标各取一半权重（我们的 zone 中心更准，权重 0.6）。
  - 她的点自带 fl（楼层）而我们 zone 没有楼层 —— 这是互补的关键，合并后保留 fl。
  - 我们的点自带 p（区域框），合并后优先保留区域框（面积信息比单点有用）。
  - 只有一方有的点原样留下，来源位标清楚。
  - 跨源配对除了「80‰ 内 + 描述相似」，还有一条**覆盖判定**：一方的点落在另一方的
    区域多边形里、且两边描述几乎一字不差，就算距离很远也配对。这条是给
    「覆盖整张图的大目标」用的 —— 两边多边形几乎一样大、只是中心偏了 100~200‰，
    纯半径判据会把同一句话在图上留下两个圈、两个框。
"""
import difflib
import io
import json
import math
import re
import sys

MINE = 1
HERS = 2
GUESS = 4

# ⚠️ 跨源合并的前提是两边坐标系已经对齐。
#
# v1.2.39 之前 `yx-taskpoints.json` 是直接按她底图像素归一化出来的（`u = x / floor.width`），
# 和我们的 `maps/*.svg` 差着一个非线性偏移 —— 那时测出来的「同一步骤中位偏差 33.7‰」、
# 「p80 74.1‰」「p90 97.7‰」全部是在错位坐标系下量的，**这些数字已经作废**，别再引用。
# 换成 world 中转（见 `tools/convert-yx-taskpoints.py` 顶部说明）之后重测：
#   同一任务里「我们的点 → 她最近的点」489 个样本
#   p25 2.2‰ / p50 4.1‰ / p75 10.0‰ / p80 15.7‰ / p90 35.1‰ / p95 137.9‰
#   半径 10‰ 覆盖 75%、15‰ 79%、30‰ 88%、50‰ 92%、80‰ 93%、120‰ 94%
# 也就是说绝大多数同一步骤现在落在 10‰ 内，80‰ 已经是长尾里的极少数。
# 合并动作本身仍然保留（同源去重 + 跨源配对 + 楼层借用），只是半径的含义变了。
DEDUP_R = 0.0015         # 1.5‰：我们自己重复标的同一处（一个目标挂多个 zone，中心点全一样）
HERS_DEDUP_R = 0.012     # 12‰：她那份同一处标多次（同任务同层同描述，坐标差 3~8‰）
HERS_SAME_DESC_R = 0.022 # 22‰ + 描述完全相同：她那边同一处标了 3 次、跨度到 19.8‰ 的情况
# 跨来源配对半径。坐标系统一后重测（489 个样本，见上面的实测块）：
# p50 4.1‰、p80 15.7‰、p90 35.1‰、p95 137.9‰。
# 分区间看配对质量（sim 是描述相似度，DESC_MIN 以上才真配对）：
#   15~30‰ 40 对，sim>=0.8 占 90%；30~50‰ 20 对 95%；50~80‰ 8 对 88%；80~150‰ 9 对只有 56%。
# 所以 80‰ 这一档刚好是「配对质量开始掉」的位置，再往上加没有收益。
# 取 80‰ 保留原有覆盖面（93%）；真正的判据是 DESC_MIN，半径只负责拦掉八丈远的一对。
PAIR_R = 0.08
# 「同一处」半径：这个距离内不再看描述，直接合并。
# 实测残留的 78 对未配对里，有一批是 **0.0‰（坐标完全一致）** 却被 DESC_MIN 挡掉的 ——
# 因为两边描述的是同一地点的**不同目标**，比如我们这条
# 「在立交桥的指定位置藏匿 ComTac II 耳机；在立交桥的指定位置藏匿 6B47 头盔（橄榄绿）」
# （我们把同一点的两个目标合成了一条）和她那条「…藏匿 ComTac II 耳机 1 个」。
# 坐标一模一样就是同一处，描述不同只说明是不同目标，合并后两条描述都会留下。
# 15‰ 是安全线：用户实测报的「河边村庄的祭祀圈 / 锯木厂旁的祭祀圈」差 35‰，不受影响。
CLOSE_R = 0.015
# 描述相似度下限。低于它即使坐标很近也不配对 —— 实测「河边村庄的祭祀圈」和
# 「锯木厂旁的祭祀圈」只差 35‰，是两处不同地点。0.8 是实测的分界（同一步骤
# 的描述相似度普遍 >0.8，不同地点落在 0.36~0.78）。
DESC_MIN = 0.8
W_MINE = 0.6             # 合并时我们的坐标权重（zone 中心来自地图本身，更可信）

# 两份数据的图 id 不一致：她的 factory 是「白天+夜晚」合一的工厂，我们拆成
# factory4_day / factory4_night；她的 icebreaker 我们没有对应图（程序里没有这张图的底图）。
MAP_ALIAS = {
    "factory4_day": "factory",
    "factory4_night": "factory",
    "sandbox_high": "sandbox",
}

# 反过来：合并完还得把点摊回程序里真正在用的每个图 id。
#
# 踩过的坑（v1.2.41）：生成期为了配对方便把 factory4_day / factory4_night 都折成
# factory、sandbox_high 折成 sandbox，结果输出文件里只剩 `factory` / `sandbox` 两个键。
# 而 app.js 的 MAP_NAMES 里根本没有 `factory`，只有 factory4_day / factory4_night ——
# 于是「工厂」「夜间工厂」两张图的任务点位圆圈一个都不画，只剩 #quests 的数字角标；
# 「中心区 21+」同理（sandbox_high 有 zone 没有点）。
# 现在输出时按这张表把一份点摊到所有对应图 id 上：坐标本来就是同一张底图，
# 每张图各自取自己那份键即可（前端只读 [mapID] 这一份，不会重复画）。
OUT_ALIAS = {
    "factory": ["factory4_day", "factory4_night"],
    "sandbox": ["sandbox", "sandbox_high"],
}


def norm_floor(v):
    if v is None:
        return ""
    s = str(v).strip()
    if s in ("", "0"):
        return ""
    return s


def canon_map(mp):
    """把我们的图 id 归到她那份的命名上，合并键才对得上。"""
    return MAP_ALIAS.get(mp, mp)


def load(path):
    with io.open(path, encoding="utf-8") as f:
        return json.load(f)


def load_tasks():
    raw = load("tasks.json")
    arr = raw if isinstance(raw, list) else raw.get("tasks") or []
    return {t["id"]: t for t in arr if isinstance(t, dict) and t.get("id")}


def load_item_names():
    """物品名字表，长的优先。返回 [(name, id)]，按名字长度降序。"""
    raw = load("items.json")
    tbl = raw.get("items") or raw
    out = []
    for iid, v in tbl.items():
        if not isinstance(v, dict):
            continue
        n = (v.get("n") or "").strip()
        if len(n) >= 3:          # 两字名（“钥匙”“卢布”）误匹配太多
            out.append((n, iid))
    out.sort(key=lambda x: (-len(x[0]), x[0]))
    return out


def sniff_items(desc, names, limit=2):
    """从一句目标描述里认出物品。名字表已按长度降序，命中即跳过其子串。"""
    if not desc:
        return []
    hit, used = [], []
    for name, iid in names:
        if len(hit) >= limit:
            break
        if name in desc:
            if any(name in u for u in used):   # “RPG 弹药箱”命中后不再算“弹药箱”
                continue
            hit.append(iid)
            used.append(name)
    return hit


def dist(a, b):
    return math.hypot(a[0] - b[0], a[1] - b[1])


def merge_bucket(points, r=DEDUP_R, r_hers=HERS_DEDUP_R):
    """把一簇点按距离贪心归并。

    两个半径：我们那份用 1.5‰（我们的重复是「一个目标挂多个 zone，中心点全一样」，
    几乎重合）；她那份用 12‰ —— 实测她有大量「同任务 + 同层 + 描述一字不差、
    坐标差 3~8‰」的点（海关「化学品-1」三条、「挖矿」三条），那是同一处标了多次，
    不合并就在图上糊成一坨。12‰ 在 1600px 图上约 19 像素，仍小于标记直径，合并不误伤。

    楼层规则：**只有两边都标了楼层且不一致时**才不允许合并。我们那份的 zone 没有楼层，
    空楼层必须能与她的「2 层」合成一个点，否则同一处会留下两个重叠的标记。
    """
    if len(points) <= 1:
        return points
    rest = sorted(points, key=lambda p: (p["u"], p["v"]))
    out = []
    while rest:
        seed = rest.pop(0)
        rr = r_hers if seed["s"] == HERS else r
        cluster = [seed]
        changed = True
        while changed:
            changed = False
            for p in rest[:]:
                near = any(dist((p["u"], p["v"]), (c["u"], c["v"])) <= rr for c in cluster)
                if not near:
                    continue
                if not floors_compatible(p.get("f"), [c.get("f") for c in cluster]):
                    continue
                cluster.append(p)
                rest.remove(p)
                changed = True
        out.append(fold(cluster))
    return out


def desc_sim(a, b):
    """两条目标描述的相似度。用于防止「坐标近但是两个不同地点」被错配。

    实测反例：「在森林河边村庄内的祭祀圈埋藏一把邪教徒的刀」和
    「在森林锯木厂旁的祭祀圈埋藏一把邪教徒的刀」坐标只差 35‰，但完全是两处地方。
    只按距离配对会把它们合成一个，玩家跑过去发现是错的。

    但纯 SequenceMatcher 会漏掉一种常见情形：她那边的描述常常是「我们这句 + 补充说明」，
    比如我们的「在海关…消灭 PMC 行动人员」和她的「在海关…消灭 PMC 行动人员 12 名
    被击杀的PMC必须在这个范围内才算」。后者以前者开头，ratio 只有 0.73，
    被 DESC_MIN 挡掉 —— 结果同一处留了两个点（用户报的「掠地攻城为什么有两个点」）。
    所以先做前缀/包含判定，命中就直接算高相似。
    """
    a = (a or "").strip()
    b = (b or "").strip()
    if not a or not b:
        return 1.0          # 一方没描述，不给反向证据，允许配
    # 她的描述常带换行补充，先取第一行再比
    a1 = a.split("\n")[0].strip()
    b1 = b.split("\n")[0].strip()
    short, long_ = (a1, b1) if len(a1) <= len(b1) else (b1, a1)
    if len(short) >= 8 and short in long_:
        return 1.0          # 一句是另一句的前缀/子串：同一步骤，她多写了说明
    return difflib.SequenceMatcher(None, a1, b1).ratio()


def point_in_poly(pt, poly):
    """射线法判点是否在多边形里。poly 是 [[u,v],...]，pt 是 (u,v)。

    只用来回答一个问题：「她的点落在我们的区域框里吗」（或反过来）。
    命中不表示同一个步骤 —— 一个区域框里常有好几个不同目标点，
    所以调用方必须同时要求描述相似，这条只负责突破距离下限。
    """
    if not poly or len(poly) < 3:
        return False
    x, y = pt
    inside = False
    n = len(poly)
    for i in range(n):
        x1, y1 = poly[i][0], poly[i][1]
        x2, y2 = poly[(i + 1) % n][0], poly[(i + 1) % n][1]
        if (y1 > y) != (y2 > y):
            xin = x1 + (y - y1) * (x2 - x1) / (y2 - y1)
            if x < xin:
                inside = not inside
    return inside


def pair_sources(mine, hers, r=PAIR_R):
    """把「我们的点」和「她的点」按最近距离配对，配上的合成一个点。

    为什么必须做这一步：两份数据描述的是同一批游戏内目标，各自标的坐标天然有偏差
    （坐标系统一后实测中位 4.1‰，但仍有一成长尾在 15‰ 以上）。不配对的话，
    图上同一处会并排两个点，看起来像重复 —— 用户实测报的就是「稳定信号、情报就是力量有重复点位」。

    两条配对条件（任一满足即可）：
      1) 距离 ≤ CLOSE_R（15‰）：坐标基本重合就是同一处，不看描述。
         实测有一批 0.0‰ 的点被纯文本判据挡掉 —— 那是同一地点的不同目标
         （我们把「藏耳机；藏头盔」合成一条，她只写「藏耳机」），必须合。
      2) 距离 ≤ r（80‰）**且** 描述相似度 ≥ DESC_MIN。
         只有距离没有文本，会把「河边村庄的祭祀圈」和「锯木厂旁的祭祀圈」
         这种 35‰ 内的不同地点合成一个。

    做法：贪心最近优先。配不上的原样留下 —— 有的任务她更全（实验室「按图索骥」
    她 10 个、我们 2 个），有的我们更全（工厂「这是什么梗？」我们 14 个、她 7 个），
    所以绝不能「整任务只取一份」。
    """
    if not mine or not hers:
        return list(mine) + list(hers)
    cand = []
    for i, a in enumerate(mine):
        for j, b in enumerate(hers):
            dd = dist((a["u"], a["v"]), (b["u"], b["v"]))
            # 「她的点落在我们的区域内」或反之，且描述几乎一字不差 —— 那就是同一步。
            # 为什么单靠 80‰ 半径不够：一条「在森林 USEC/Scav 营地/旧锯木厂/废弃村庄
            # 消灭 Scav 10 名」这种覆盖整张图的目标，她的中心点在我们 region 中心
            # 183.8‰ 外（两边多边形几乎一样大、只是中心偏），80‰ 拦掉 → 图上同一句话
            # 并排两个「徒」圆圈、两个框（用户报的「徒步旅行为什么有两个框两个点位」）。
            # 实测这类「一方点落进另一方多边形 + 描述 sim=1.0」的组合全库只有 3 处
            # （徒步旅行 183.8‰、长路漫漫 115.2‰、这是什么梗？ 190.7/194.2‰），
            # 而「河边村庄的祭祀圈 / 锯木厂旁的祭祀圈」两个点谁也不在谁的框里，仍被挡住。
            if dd > r:
                if desc_sim(a.get("d"), b.get("d")) < 0.999:
                    continue
                inside = point_in_poly((b["u"], b["v"]), a.get("p")) or \
                         point_in_poly((a["u"], a["v"]), b.get("p"))
                if not inside:
                    continue
            # 15‰ 内视作同一处，描述不同只是「同一地点的不同目标」，不构成反对证据
            if dd > CLOSE_R and desc_sim(a.get("d"), b.get("d")) < DESC_MIN:
                continue
            cand.append((dd, i, j))
    cand.sort()
    used_m, used_h, out = set(), set(), []
    for dd, i, j in cand:
        if i in used_m or j in used_h:
            continue
        # 楼层打架的不配对（一个标 1 层、一个标 2 层，是两处不同的东西）
        if not floors_compatible(mine[i].get("f"), [hers[j].get("f")]):
            continue
        used_m.add(i)
        used_h.add(j)
        out.append(fold([mine[i], hers[j]]))
    for i, a in enumerate(mine):
        if i not in used_m:
            out.append(a)
    for j, b in enumerate(hers):
        if j not in used_h:
            out.append(b)
    return out


def her_dedup(points, r=HERS_DEDUP_R, r_same_desc=HERS_SAME_DESC_R, allow_cross_floor=False):
    """她那份的去重。两条规则：

    1) 距离 ≤ r（12‰）就合 —— 不管描述。她那边的同一处常被写成「A；B」和「A」两条。
    2) 距离 ≤ r_same_desc（22‰）**且描述第一行完全相同** 才合。

    规则 2 是为「人口普查」这类补的：她的同一条记录在街区标了三次，
    两个在 1 层相距 19.8‰、一个在 2 层，描述一字不差 —— 12‰ 圈不住，
    图上就是并排两个点（用户报的「有好多任务在附近放了重复点位」）。
    但描述不同的 19.8‰ 点不能合：「按图索骥」主管办公室 10 个箱子、
    「好吃到上瘾」白鲸餐厅 10 个位置，都是任务设计的多个可选位置，合了就丢信息。

    allow_cross_floor（v1.3.9 起）：**只对单层平面图**（`maps.json` 里 `Floors` < 2 的图，
    街区就是这种 —— 所有楼层同画在一张图上）打开。这类图上 `f='1'` 与 `f='2'` 指的是
    「同一张平面图里的不同层」，而任务设计里同一条记录被标在两层的不同位置时，
    玩家在图上看到的就是两个一模一样的圈。所以**描述一字不差（sim≥0.999）且 22‰ 内**时
    跳过 floors_compatible 拦截，允许合成一个点。
    多层图（工厂 / 实验室 / 破冰船）绝不能开这条：那些图按楼层分底图，
    1 层的圈和 2 层的圈画在不同底图上，合并会把两层的信息合成一个（跑到楼上找不到）。
    其它情形（多层图，或描述不同只靠 12‰ 半径）依然严格执行 floors_compatible。
    """
    if len(points) <= 1:
        return points
    rest = sorted(points, key=lambda p: (p["u"], p["v"]))
    out = []
    while rest:
        seed = rest.pop(0)
        cluster = [seed]
        changed = True
        while changed:
            changed = False
            for p in rest[:]:
                dd = min(dist((p["u"], p["v"]), (c["u"], c["v"])) for c in cluster)
                # 先判「同描述近邻」，两种规则都要用它，只算一次
                same_desc = dd <= r_same_desc and desc_sim(p.get("d"), seed.get("d")) >= 0.999
                ok = dd <= r
                if not ok and same_desc:
                    ok = True
                if not ok:
                    continue
                # 单层图 + 同描述 + 22‰ 内：楼层不同也合（见 docstring）
                if not (allow_cross_floor and same_desc):
                    if not floors_compatible(p.get("f"), [c.get("f") for c in cluster]):
                        continue
                cluster.append(p)
                rest.remove(p)
                changed = True
        out.append(fold(cluster) if len(cluster) > 1 else cluster[0])
    return out


CROSS_SAME_DESC_R = 0.030  # 30‰ + 归一化描述一字不差：跨源同一处的收尾半径（v1.3.10）
CROSS_FLOOR_DESC = 0.95    # allow_cross_floor 打开时，跳过楼层判据所需的描述相似度
STEP_PREFIX_RE = re.compile(r"^>\s*\d+\s*")   # 她的描述前缀「>2 」「> 12 」是步骤号


def norm_desc(d):
    """归一化描述：去掉她那份的步骤号前缀「>N」与所有空白，再比是否一字不差。

    为什么要去前缀：同一步骤两边常写成「>2 在日间工厂的医学实验室内藏匿气体分析仪1个」
    与「在日间工厂的医学实验室内藏匿气体分析仪 1 个」，直接 SequenceMatcher 只有 0.894，
    压在 0.95 以下，于是同一处留下两个圈（工厂「卫生标准」）。
    只用于**同描述判定**，不改 pick_desc 的输出 —— 卡片上要显示的仍是原文。
    """
    t = (d or "").replace("\r", " ").replace("\n", " ").strip()
    t = STEP_PREFIX_RE.sub("", t)
    return re.sub(r"\s+", "", t)


def cross_pass(points, r=CLOSE_R, r_same_desc=CROSS_SAME_DESC_R,
               r_exact_desc=PAIR_R, allow_cross_floor=False):
    """配对之后的收尾：把「来源位不同、坐标又几乎重合」的残留并掉。

    为什么还需要这一步：pair_sources 是**一对一贪心**。当一边比另一边多出一个点、
    而多出来的那个恰好和已配对的位置重合时，就会留下一个并排的重复标记。
    实测残留里有一批 s1/s3、s3/s1 的 0.0‰ 点对（比如「这是什么梗？」我们 14 个点、
    她 7 个点，配完之后她有两条落在同一个摄像头上）。

    一个点 p 能不能并进当前簇，先算这几项（全部与**簇**比，不只看种子点）：

      dd_cluster = 到簇内最近成员的距离        dd_seed = 到种子点的距离
      sim        = desc_sim(norm_p, norm_seed)  floor_ok = floors_compatible(p.f, 簇内各 f)
      diff_step  = 两边都带步骤号且不相等       no_same_src_in_cluster = 簇里没有同源点

    三条合并规则（按顺序试，命中任一条即合并）：

      规则 1（≤15‰ 同一处）：dd_cluster <= r 且 (floor_ok 或 allow_cross_floor 且 sim>=0.95)。
        15‰ 内不再看描述 —— 那是同一地点的不同目标（我们「藏耳机；藏头盔」合成一条，
        她只写「藏耳机」），必须合。**这条不看 `diff_step`**：v1.3.9 起同一房间内的
        多步骤本来就合在一起，加拦截会把「同一步骤被两边各画一遍」的 0~15‰ 残留放回去。
        单层平面图（allow_cross_floor）额外允许「描述 ≥0.95 就跳过楼层」，
        收口储备站「储备专家」那个 2.9‰ 的 `fl=4` / `2` 错标（储备站 6 层共用一张底图）。

      规则 2（15~30‰ 跨源高相似）：not diff_step 且 floor_ok 且 dd_seed <= r_same_desc(30‰)
        且 sim >= 0.95 且 no_same_src_in_cluster。
        收口「一边有多个点、另一边只有中心点」的残留（一对一贪心必然剩下来）：
        储备站「同好俱乐部」15.4‰、迷宫「这带子糟透了·行刑室」16.9‰、
        海关「化学实验」20.1‰、中心区「奢靡人生·酒商店」24.1‰ —— 描述几乎一字不差，
        只是差一句补充或一个「1 根」，15‰ 圈不住。
        `diff_step` 保护街区「公司福报」：`i=1`（找 IT 公司办公室）与 `i=2`（解开秘密）
        是同一层两个不同步骤，坐标 23.2‰、描述还是包含关系（sim=1.0），光看描述会误合。
        `no_same_src_in_cluster` 防止链式吸纳：簇里已经有她的点之后，不再把她的第二个点
        拉进来，否则一条 30‰ 的链能把同源多个「可能位置」串成一个点（那是丢信息）。

      规则 3（30~80‰ 跨源去前缀去空白一字不差）：not diff_step 且 floor_ok
        且 dd_seed <= r_exact_desc(80‰) 且 norm_p 非空 且 norm_p == norm_seed
        且 no_same_src_in_cluster。
        收口工厂「卫生标准」：她的「>2 在日间工厂的医学实验室内藏匿气体分析仪1个」与
        我们的「…气体分析仪 1 个」只差步骤号前缀和一个空格，归一化后一字不差，
        但 SequenceMatcher 只有 0.894，压在 0.95 下面，于是同一处留了两个圈。
        这里要求**归一化后完全相等**而不是相似度阈值，所以描述不同的多点（实验室「机密情报」
        25.9‰ sim 0.25、海关「挖矿」19.3‰ sim 0.0）不会因为距离近被误伤。

    三条硬保护：
      1) **只合不同来源位**：`p["s"] == seed["s"]` 直接跳过。s1/s1 和 s3/s3 一律不动 ——
         同一份数据里的多个点是任务本身设计的（「风火轮」在海关有 19 个可能位置、
         最小间距 4.9‰，「按图索骥」主管办公室有 10 个箱子），合了等于把
         「任意一处」变成「只有一处」，是丢信息。
      2) **步骤号不同不合并**：只拦规则 2 / 3（`diff_step`），不拦规则 1，见上。
      3) **描述不同的不合并**：被规则 2 的 sim 下限与规则 3 的「一字不差」分别挡住。

    allow_cross_floor（main() 只对**单层平面图**传 True，判据见 load_multi_floor_maps）：
    街区 / 储备站 / 海关 / 森林 / 迷宫这些图所有楼层画在一张底图上，`f='1'` 与 `f='2'` 是
    同一张图里的不同层，规则 1 里同描述时允许跳过楼层（海关「赚点快钱 - 1」我们 `f=''`、
    她 `f='1'`，本来就被 floors_compatible 放过，这条只是把「她标错层」也收进来）。
    多层图（工厂 / 实验室 / 破冰船）三条规则全部严格要求楼层兼容 ——
    别在按楼层拆底图的图上跨层合点，会把人送到楼上去。
    """
    if len(points) <= 1:
        return points
    rest = list(points)
    out = []
    while rest:
        seed = rest.pop(0)
        cluster = [seed]
        changed = True
        while changed:
            changed = False
            for p in rest[:]:
                # 硬保护 1：同源不在这里合（同一份数据里的多个点是任务设计的可选位置）
                if p["s"] == seed["s"]:
                    continue
                dd_cluster = min(dist((p["u"], p["v"]), (c["u"], c["v"])) for c in cluster)
                dd_seed = dist((p["u"], p["v"]), (seed["u"], seed["v"]))
                # 去步骤号前缀与空白后再算相似度：她的「>2 …」前缀会把 sim 压到 0.95 以下
                norm_p = norm_desc(p.get("d"))
                norm_seed = norm_desc(seed.get("d"))
                sim = desc_sim(norm_p, norm_seed)
                floor_ok = floors_compatible(p.get("f"), [c.get("f") for c in cluster])
                diff_step = (p.get("i") is not None and seed.get("i") is not None
                             and p.get("i") != seed.get("i"))
                no_same_src_in_cluster = all(c["s"] != p["s"] for c in cluster)
                # 规则 1：≤15‰ 就是同一处。不看 diff_step（同一房间的多步骤本来就合），
                # 楼层兼容即可；单层平面图 + 描述 ≥0.95 时放宽楼层（储备专家 2.9‰ 的错标）。
                ok = dd_cluster <= r and (
                    floor_ok or (allow_cross_floor and sim >= CROSS_FLOOR_DESC))
                if not ok:
                    # 规则 2：15~30‰ + 跨源高相似（一边多点、另一边只有中心点的收尾）
                    ok = (not diff_step and floor_ok and dd_seed <= r_same_desc
                          and sim >= CROSS_FLOOR_DESC and no_same_src_in_cluster)
                if not ok:
                    # 规则 3：30~80‰ + 去前缀去空白后一字不差（工厂「卫生标准」的标点错位）
                    ok = (not diff_step and floor_ok and dd_seed <= r_exact_desc
                          and bool(norm_p) and norm_p == norm_seed
                          and no_same_src_in_cluster)
                if not ok:
                    continue
                cluster.append(p)
                rest.remove(p)
                changed = True
        out.append(fold(cluster) if len(cluster) > 1 else cluster[0])
    return out


FLOOR_INHERIT_R = 0.025   # 25‰ 内、同图同任务，就把她的楼层借给没有楼层的点


def inherit_floor(points):
    """我们那份的 zone 没有楼层，用她的点补。

    只借用「同图 + 同任务 + 25‰ 内 + 距离最近」的那个楼层。25‰ 是照坐标系统一后的
    实测分布留的余量（p75 10‰、p80 15.7‰，取 25‰ 能覆盖到 p85 左右）——
    补楼层是锦上添花，宁可空着也别补错楼层（补错会让人跑到楼上去找）。
    """
    known = [p for p in points if (p.get("f") or "").strip()]
    if not known:
        return points
    for p in points:
        if (p.get("f") or "").strip():
            continue
        best, bestd = "", FLOOR_INHERIT_R
        for k in known:
            dd = dist((p["u"], p["v"]), (k["u"], k["v"]))
            if dd <= bestd:
                best, bestd = (k["f"] or "").strip(), dd
        if best:
            p["f"] = best
    return points


def floors_compatible(fl, others):
    """空楼层（我们那份）可以与任何楼层合并；两个都有楼层且不同则不行。"""
    a = (fl or "").strip()
    if not a:
        return True
    for o in others:
        b = (o or "").strip()
        if b and b != a:
            return False
    return True


def pick_desc(descs):
    """从一簇点的多份描述里挑要显示的那条。

    **不要直接把前两条拼起来**：我们和她那边常常是「同一句、她多写了补充」，
    比如掠地攻城的
      我们：在海关、海岸线或森林的指定 Scav 营地内消灭 PMC 行动人员
      她  ：在海关…消灭 PMC 行动人员 12 名\\r\\n被击杀的PMC必须在这个范围内才算
    拼起来就成了「…行动人员；…行动人员 12 名」，同一句话在卡片里出现两遍。
    规则：先把换行压成空格；如果一个描述包含另一个，只留最长的那个；
    否则最多取两条真正互补的（比如「找到并获取 X」+「藏在 Y 房间」）。
    """
    clean = []
    for d in descs:
        t = " ".join((d or "").replace("\r", " ").replace("\n", " ").split())
        if t and t not in clean:
            clean.append(t)
    if not clean:
        return ""
    # 去掉被别的描述包含的那些
    keep = []
    for i, a in enumerate(clean):
        if any(j != i and a in b for j, b in enumerate(clean)):
            continue
        keep.append(a)
    keep.sort(key=len, reverse=True)
    return "；".join(keep[:2])


def floor_sort_key(f):
    """楼层排序键：数字优先按大小（-1 < 1 < 2），非数字排在后面按字典序。"""
    s = (f or "").strip()
    try:
        return (0, int(s), "")
    except ValueError:
        return (1, 0, s)


def join_floors(floors):
    """把一簇点的楼层拼成一个字符串，确定性去重 + 升序。

    为什么要排序：合并后的 `f` 会进 `task-points.json`，前端按它分组、按字符串排序；
    `"1,2"` 与 `"2,1"` 是同一件事却排成两个位置，图上看着像两种楼层。
    为什么先拆分再收：合并链上可能已经带着 `"1,2"` 这种多值串（她那份的 `fl`
    有时本身就是多层），直接去重会把 `"1,2"` 当成一个整体，跟 `"2"` 并成 `"1,2,2"`。
    """
    out = []
    for x in floors:
        for part in str(x or "").replace("，", ",").split(","):
            part = part.strip()
            if part and part not in out:
                out.append(part)
    out.sort(key=floor_sort_key)
    return ",".join(out)


def fold(cluster):
    """把一簇点合成一个。

    坐标规则（重要，别改成加权平均）：**只用我们那份的坐标**。
    我们的点来自游戏地图文件里 zone 的中心，是真实几何；她的点是人工标的。
    v1.2.39 前那批「中位差 35.8‰」的统计是在错位坐标系下量的，现在重测只有 4.1‰，
    但**这条规则不变**：加权平均会造出一个「两边都偏离」的中间值 ——
    两个点里本来有一个是对的，平均完两个都不对，用户实测能看出来（他走过这些点）。
    她那份只贡献：描述（有时比我们的详细）、楼层、物品 id、步骤类型。
    """
    if len(cluster) == 1:
        return cluster[0]
    mine = [c for c in cluster if c["s"] & MINE]
    # 有我们坐标就用我们的；没有（她 + 我们补出来的）就退回「坐标最靠前的那个」——
    # 不能拿她的坐标去平均，见上面。s3 点也一样，s3 的坐标本来就是我们的。
    base = dict(mine[0] if mine else cluster[0])
    if mine:
        base["u"], base["v"] = mine[0]["u"], mine[0]["v"]
    base["s"] = 0
    floors, descs, polys, types, items = [], [], [], [], []
    opt = False
    for c in cluster:
        base["s"] |= c["s"]
        if c.get("f") and c["f"] not in floors:
            floors.append(c["f"])
        if c.get("d") and c["d"] not in descs:
            descs.append(c["d"])
        if c.get("p"):
            polys.append(c["p"])
        if c.get("ty"):
            types.append(c["ty"])
        for x in c.get("it") or []:
            if x not in items:
                items.append(x)
        opt = opt or bool(c.get("o"))
    base["f"] = join_floors(floors)
    base["d"] = pick_desc(descs)
    if polys:
        base["p"] = polys[0]
    else:
        base.pop("p", None)
    if types:
        base["ty"] = types[0]
    if items:
        base["it"] = items
    if opt:
        base["o"] = True
    base.pop("_w", None)
    return base


def load_multi_floor_maps():
    """`maps.json` 里**真正按楼层拆底图**的图，归一到她那份的命名（canon_map）。

    判据是「底图有几个不同的层」，不是「有几个 Floors 条目」：
    只有 `Floors` 里各层的 `(Image, Svg, Group, SvgGroup)` 去重后 ≥2，才说明 1 层和 2 层
    画在**两张不同的图**上，合并 = 把两层的信息压成一个（跑到楼上找不到东西）。

    v1.3.10 之前按 `len(Floors) >= 2` 判，把两种完全不同的情形混成了一种：
      - 真正拆底图的：`factory4_day/night` 4 层 4 个不同 `Group`/`SvgGroup`、
        `laboratory`（及 `the-lab` / `lab` / `labs` 等别名）3 层 3 个不同 `Image`/`Svg`、
        `icebreaker` 16 层 16 个不同 `Image`；
      - 其实只有一张平面图的：`tarkovstreets`、`rezervbase` 各有 6 个 `Floors`，但 6 层的
        `Image` 全一样、且都没有 `Svg`/`Group`/`SvgGroup`（去重后 = 1）。
        街区就是这么工作的 —— 整张图叠画在一层底图上，`f` 只是「楼层标注」。
        把它们误判成多层图，就会白白关掉 `allow_cross_floor`：储备站「储备专家」同一个军械库
        两边分别标成 `2` 层 / `4` 层、坐标只差 2.9‰，被楼层判据挡在门外，图上并排两个圈。
    街区 / 海关 / 森林这些 `Floors` 为空的是**单层平面图**：所有楼层同画在一张图上，
    `f='1'` 与 `f='2'` 只是「同一张图里的不同层」，同描述的点可以合（见 her_dedup / cross_pass）。
    """
    raw = load("maps.json")
    if not isinstance(raw, dict):
        return set()
    out = set()
    for k, v in raw.items():
        if not isinstance(v, dict):
            continue
        bases = {
            (fl.get("Image") or "", fl.get("Svg") or "",
             fl.get("Group") or "", fl.get("SvgGroup") or "")
            for fl in (v.get("Floors") or []) if isinstance(fl, dict)
        }
        if len(bases) >= 2:
            out.add(canon_map(k))
    return out


def main():
    tasks = load_tasks()
    ours = load("task-steps.json").get("maps") or {}
    hers = load("yx-taskpoints.json") or {}
    names = load_item_names()
    multi_floor_maps = load_multi_floor_maps()

    maps = {}
    buckets = {}      # (map, task, floor) -> [point]
    for mp, arr in ours.items():
        for p in arr:
            tid = p.get("t")
            if not tid:
                continue
            d = (p.get("d") or "").strip()
            pt = {
                "t": tid, "u": p["u"], "v": p["v"],
                # 我们这边没有楼层（`h` 是 zone 的 top/bottom 高度，不是楼层）。
                # 归到她那份的命名（factory4_day/night 都算 factory），同图同任务的点才能合成一簇。
                "f": "",
                "d": d,
                "s": MINE,
                "_w": W_MINE,
            }
            if p.get("i") is not None:
                pt["i"] = p["i"]
            if p.get("p"):
                pt["p"] = p["p"]
            if p.get("ty"):
                pt["ty"] = p["ty"]
            if p.get("o"):
                pt["o"] = True
            # g / k / tt 是「悬停卡片里的攻略图」和「本图第几个点」，v1.1.71 合并时漏拷了，
            # 结果合并后 0 个点带图 —— 悬停只剩文字。这三个必须原样带过去。
            if p.get("g"):
                pt["g"] = p["g"]
            if p.get("k") is not None:
                pt["k"] = p["k"]
            if p.get("tt") is not None:
                pt["tt"] = p["tt"]
            it = sniff_items(d, names)
            if it:
                pt["it"] = it
            buckets.setdefault((canon_map(mp), tid), []).append(pt)

    for mp, arr in hers.items():
        for p in arr:
            tid = p.get("task")
            if not tid or tid not in tasks:
                continue      # 库里没有的赛季/变体任务，认不出名字，丢掉
            d = (p.get("d") or "").strip() or (p.get("n") or "").strip()
            pt = {
                "t": tid, "u": p["u"], "v": p["v"],
                "f": norm_floor(p.get("fl")),
                "d": d,
                "s": HERS,
                "_w": 1.0 - W_MINE,
            }
            if p.get("p"):
                pt["p"] = p["p"]
            it = sniff_items(d, names)
            if it:
                pt["it"] = it
            buckets.setdefault((mp, tid), []).append(pt)

    total_in = sum(len(v) for v in buckets.values())
    for (mp, tid), pts in buckets.items():
        # 只做「同源去重」：把同一来源、同一任务、坐标几乎相同的多个点合成一个
        # （我们那份最典型 —— 一个目标挂 4~5 个 zone，中心点全一样；
        #  实测海关「化学品-4」「出于好奇」「大客户」三个任务在 (0.2030,0.4234) 各叠了两条）。
        by_src = {}
        for p in pts:
            by_src.setdefault(p["s"], []).append(p)
        # 第一步：同源去重（我们自己一个目标常挂 4~5 个 zone，中心点全一样）
        mine = merge_bucket(by_src.get(MINE, []))
        # 单层平面图（街区等）上，同任务同描述跨楼层是同一处标了两层 → 允许合并。
        # 多层图必须逐层保留，见 her_dedup 的 docstring。
        hers = her_dedup(by_src.get(HERS, []), allow_cross_floor=(mp not in multi_floor_maps))
        # 第二步：跨来源就近配对，把「同一步骤被两份数据各画一遍」合成一个点
        merged = pair_sources(mine, hers)
        # 第三步：一对一配对的收尾 —— 把跨源、坐标几乎重合的残留并掉
        # （v1.3.10 起带 30‰ 同描述档；allow_cross_floor 只给单层平面图开，见 cross_pass）
        merged = cross_pass(merged, allow_cross_floor=(mp not in multi_floor_maps))
        # 楼层补全：我们的点没楼层，用同图同任务里她最近的点（25‰ 内）补上
        merged = inherit_floor(merged)
        for m in merged:
            m.pop("_w", None)
        maps.setdefault(mp, []).extend(merged)

    # 每张图按坐标排序，前端渲染顺序稳定
    out_maps = {}
    for mp, arr in maps.items():
        arr.sort(key=lambda q: (q.get("t") or "", q.get("f") or "", q["u"], q["v"]))
        targets = OUT_ALIAS.get(mp) or [mp]
        for key in targets:
            # 同一个点对象被多张图共用是安全的：前端只读、不改；落盘时 json.dump 会展开成多份。
            out_maps.setdefault(key, []).extend(arr)

    tasknames = {}
    for mp, arr in out_maps.items():
        for p in arr:
            tasknames[p["t"]] = tasks.get(p["t"], {}).get("name") or p["t"]

    out = {
        "updated": "",
        "maps": out_maps,
        "tasks": tasknames,
    }
    with io.open("task-points.json", "w", encoding="utf-8", newline="\n") as f:
        json.dump(out, f, ensure_ascii=False, separators=(",", ":"))

    stat = {"our": 0, "her": 0, "both": 0}
    fl = 0
    tot = 0
    # 统计只用合并后的 maps（去重过的），不用 out_maps —— 后者按 OUT_ALIAS 摊开了，
    # 工厂/中心区的点会被数两遍。
    for mp, arr in maps.items():
        for p in arr:
            tot += 1
            if p.get("f"):
                fl += 1
            s = p["s"]
            if s == MINE:
                stat["our"] += 1
            elif s == HERS:
                stat["her"] += 1
            else:
                stat["both"] += 1
    print("输入点位 %d（合并前）→ 输出 %d（合并后）" % (total_in, tot))
    print("  只来自我们的 %d / 只来自另一份 %d / 两边合成 %d" % (stat["our"], stat["her"], stat["both"]))
    print("  带楼层 %d / %d（%.0f%%）" % (fl, tot, 100.0 * fl / max(1, tot)))
    print("  合并图数 %d，输出图键 %d，任务数 %d" % (len(maps), len(out_maps), len(tasknames)))


if __name__ == "__main__":
    sys.exit(main())
