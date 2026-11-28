import os,struct,json
D=r'C:/Users/XOS/Desktop/自定义/塔科夫地图'
md=os.path.join(D,'maps')
def dims(p):
    with open(p,'rb') as f:
        head=f.read(33)
    if head[:8]==b'\x89PNG\r\n\x1a\n':
        w,h=struct.unpack('>II',head[16:24]); return 'png',w,h
    return 'svg',0,0
rows=[]
for n in sorted(os.listdir(md)):
    p=os.path.join(md,n)
    k,w,h=dims(p)
    rows.append((n,k,w,h,os.path.getsize(p)))
for r in rows: print(r)
print('count',len(rows))
mp=json.load(open(os.path.join(D,'maps.json'),encoding='utf-8'))
print('images used:', sorted({m.get('Image') for m in mp.values()}))
print('floors:', sorted({f.get('Image') for m in mp.values() for f in (m.get('Floors') or [])}))
