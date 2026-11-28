
import json, os
W = r"C:/Users/XOS/Documents/deepseek-harness/default-workspace"
j = json.load(open(os.path.join(W, "eft_mapjson", "55f2d3fd4bdc2d5f408b4567.json"), encoding="utf-8"))
print("keys:", list(j.keys()))
print(json.dumps(j.get("floors"), ensure_ascii=False)[:1500])
xs=[float(m["x"]) for m in j["markers"] if m.get("x") is not None]
ys=[float(m["y"]) for m in j["markers"] if m.get("y") is not None]
print("marker x range", min(xs), max(xs), "y", min(ys), max(ys))
cfgline=[l for l in open(os.path.join(W,"eft_locator.js"),encoding="utf-8") if "55f2d3fd4bdc2d5f408b4567" in l]
print(cfgline)
