import json, urllib.request
base="http://127.0.0.1:52435/"
req=urllib.request.Request(base+"manual-map?id=", headers={"Origin":base.rstrip("/")}, method="POST")
try:
    with urllib.request.urlopen(req, timeout=5) as r: print("clear", r.status)
except Exception as e: print("clear err", e)
with urllib.request.urlopen(base+"position", timeout=5) as r:
    d=json.load(r)
print("ID", d.get("ID"), "Manual", repr(d.get("Manual")), "Previous", d.get("Previous"), "Raid", d.get("Raid"))
with urllib.request.urlopen(base+"autoshot", timeout=5) as r: print("autoshot", r.read().decode())
