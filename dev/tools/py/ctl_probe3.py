p = r"C:\Users\XOS\AppData\Roaming\Battlestate Games\Escape from Tarkov\Settings\Control.ini"
raw = open(p, encoding="utf-8", errors="replace").read()
print("len", len(raw))
print(raw[:600])
print("...")
import json
try:
    d = json.loads(raw)
    print("top keys", list(d)[:10])
    def walk(o, path=""):
        if isinstance(o, dict):
            if o.get("keyName") == "MakeScreenshot":
                print("FOUND", path, json.dumps(o)[:300])
            for k,v in o.items(): walk(v, path+"/"+k)
        elif isinstance(o, list):
            for i,v in enumerate(o): walk(v, path+"/"+str(i))
    walk(d)
except Exception as e:
    print("json err", e)
