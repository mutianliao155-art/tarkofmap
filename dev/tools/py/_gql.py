import json, urllib.request
h={'User-Agent':'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36','Content-Type':'application/json','Accept':'application/json'}
def q(query):
    req=urllib.request.Request('https://api.tarkov.dev/graphql', data=json.dumps({'query':query}).encode(), headers=h)
    try:
        r=urllib.request.urlopen(req, timeout=60)
        return r.status, r.read()[:1200]
    except Exception as e:
        body = getattr(e,'read',lambda:b'')()
        return type(e).__name__+':'+str(e)[:80], body[:600]
print(q('{__type(name:"MapExtract"){fields{name}}}'))
print(q('{maps{name extracts{name faction}}}'))
