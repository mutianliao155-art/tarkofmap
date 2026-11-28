
import re
for label, p in [("installed", r"C:/Users/XOS/Desktop/自定义/塔科夫地图/maps/Factory.svg"),
                 ("orig", r"C:/Users/XOS/Documents/deepseek-harness/default-workspace/eft_svg/55f2d3fd4bdc2d5f408b4567_1.svg")]:
    t = open(p, encoding="utf-8").read()
    print("==", label, len(t))
    print(t[:700].replace("\n", " "))
    for m in re.finditer(r'<g[^>]*\bid="([^"]+)"[^>]*>', t):
        if m.start() < 6000:
            print("  G", m.group(1), "|", m.group(0)[:160])
