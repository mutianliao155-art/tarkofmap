
import json, os, re, statistics
import numpy as np
W = r"C:/Users/XOS/Documents/deepseek-harness/default-workspace"
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
ex = json.load(open(os.path.join(D,"extracts.json"), encoding="utf-8"))
dr = json.load(open(os.path.join(D,"doors.json"), encoding="utf-8"))
maps = json.load(open(os.path.join(D,"maps.json"), encoding="utf-8"))
def norm(s):
    s = (s or "").replace("（","(").replace("）",")")
    s = re.sub(r"\(\d+\s*处\)","",s)
    return re.sub(r"[\s()（）·,，、:：/]+","",s)
def fit(pairs):
    rows=np.array([[p[0],p[1],1.0] for p in pairs]); us=np.array([p[2] for p in pairs]); vs=np.array([p[3] for p in pairs])
    au=np.linalg.lstsq(rows,us,rcond=None)[0]; av=np.linalg.lstsq(rows,vs,rcond=None)[0]
    return au,av,rows@au-us,rows@av-vs
for mid, tid, key in [("laboratory","5b0fc42d86f7744a585f9105","laboratory"),("labyrinth","6733700029c367a3d40b02af","labyrinth"),("icebreaker","69af492a4819ea4ba10a69c5","icebreaker")]:
    md = json.load(open(os.path.join(W,"eft_mapjson",tid+".json"), encoding="utf-8"))
    mk = [m for m in (md.get("markers") or []) if m.get("x") is not None]
    byname = {}
    for m in mk: byname.setdefault(norm(m.get("title")), []).append(m)
    Wd, Hd = maps[key]["Width"], maps[key]["Height"]
    pairs = []
    for e in (ex.get(key) or []):
        c = byname.get(norm(e.get("name")))
        if c: pairs.append((float(c[0]["x"]), float(c[0]["y"]), float(e["u"]), float(e["v"]), "exit:"+e["name"], c[0].get("floor_key")))
    seen=set()
    for d in (dr.get(key) or []):
        nm = norm(d["n"])
        c = byname.get(nm) or byname.get(nm+"1")
        if c and (nm not in seen):
            seen.add(nm); pairs.append((float(c[0]["x"]), float(c[0]["y"]), float(d["u"]), float(d["v"]), "door:"+d["n"], c[0].get("floor_key")))
    print("==", mid, "pairs", len(pairs), "Wh", Wd, Hd)
    if len(pairs) >= 3:
        au,av,eu,ev = fit(pairs)
        print("  matrix us px: a=%.6f b=%.6f c=%.3f | v: d=%.6f e=%.6f f=%.3f" % (au[0]*Wd, au[1]*Wd, au[2]*Wd, av[0]*Hd, av[1]*Hd, av[2]*Hd))
        for p,e1,e2 in zip(pairs,eu,ev):
            print("   %-28s floor=%s dx=%6.1f dy=%6.1f" % (p[4][:26], p[5], e1*Wd, e2*Hd))
        print("  median |dx| %.1f |dy| %.1f" % (statistics.median(np.abs(eu))*Wd, statistics.median(np.abs(ev))*Hd))
