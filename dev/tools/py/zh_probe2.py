import json
W = r"C:/Users/XOS/Documents/deepseek-harness/default-workspace"
zh = json.load(open(W + "/td_maps_zh_full.json", encoding="utf-8"))
print("keys:", list(zh.keys()), "data keys:", list(zh["data"].keys())[:6])
d = zh["data"]
k = list(d)[0]
print("first entry:", k, type(d[k]), str(d[k])[:200])
