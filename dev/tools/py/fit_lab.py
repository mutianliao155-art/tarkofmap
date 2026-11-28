
import json, os, re, statistics
import numpy as np
W = r"C:/Users/XOS/Documents/deepseek-harness/default-workspace"
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
ex = json.load(open(os.path.join(D,"extracts.json"), encoding="utf-8"))
maps = json.load(open(os.path.join(D,"maps.json"), encoding="utf-8"))
def norm(s):
    return re.sub(r"[\s()（）·,，、:：/]+","",(s or "").replace("（","(").replace("）",")"))
def fit(pairs):
    rows=np.array([[p[0],p[1],1.0] for p in pairs]); us=np.array([p[2] for p in pairs]); vs=np.array([p[3] for p in pairs])
    au,_,_,_ = np.linalg.lstsq(rows,us,rcond=None); av,_,_,_ = np.linalg.lstsq(rows,vs,rcond=None)
    eu = rows@au - us; ev = rows@av - vs
    return au,av,eu,ev
for mid, tid, key in [("laboratory","5b0fc42d86f7744a585f9105","laboratory"),("labyrinth","6733700029c367a3d40b02af","labyrinth"),("icebreaker","69af492a4819ea4ba10a69c5","icebreaker")]:
    md = json.load(open(os.path.join(W,"eft_mapjson",tid+".json"), encoding="utf-8"))
    mk = md.get("markers") or []
    our = ex.get(key) or []
    theirs = [m for m in mk if m.get("x") is not None]
    byname = {}
    for m in theirs: byname.setdefault(norm(m.get("title")), []).append(m)
    pairs=[]
    for e in our:
        c = byname.get(norm(e.get("name")))
        if c:
            m = c[0]; pairs.append((float(m["x"]), float(m["y"]), float(e["u"]), float(e["v"])))
    print("==", mid, "our exits", len(our), "their markers", len(mk), "matched", len(pairs))
    if len(pairs) >= 3:
        au,av,eu,ev = fit(pairs)
        mp = maps[key]['Width'], maps[key]['Height']
        print("   fit u = %.3e*%.0f + ..." % (au[0], 1))
        print("   fit u coeff sx=%.6e sy=%.6e c=%.4f" % (au[0],au[1],au[2]))
        print("   fit v coeff sx=%.6e sy=%.6e c=%.4f" % (av[0],av[1],av[2]))
        print("   median err in our px: %.1f %.1f (W,H=%s)" % (statistics.median(np.abs(eu))*mp[0], statistics.median(np.abs(ev))*mp[1], mp))
