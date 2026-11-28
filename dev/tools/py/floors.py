import json, os
D = r"C:\Users\XOS\Desktop\自定义\塔科夫地图"
d = json.load(open(os.path.join(D, "maps.json"), encoding="utf-8"))
multi = [(k, v) for k, v in d.items() if len(v.get("Floors") or []) > 1]
print("multi maps:", [(k, len(v["Floors"])) for k, v in multi])
for k, v in multi[:2]:
    print("==", k, v.get("Title"), "top:", v.get("Image"), v.get("Width"), v.get("Height"))
    for f in v["Floors"]:
        print("  ", {kk: f.get(kk) for kk in ("Image", "Name", "Low", "High", "Width", "Height", "A", "B", "C", "D", "E", "F")})
