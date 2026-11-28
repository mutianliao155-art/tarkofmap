
import json, os
W = r"C:/Users/XOS/Documents/deepseek-harness/default-workspace"
for tid,label in [("5b0fc42d86f7744a585f9105","lab"),("6733700029c367a3d40b02af","laby"),("69af492a4819ea4ba10a69c5","ice")]:
    print("==", label)
    files = sorted(f for f in os.listdir(os.path.join(W,"eft_svg")) if f.startswith(tid))
    print("  files", files, [os.path.getsize(os.path.join(W,"eft_svg",f)) for f in files])
    p = os.path.join(W,"eft_mapjson",tid+".json")
    if os.path.exists(p):
        d = json.load(open(p, encoding="utf-8"))
        fl = d.get("floors") or []
        print("  floors", [(f.get("key"), f.get("name"), (f.get("src") or "")[-28:], f.get("width"), f.get("height")) for f in fl][:20])
