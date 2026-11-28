import json,urllib.request,urllib.error,urllib.parse
def try_req(label, req):
    try:
        r=urllib.request.urlopen(req, timeout=30)
        b=r.read()[:300]
        print(label, r.status, b)
    except urllib.error.HTTPError as e:
        print(label, 'HTTP', e.code, e.read()[:300])
    except Exception as e:
        print(label, 'ERR', type(e).__name__, str(e)[:120])
url='https://api.tarkov.dev/graphql'
body=json.dumps({'query':'{ maps { name } }'}).encode()
try_req('post-json', urllib.request.Request(url, data=body, headers={'Content-Type':'application/json'}))
try_req('post-json-ua', urllib.request.Request(url, data=body, headers={'Content-Type':'application/json','User-Agent':'Mozilla/5.0','Accept':'application/json'}))
try_req('get', urllib.request.Request(url+'?'+urllib.parse.urlencode({'query':'{ maps { name } }'}), headers={'User-Agent':'Mozilla/5.0'}))
try_req('post-form', urllib.request.Request(url, data=urllib.parse.urlencode({'query':'{ maps { name } }'}).encode(), headers={'Content-Type':'application/x-www-form-urlencoded'}))