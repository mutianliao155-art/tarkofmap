import os,re,base64
D=r'C:/Users/XOS/Desktop/自定义/塔科夫地图'
md=os.path.join(D,'maps')
for n in sorted(os.listdir(md)):
    if not n.endswith('.svg'): continue
    s=open(os.path.join(md,n),encoding='utf-8',errors='replace').read()
    vb=re.search(r'viewBox="([^"]+)"',s)
    imgs=re.findall(r'<image[^>]*>',s)
    reg=re.findall(r'<(path|rect|polygon|circle|g)\b',s)
    b64=[m for m in imgs if 'base64' in m]
    sizes=[]
    for m in b64:
        mm=re.search(r'base64,([A-Za-z0-9+/=]+)',m)
        if mm: sizes.append(len(mm.group(1))*3//4)
    print(n, 'viewBox=',vb.group(1) if vb else None, 'images=',len(imgs), 'b64=',len(b64), 'rasterKB=',sorted(set(x//1024 for x in sizes)), 'shapes=',len(reg))
