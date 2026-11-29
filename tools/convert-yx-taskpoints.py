"""把滢汐助手（yx-helper）地图里的「任务点位」抽成我们程序用的 yx-taskpoints.json。

她的 maps/<map>.json 里每个 marker 若带 taskId，就是某个任务的目标点；
x/y 是底图像素坐标（floors[].width/height，海关等 2400x1200），
我们统一按底图尺寸归一化到 0..1（和 yx-markers.json 的 u/v 一致），
前端再把 0..1 乘 100 画进 0..100 的 viewBox。

她的地图 id → 我们的 mapID（与 yx-markers.json 的 key 一致）。
terminal（码头）我们没有对应底图，跳过。

源可以是新版安装包 zip，也可以是解开的 data/maps 目录。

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
    cands = [p for p in cands if "1.0.7" in p or "1.0.8" in p]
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


def main():
    src = pick_source(sys.argv[1] if len(sys.argv) > 1 else "")
    dst = sys.argv[2] if len(sys.argv) > 2 else "yx-taskpoints.json"
    if not os.path.isabs(dst):
        dst = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), dst)

    out = {}
    seen = set()
    stats = {}
    for name, data in load_maps(src):
        mid = MAP_ID.get(data.get("id") or "")
        if not mid:
            stats[name] = "skip(no map)"
            continue
        sizes = {}
        for floor in data.get("floors") or []:
            w = float(floor.get("width") or 0)
            h = float(floor.get("height") or 0)
            if w > 0 and h > 0:
                sizes[str(floor.get("key"))] = (w, h)
        fallback = next(iter(sizes.values())) if sizes else (2400.0, 1200.0)
        rows = out.setdefault(mid, [])
        kept = 0
        for m in data.get("markers") or []:
            task = (m.get("taskId") or "").strip()
            if not task:
                continue
            w, h = sizes.get(str(m.get("floor")), fallback)
            u = float(m.get("x") or 0) / w
            v = float(m.get("y") or 0) / h
            if not (0.0 <= u <= 1.0 and 0.0 <= v <= 1.0):
                continue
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
            pts = m.get("areaPoints") or []
            if len(pts) >= 3:
                poly = []
                for p in pts:
                    px = float(p.get("x") or 0) / w
                    py = float(p.get("y") or 0) / h
                    if 0.0 <= px <= 1.0 and 0.0 <= py <= 1.0:
                        poly.append([round(px, 5), round(py, 5)])
                if len(poly) >= 3:
                    row["p"] = poly
            rows.append(row)
            kept += 1
        stats[mid] = kept
    total = sum(len(v) for v in out.values())
    with io.open(dst, "w", encoding="utf-8", newline="\n") as fh:
        fh.write(json.dumps(out, ensure_ascii=False, separators=(",", ":"), sort_keys=True))
        fh.write("\n")
    print("src:", src)
    print("maps:", json.dumps(stats, ensure_ascii=False))
    print("total task points:", total, "->", dst, os.path.getsize(dst), "bytes")


if __name__ == "__main__":
    main()