import json, urllib.request, os
UA = {"User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"}
u = "https://raw.githubusercontent.com/NepPure/tarkov-offline-map/master/data/maps-dump.json"
p = "C:/Users/XOS/Documents/deepseek-harness/default-workspace/nep_maps_dump.json"
if not os.path.exists(p):
    d = urllib.request.urlopen(urllib.request.Request(u, headers=UA), timeout=120).read()
    open(p, "wb").write(d)
print("bytes", os.path.getsize(p))
j = json.load(open(p, encoding="utf-8"))
print("top keys", list(j.keys())[:20])
maps = j.get("maps") if isinstance(j.get("maps"), (list, dict)) else j
if isinstance(maps, dict):
    items = list(maps.items())
else:
    items = [(str(m.get("id") or m.get("key")), m) for m in maps]
print("maps", len(items))
for k, m in items:
    nm = m.get("normalizedName") or m.get("name") or ""
    if str(nm).lower() in ("the-lab","the-labyrinth","icebreaker","night-factory","ground-zero-21"):
        print("==", k, nm)
        for kk, vv in m.items():
            if any(s in kk.lower() for s in ("tile","zoom","height","width","projection","transform","coordinate","floor","layer","svg","bounds")):
                print("   ", kk, json.dumps(vv)[:300])
