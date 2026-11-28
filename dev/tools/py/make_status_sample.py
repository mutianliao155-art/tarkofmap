from PIL import Image, ImageDraw, ImageFont
W, H = 1200, 620
img = Image.new('RGB', (W, H), (22, 24, 26))
d = ImageDraw.Draw(img)
f48 = ImageFont.truetype(r'C:/Windows/Fonts/msyh.ttc', 34)
f22 = ImageFont.truetype(r'C:/Windows/Fonts/msyh.ttc', 22)
d.text((60, 30), '任务', font=ImageFont.truetype(r'C:/Windows/Fonts/msyh.ttc', 44), fill=(230, 220, 190))
d.text((60, 90), '商人', font=f22, fill=(150, 160, 140))
d.text((430, 90), '任务', font=f22, fill=(150, 160, 140))
d.text((860, 90), '状态', font=f22, fill=(150, 160, 140))
d.text((1040, 90), '进度', font=f22, fill=(150, 160, 140))
rows = [
    ('情报就是力量', '已完成', '100%'),
    ('罪证', '进行中！', '50%'),
    ('新路线，新机遇', '已完成', '100%'),
    ('危机四伏塔科夫', '进行中！', '24%'),
]
y = 160
for name, st, pct in rows:
    d.text((430, y), name, font=f48, fill=(235, 235, 225))
    d.text((860, y), st, font=f22, fill=(196, 150, 70))
    d.text((1040, y), pct, font=f22, fill=(200, 200, 190))
    y += 100
img.save(r'C:/Users/XOS/Desktop/自定义/塔科夫地图/dev/shots/status-sample.png')
print('ok', W, H)
