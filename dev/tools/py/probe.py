import urllib.request, json
UA={'User-Agent':'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/124 Safari/537.36'}
cands=[
 'https://assets.tarkov.dev/maps/laboratory/floor-18.png',
 'https://assets.tarkov.dev/maps/laboratory/3/0/0.png',
 'https://assets.tarkov.dev/maps/laboratory/2/1/1.png',
 'https://tarkov.dev/maps/laboratory/floor-18.png',
 'https://cdn.jsdelivr.net/gh/the-hideout/tarkov-dev-svg-maps@main/laboratory/floor-18.png',
 'https://cdn.jsdelivr.net/gh/the-hideout/tarkov-dev-svg-maps@main/maps/laboratory/floor-18.png',
]
for u in cands:
    try:
        req=urllib.request.Request(u, headers=UA)
        with urllib.request.urlopen(req, timeout=12) as r:
            b=r.read(2000)
            print(r.status, r.headers.get('content-type'), r.headers.get('content-length'), u)
    except Exception as e:
        print('ERR', getattr(e,'code',''), str(e)[:80], u)
