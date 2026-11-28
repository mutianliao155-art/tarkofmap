from PIL import Image, ImageDraw
import os, math

S = 512
BG1, BG2 = (9, 20, 25), (18, 40, 48)
TEAL, DARK, AMBER = (124, 247, 196), (4, 18, 14), (255, 212, 59)

img = Image.new("RGBA", (S, S), (0, 0, 0, 0))
d = ImageDraw.Draw(img)
grad = Image.new("RGB", (1, S))
for y in range(S):
    t = y / (S - 1)
    grad.putpixel((0, y), tuple(int(BG1[i] + (BG2[i] - BG1[i]) * t) for i in range(3)))
grad = grad.resize((S, S))
mask = Image.new("L", (S, S), 0)
ImageDraw.Draw(mask).rounded_rectangle([8, 8, S - 8, S - 8], radius=104, fill=255)
img.paste(grad, (0, 0), mask)

grid = Image.new("RGBA", (S, S), (0, 0, 0, 0))
gd = ImageDraw.Draw(grid)
for x in range(64, S, 64):
    gd.line([(x, 14), (x, S - 14)], fill=(124, 247, 196, 18), width=2)
for y in range(64, S, 64):
    gd.line([(14, y), (S - 14, y)], fill=(124, 247, 196, 18), width=2)
img.alpha_composite(Image.composite(grid, Image.new("RGBA", (S, S), (0, 0, 0, 0)), mask))

route = [(96, 404), (196, 336), (196, 252), (300, 210), (352, 158)]
d.line(route, fill=DARK, width=50, joint="curve")
d.line(route, fill=TEAL, width=28, joint="curve")

d.ellipse([96 - 23, 404 - 23, 96 + 23, 404 + 23], fill=DARK)
d.ellipse([96 - 16, 404 - 16, 96 + 16, 404 + 16], fill=AMBER)

ang = math.radians(45)
dx, dy = math.cos(ang), -math.sin(ang)
px, py = -dy, dx
tip = (438, 74)
base = (tip[0] - dx * 92, tip[1] - dy * 92)
c1 = (base[0] + px * 52, base[1] + py * 52)
c2 = (base[0] - px * 52, base[1] - py * 52)
shaft_end = (base[0] - dx * 10, base[1] - dy * 10)

d.line([(352, 158), shaft_end], fill=DARK, width=54)
d.line([(352, 158), shaft_end], fill=TEAL, width=30)

cx, cy = (tip[0] + c1[0] + c2[0]) / 3, (tip[1] + c1[1] + c2[1]) / 3
def grow(p, k):
    return (cx + (p[0] - cx) * k, cy + (p[1] - cy) * k)
d.polygon([grow(tip, 1.14), grow(c1, 1.14), grow(c2, 1.14)], fill=DARK)
d.polygon([tip, c1, c2], fill=TEAL)

img.resize((256, 256), Image.LANCZOS).save("dev/shots/app-icon-preview.png")
img.resize((32, 32), Image.LANCZOS).resize((256, 256), Image.NEAREST).save("dev/shots/app-icon-32px.png")
img.save("TarkovLocalMap.ico", format="ICO", sizes=[(16,16),(24,24),(32,32),(48,48),(64,64),(128,128),(256,256)])
print("ico bytes:", os.path.getsize("TarkovLocalMap.ico"))
