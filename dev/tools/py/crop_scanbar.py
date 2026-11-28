from PIL import Image
im = Image.open(r'C:/Users/XOS/Desktop/自定义/塔科夫地图/dev/shots/_page.png')
x, y, w, h = 19, 281, 225, 76
im.crop((x, y, x+w, y+h)).save(r'C:/Users/XOS/Desktop/自定义/塔科夫地图/dev/shots/scan-status.png')
print('ok', x, y, w, h)
