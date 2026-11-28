
import json, re, os, shutil
W = r"C:/Users/XOS/Documents/deepseek-harness/default-workspace"
D = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
maps = json.load(open(os.path.join(D, "maps.json"), encoding="utf-8"))
loc = open(os.path.join(W, "eft_locator.js"), encoding="utf-8").read()
cfg = {}
for m in re.finditer(r"'([0-9a-f]{24})':\s*\{([\s\S]*?)\n    \},?", loc):
    b = m.group(2)
    def g(k):
        mm = re.search(k + r":\s*(-?[0-9.]+)", b); return float(mm.group(1)) if mm else None
    cfg[m.group(1)] = dict(ox=g("originX"), oy=g("originY"),
        sxx=(g("xFromX") if g("xFromX") is not None else g("scaleX")) or 0.0,
        sxz=g("xFromZ") or 0.0, syx=g("yFromX") or 0.0,
        syz=(g("yFromZ") if g("yFromZ") is not None else g("scaleZ")) or 0.0)
alias = {
 "maps/Customs.svg": "56f40101d2720b2a4d8b45d6",
 "maps/Factory.svg": "55f2d3fd4bdc2d5f408b4567",
 "maps/GroundZero.svg": "653e6760052c01c1c805532f",
 "maps/Interchange.svg": "5714dbc024597771384a510d",
 "maps/Lighthouse.svg": "5704e4dad2720bb55b8b4567",
 "maps/Reserve.svg": "5704e5fad2720bc05b8b4567",
 "maps/Shoreline.svg": "5704e554d2720bac5b8b456e",
 "maps/StreetsOfTarkov.svg": "5714dc692459777137212e12",
 "maps/Woods.svg": "5704e3c2d2720bac5b8b4567",
}
def matrix_for(mp, c):
    A, B, C, Dd, E, F = (mp[k] for k in "ABCDEF")
    Wd, Hd = mp["Width"], mp["Height"]
    ox, oy = c["ox"], c["oy"]
    sxx, sxz, syx, syz = c["sxx"], c["sxz"], c["syx"], c["syz"]
    det = sxx * syz - sxz * syx
    a = Wd * (A * syz - B * syx) / det
    cc = Wd * (-A * sxz + B * sxx) / det
    e = Wd * (A * (-syz * ox + sxz * oy) / det + B * (syx * ox - sxx * oy) / det + C)
    b = Hd * (Dd * syz - E * syx) / det
    d = Hd * (-Dd * sxz + E * sxx) / det
    f = Hd * (Dd * (-syz * ox + sxz * oy) / det + E * (syx * ox - sxx * oy) / det + F)
    return (a, b, cc, d, e, f)

def transform_svg(text, mp, c):
    root = re.search(r"<svg\b[^>]*>", text)
    tag = root.group(0)
    vb = re.search(r'viewBox="([-\d.]+) ([-\d.]+) ([-\d.]+) ([-\d.]+)"', tag)
    minx, miny = (float(vb.group(1)), float(vb.group(2))) if vb else (0.0, 0.0)
    newtag = re.sub(r'\s(?:width|height)="[^"]*"', "", tag)
    newtag = re.sub(r'\sviewBox="[^"]*"', "", newtag)
    newtag = newtag[:-1].rstrip() + ' viewBox="0 0 %s %s">' % (round(mp["Width"], 4), round(mp["Height"], 4))
    body = text[root.end():]
    close = body.rfind("</svg>")
    inner = body[:close]
    a, b, cc, d, e, f = matrix_for(mp, c)
    out = text[:root.start()] + newtag
    out += '<g transform="matrix(%.12g,%.12g,%.12g,%.12g,%.12g,%.12g)">' % (a, b, cc, d, e, f)
    out += '<g transform="translate(%s,%s)">' % (-minx, -miny)
    out += inner + "</g></g>" + body[close:]
    return out, (minx, miny, a, b, cc, d, e, f)

done = set()
for mid, mp in maps.items():
    image = mp.get("Image")
    if image not in alias or image in done: continue
    done.add(image)
    tid = alias[image]
    src = os.path.join(W, "eft_svg", tid + "_1.svg")
    text = open(src, encoding="utf-8").read()
    out, info = transform_svg(text, mp, cfg[tid])
    dst = os.path.join(D, image.replace("/", os.sep))
    bak = os.path.join(W, "svg_backup", os.path.basename(image))
    if not os.path.exists(bak):
        shutil.copy2(dst, bak)
    open(dst, "w", encoding="utf-8").write(out)
    print(image, "vb", info[0], info[1], "mtx", ["%.5f" % x for x in info[2:]])
