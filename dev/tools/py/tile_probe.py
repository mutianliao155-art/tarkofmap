import urllib.request, io
u = "https://assets.tarkov.dev/maps/labs_v4/1st/3/0/0.png"
req = urllib.request.Request(u, headers={"User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"})
d = urllib.request.urlopen(req, timeout=30).read()
print(len(d), d[:8].hex())
try:
    from PIL import Image
    im = Image.open(io.BytesIO(d)); print(im.size, im.mode)
except Exception as e:
    print("pil", e)
