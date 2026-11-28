
import re, os
W = r"C:/Users/XOS/Documents/deepseek-harness/default-workspace"
for tid in ("5b0fc42d86f7744a585f9105", "69af492a4819ea4ba10a69c5", "6733700029c367a3d40b02af"):
    for n in ("1", "2"):
        p = os.path.join(W, "eft_svg", tid + "_" + n + ".svg")
        if not os.path.exists(p): continue
        t = open(p, encoding="utf-8").read()
        vb = re.search(r'viewBox="([^"]+)"', t)
        gs = re.findall(r'<g[^>]*\bid="([^"]+)"[^>]*(?:style="([^"]*)")?[^>]*>', t)
        ids = [g[0] for g in gs]
        disp = [(g[0], g[1]) for g in gs if g[1] and "display" in g[1]]
        print(tid[:6], n, "vb", vb.group(1) if vb else None, "groups", len(ids), ids[:14], "hidden", disp[:8])
