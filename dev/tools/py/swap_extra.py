
import json, re, os, shutil
import importlib.util
W = r"C:/Users/XOS/Documents/deepseek-harness/default-workspace"
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
spec = importlib.util.spec_from_file_location("swap", os.path.join(W, "swap_basemaps.py"))
# reuse functions without re-running the module body: copy the two functions here instead
src = open(os.path.join(W, "swap_basemaps.py"), encoding="utf-8").read()
ns = {}
exec(src.split("done = set()")[0], ns)
cfg, matrix_for, transform_svg = ns["cfg"], ns["matrix_for"], ns["transform_svg"]

maps = json.load(open(os.path.join(D, "maps.json"), encoding="utf-8"))

jobs = [
    ("laboratory", "maps/floor-17.png", "5b0fc42d86f7744a585f9105", "-1", "maps/Lab-Underground.svg"),
    ("laboratory", "maps/floor-18.png", "5b0fc42d86f7744a585f9105", "1",  "maps/Lab-First.svg"),
    ("laboratory", "maps/floor-16.png", "5b0fc42d86f7744a585f9105", "2",  "maps/Lab-Second.svg"),
    ("labyrinth",  None,               "6733700029c367a3d40b02af", "1",  "maps/Labyrinth.svg"),
]
for mid, fimg, tid, key, outname in jobs:
    mp = maps[mid]
    if fimg:
        mp = next(f for f in mp["Floors"] if f["Image"] == fimg)
    srcfile = os.path.join(W, "eft_svg", tid + "_" + key + ".svg")
    text = open(srcfile, encoding="utf-8").read()
    out, info = transform_svg(text, mp, cfg[tid])
    dst = os.path.join(D, outname.replace("/", os.sep))
    open(dst, "w", encoding="utf-8").write(out)
    print(outname, "%.0fKB" % (os.path.getsize(dst)/1024), "vb", info[0], info[1], "mtx", ["%.5f" % x for x in info[2:]])
