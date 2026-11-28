from PIL import Image, ImageDraw, ImageFont
import json
W,H=1600,900
img=Image.new('RGB',(W,H),(28,30,26))
d=ImageDraw.Draw(img)
f=ImageFont.truetype(r'C:/Windows/Fonts/msyh.ttc',34)
fs=ImageFont.truetype(r'C:/Windows/Fonts/msyh.ttc',22)
names=[l.strip() for l in open(r'C:/Users/XOS/Desktop/自定义/塔科夫地图/dev/reports/task-names-sample.txt',encoding='utf-8') if l.strip()]
d.text((80,60),'任务',font=ImageFont.truetype(r'C:/Windows/Fonts/msyh.ttc',48),fill=(230,220,190))
y=170
for n in names[:8]:
    d.text((110,y),n,font=f,fill=(235,235,225))
    d.text((110,y+46),'海关',font=fs,fill=(150,160,140))
    y+=110
img.save(r'C:/Users/XOS/Desktop/自定义/塔科夫地图/dev/shots/tasks-sample.png')
print('ok',len(names[:8]))