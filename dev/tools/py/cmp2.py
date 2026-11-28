
import json,os,traceback
W=r"C:\Users\XOS\Documents\deepseek-harness\default-workspace"
raw=json.load(open(os.path.join(W,"td_tasks.json"),encoding="utf-8"))
data=raw.get("data") or raw
tasks=data["tasks"]
print("n", len(tasks))
print("first", json.dumps({k:(type(v).__name__) for k,v in tasks[0].items()}, ensure_ascii=False))
print("sample", json.dumps(tasks[0], ensure_ascii=False)[:1200])
