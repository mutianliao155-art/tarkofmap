import json, urllib.request, time
h={'User-Agent':'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36','Accept':'*/*'}
def get(u):
    return urllib.request.urlopen(urllib.request.Request(u,headers=h),timeout=120).read()
t=time.time()
a=get('https://json.tarkov.dev/regular/maps'); b=get('https://json.tarkov.dev/regular/maps_zh')
open('dev/sources/td_maps_fresh.json','wb').write(a)
open('dev/sources/td_maps_fresh_zh.json','wb').write(b)
print('bytes',len(a),len(b), round(time.time()-t,1))
d=json.loads(a); print('top keys', list(d))
m=d['data']['maps']
tr=d.get('translations') or {}
print('maps',len(m),'translations',type(tr).__name__, len(tr))
ks=list(tr)[:5]; print('tr sample', [(k, tr[k] if isinstance(tr[k],str) else type(tr[k]).__name__) for k in ks])
c=m['56f40101d2720b2a4d8b45d6']
print('customs exits', len(c['extracts']))
for e in c['extracts'][:4]:
    print(' ', e.get('name'), e.get('faction'), 'switch', e.get('switch'), 'switches', len(e.get('switches') or []), 'ti', e.get('transferItem'))
print('map switch ids', len(c['switches']))
