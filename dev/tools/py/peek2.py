
import json,io
D=r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
for n in ["transits.json","weapons.json","switches.json"]:
    raw=io.open(D+"/"+n,"rb").read()[:400]
    print(n,"bytes",raw[:120])
    d=json.loads(raw.decode("utf-8"))
    k=list(d)[0]
    print("  names:", ascii([p.get("n") for p in d[k][:4]]))
