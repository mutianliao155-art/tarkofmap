from PIL import Image, ImageFilter
import os, shutil
D=r'C:/Users/XOS/Desktop/自定义/塔科夫地图/maps'
W=r'C:/Users/XOS/Documents/deepseek-harness/default-workspace/png_backup'
os.makedirs(W, exist_ok=True)
for name in ('floor-16.png','floor-17.png','floor-18.png','floor-19.png'):
    p=os.path.join(D,name)
    if not os.path.exists(p): print('missing',name); continue
    shutil.copy2(p, os.path.join(W,name))
    im=Image.open(p).convert('RGB')
    w,h=im.size
    up=im.resize((w*2,h*2), Image.LANCZOS).filter(ImageFilter.UnsharpMask(radius=1.2, percent=55, threshold=2))
    up.save(p, optimize=True)
    print(name, (w,h), '->', up.size, os.path.getsize(os.path.join(W,name)), '->', os.path.getsize(p))
