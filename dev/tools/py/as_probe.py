import json, urllib.request
base="http://127.0.0.1:59682/"
def get(u):
    with urllib.request.urlopen(u, timeout=5) as r: return r.status, r.read().decode("utf-8","replace")
print("GET", get(base+"autoshot"))
data=json.dumps({"enabled":False,"seconds":5}).encode()
req=urllib.request.Request(base+"autoshot", data=data, headers={"Content-Type":"application/json","Origin":base.rstrip("/")}, method="POST")
try:
    with urllib.request.urlopen(req, timeout=5) as r: print("POST", r.status)
except Exception as e: print("POST err", e)
print("GET2", get(base+"autoshot"))
req2=urllib.request.Request(base+"autoshot/test", headers={"Origin":base.rstrip("/")}, method="POST")
try:
    with urllib.request.urlopen(req2, timeout=5) as r: print("TEST", r.status, r.read().decode())
except Exception as e: print("TEST err", e)
