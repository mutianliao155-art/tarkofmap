import json, sys
from PIL import Image, ImageDraw
rect = json.loads(sys.argv[1])
im = Image.open(r"C:/Users/XOS/Desktop/自定义/塔科夫地图/dev/shots/scan-howto.png").convert("RGB")
d = ImageDraw.Draw(im)
k = rect["dpr"]
x, y, w, h = rect["x"]*k, rect["y"]*k, rect["w"]*k, rect["h"]*k
pad = 6
d.rounded_rectangle([x-pad, y-pad, x+w+pad, y+h+pad], radius=10, outline=(255,212,59), width=3)
d.line([x+w+pad+2, y+h/2, x+w+pad+34, y+h/2], fill=(255,212,59), width=3)
d.polygon([(x+w+pad+40, y+h/2), (x+w+pad+28, y+h/2-8), (x+w+pad+28, y+h/2+8)], fill=(255,212,59))
im.save(r"C:/Users/XOS/Desktop/自定义/塔科夫地图/dev/shots/scan-howto.png")
print("ok", im.size)
