import urllib.request, io
from PIL import Image
UA = {"User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"}
for xy in [(4,4),(2,6),(6,2),(0,7)]:
    u = f"https://assets.tarkov.dev/maps/labs_v4/1st/3/{xy[0]}/{xy[1]}.png"
    try:
        d = urllib.request.urlopen(urllib.request.Request(u, headers=UA), timeout=30).read()
        im = Image.open(io.BytesIO(d))
        ext = im.convert("RGB").getextrema()
        print(xy, len(d), im.size, im.mode, "extrema", ext)
    except Exception as e:
        print(xy, "ERR", e)
