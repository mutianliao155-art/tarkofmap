"""把滢汐助手（yx-helper）地图里的「任务点位」抽成我们程序用的 yx-taskpoints.json。

## ⚠️ 坐标系：必须走 world 中转，不能直接拿像素归一化

她那边 marker 的 x/y 是**她自己的 svg 像素坐标**，不是归一化值；各张图的底图尺寸
和朝向都不同（海关 2400×1200、森林 2800×2800、海岸线 1700×1100 …），而且她的底图
和我们的 `maps/*.svg` 不是同一张图 —— 直接 `u = x / floor.width` 会得到一个
「她的底图坐标系」下的归一化值，贴到我们的底图上就整体偏移。

v1.2.39 之前的版本就是这么写的：只有森林（她的 2800×2800 恰好和 eftarkov 一致）
看起来对，其余 11 张图的点位普遍偏 3%~10%。「铁鸟坠落」第二个点（伐木场那辆
皮卡后备箱里的陀螺仪）落在白厂房西北 3% 的空地上，就是这条 bug。

正确管线与 `tools/convert-yx-markers.py` 完全一致（那份 POI 图层一直是对的）：
    她的 (x, y) --locator 反解--> world (wx, wz) --maps.json 标定--> 我们的 (u, v)

她每张图的 json 都带 `locator`（originX/originY/xFromX/xFromZ/yFromX/yFromZ），
允许带旋转，所以解 2×2 线性方程组，不写死常数。

用法：
    python tools/convert-yx-taskpoints.py [源 zip 或 maps 目录] [输出文件]
默认自动挑 D:\\Users\\XOS\\Downloads\\ 下最新的 1.0.7/1.0.8 zip，
没有就用 D:\\dsh-work\\yx-helper\\app\\data\\maps，写程序目录下的 yx-taskpoints.json。
"""
import glob
import io
import json
import os
import sys
import zipfile

MAP_ID = {
    "customs": "bigmap",
    "factory": "factory",
    "ground-zero": "sandbox",
    "icebreaker": "icebreaker",
    "interchange": "interchange",
    "labs": "laboratory",
    "labyrinth": "labyrinth",
    "lighthouse": "lighthouse",
    "reserve": "rezervbase",
    "shoreline": "shoreline",
    "streets": "tarkovstreets",
    "woods": "woods",
}
SKIP = ("index.json", "locators.json")


def pick_source(explicit):
    if explicit:
        return explicit
    cands = sorted(glob.glob(r"D:\Users\XOS\Downloads\*.zip"))
    cands = [p for p in cands if "1.0.7" in p or "1.0.8" in p or "1.0.9" in p or "1.1.1" in p]
    if cands:
        return cands[-1]
    return r"D:\dsh-work\yx-helper\app\data\maps"


def load_maps(src):
    """返回 [(name, data)]。"""
    if src.lower().endswith(".zip"):
        z = zipfile.ZipFile(src)
        out = []
        for n in sorted(z.namelist()):
            if not n.startswith("app/data/maps/") or not n.endswith(".json"):
                continue
            if n.count("/") != 3:
                continue
            name = n.split("/")[-1]
            if name in SKIP:
                continue
            out.append((name, json.loads(z.read(n).decode("utf-8", "replace"))))
        return out
    out = []
    for name in sorted(os.listdir(src)):
        if not name.endswith(".json") or name in SKIP:
            continue
        with io.open(os.path.join(src, name), encoding="utf-8") as fh:
            out.append((name, json.load(fh)))
    return out


def solve_world(x, y, loc):
    """从她的 svg 像素反解 world 坐标（与 convert-yx-markers.py 同一套）。

    她的 locator 有两种写法，都要认：
      - 新格式：xFromX / xFromZ / yFromX / yFromZ（允许旋转，解 2×2 方程）
      - 老格式：只有 scaleX / scaleZ（纯缩放，没有旋转）—— 中心区 ground-zero.json 就是这种，
        以前只认 xFromX 导致那一整张图的点全算错、24 个被当越界丢掉。
    """
    ox = float(loc.get("originX", 0))
    oy = float(loc.get("originY", 0))
    if "xFromX" in loc or "yFromZ" in loc:
        ax = float(loc.get("xFromX", 1))
        az = float(loc.get("xFromZ", 0))
        bx = float(loc.get("yFromX", 0))
        bz = float(loc.get("yFromZ", 1))
    else:
        ax = float(loc.get("scaleX", 1))
        az = 0.0
        bx = 0.0
        bz = float(loc.get("scaleZ", 1))
    det = ax * bz - az * bx
    if abs(det) < 1e-12:
        return None
    dx, dy = x - ox, y - oy
    return (dx * bz - dy * az) / det, (ax * dy - bx * dx) / det


