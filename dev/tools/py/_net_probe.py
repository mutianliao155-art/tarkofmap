import urllib.request, json
UAS = {
 'json_plain': 'https://json.tarkov.dev/regular/maps',
 'json_zh': 'https://json.tarkov.dev/regular/maps_zh',
 'api_gh': 'https://api.tarkov.dev/graphql',
 'raw_gh_cdn': 'https://cdn.jsdelivr.net/gh/the-hideout/tarkov-dev@main/src/data/maps.json',
}
h = {'User-Agent':'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36','Accept':'*/*'}
for k,u in UAS.items():
    try:
        if k=='api_gh':
            data=json.dumps({"query":"{maps{name normalizedName extracts{name faction position{x z}}}}"}).encode()
            req=urllib.request.Request(u, data=data, headers={**h,'Content-Type':'application/json','Origin':'https://tarkov.dev'})
        else:
            req=urllib.request.Request(u, headers=h)
        r=urllib.request.urlopen(req, timeout=60)
        b=r.read()
        print(k, r.status, len(b), b[:80])
    except Exception as e:
        print(k, 'ERR', type(e).__name__, str(e)[:120])
