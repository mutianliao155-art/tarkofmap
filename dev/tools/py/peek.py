
import json,io
D=r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
for n in ["mapinfo.json","spawns.json","switches.json","transits.json","weapons.json"]:
    d=json.load(io.open(D+"/"+n,encoding="utf-8"))
    k=list(d)[0]
    v=d[k]
    s=json.dumps(d[k],ensure_ascii=False)[:260]
    print(n, "maps=",len(d), "samplekey",k, "len",len(v), s)
