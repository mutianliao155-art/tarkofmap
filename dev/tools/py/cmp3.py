
import json,os
W=r"C:\Users\XOS\Documents\deepseek-harness\default-workspace"
raw=json.load(open(os.path.join(W,"td_tasks.json"),encoding="utf-8"))
data=raw.get("data") or raw
tasks=data["tasks"]
k0=list(tasks)[0]
t0=tasks[k0]
print("keys:", list(t0.keys()))
print("sample:", json.dumps(t0, ensure_ascii=False)[:900])
