import urllib.request, urllib.error
urls=['https://api.tarkov.dev/graphql','https://tarkov.dev/api/','https://escapefromtarkov.fandom.com/wiki/Keys','https://tarkov-market.com/api/v1/items/all','https://raw.githubusercontent.com/the-hideout/tarkov-dev/main/src/data/maps.json','https://cdn.jsdelivr.net/gh/the-hideout/tarkov-dev@main/src/data/maps.json']
for u in urls:
    try:
        r=urllib.request.urlopen(urllib.request.Request(u, headers={'User-Agent':'Mozilla/5.0 (Windows NT 10.0; Win64; x64)'}), timeout=20)
        b=r.read()
        print(r.status, len(b), u)
    except urllib.error.HTTPError as e:
        print('HTTP', e.code, u)
    except Exception as e:
        print('ERR', type(e).__name__, u)