def our_calib(maps, our_id):
    """我们的标定一律化成六系数仿射：
        u = wx*A + wz*B + C     v = wx*D + wz*E + F
    老图只写 X0/Z0/X1/Z1 的，先化成同一组系数。"""
    cal = maps.get(our_id)
    if not cal:
        return None
    try:
        if "A" in cal:
            return (float(cal["A"]), float(cal.get("B") or 0), float(cal["C"]),
                    float(cal.get("D") or 0), float(cal["E"]), float(cal["F"]))
        x0 = float(cal["X0"])
        z0 = float(cal["Z0"])
        x1 = float(cal["X1"])
        z1 = float(cal["Z1"])
        if abs(x1 - x0) < 1e-9 or abs(z1 - z0) < 1e-9:
            return None
        return (1.0 / (x1 - x0), 0.0, -x0 / (x1 - x0),
                0.0, 1.0 / (z1 - z0), -z0 / (z1 - z0))
    except (KeyError, ValueError, TypeError):
        return None


def main():
    root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    src = pick_source(sys.argv[1] if len(sys.argv) > 1 else "")
    dst = sys.argv[2] if len(sys.argv) > 2 else "yx-taskpoints.json"
    if not os.path.isabs(dst):
        dst = os.path.join(root, dst)

    with io.open(os.path.join(root, "maps.json"), encoding="utf-8-sig") as fh:
        maps = json.load(fh)

    out = {}
    seen = set()
    stats = {}
    dropped = {}
    for name, data in load_maps(src):
        mid = MAP_ID.get(data.get("id") or "")
        if not mid:
            stats[name] = "skip(no map)"
            continue
        loc = data.get("locator") or {}
        if not loc:
            stats[name] = "skip(no locator)"
            continue
        cal = our_calib(maps, mid)
        if not cal:
            stats[name] = "skip(our map missing)"
            continue
        a, b, cc, d, e, f_ = cal
        rows = out.setdefault(mid, [])
        kept = bad = 0
        for m in data.get("markers") or []:
            task = (m.get("taskId") or "").strip()
            if not task:
                continue

            def to_uv(px, py):
                w = solve_world(float(px), float(py), loc)
                if not w:
                    return None
                u = w[0] * a + w[1] * b + cc
                v = w[0] * d + w[1] * e + f_
                if not (-0.02 <= u <= 1.02 and -0.02 <= v <= 1.02):
                    return None
                return u, v

            xy = to_uv(m.get("x") or 0, m.get("y") or 0)
            if not xy:
                bad += 1
                continue
            u, v = xy
            title = (m.get("title") or "").strip()
            obj = (m.get("objectiveText") or m.get("description") or "").strip()
            key = (mid, task, round(u, 4), round(v, 4), title)
            if key in seen:
                continue
            seen.add(key)
            row = {
                "u": round(u, 5),
                "v": round(v, 5),
                "n": title,
                "task": task,
                "k": (m.get("category") or "").strip(),
                "fl": str(m.get("floor") or ""),
            }
            if obj:
                row["d"] = obj
            poly = []
            for p in (m.get("areaPoints") or []):
                px = p.get("x") if isinstance(p, dict) else None
                py = p.get("y") if isinstance(p, dict) else None
                if px is None or py is None:
                    poly = []
                    break
                q = to_uv(px, py)
                if not q:
                    poly = []
                    break
                poly.append([round(q[0], 5), round(q[1], 5)])
            if len(poly) >= 3:
                row["p"] = poly
            rows.append(row)
            kept += 1
        stats[mid] = kept
        if bad:
            dropped[mid] = bad

    total = sum(len(v) for v in out.values())
    with io.open(dst, "w", encoding="utf-8", newline="\n") as fh:
        fh.write(json.dumps(out, ensure_ascii=False, separators=(",", ":"), sort_keys=True))
        fh.write("\n")
    print("src:", src)
    print("maps:", json.dumps(stats, ensure_ascii=False))
    if dropped:
        print("越界丢弃:", json.dumps(dropped, ensure_ascii=False))
    print("total task points:", total, "->", dst, os.path.getsize(dst), "bytes")


if __name__ == "__main__":
    main()
