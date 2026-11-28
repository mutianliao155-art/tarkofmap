import json,sys
p=r"C:/Users/XOS/Desktop/自定义/塔科夫地图/maps.json"
d=json.load(open(p,encoding="utf-8"))
f=d["factory4_day"]
print({k:f[k] for k in f if k!="Floors"})
for fl in f["Floors"]:
    print(fl)
