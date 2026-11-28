import os
D = r"C:\Users\XOS\Desktop\自定义\塔科夫地图"
P = os.path.join(D, "index.html")
s = open(P, encoding="utf-8").read()

def sub(old, new):
    global s
    assert old in s, "missing: " + old[:60]
    s = s.replace(old, new, 1)

css = "#tasklist .trow{display:flex;gap:8px;align-items:flex-start;padding:6px 8px;border:1px solid #2c4248;border-radius:6px;background:#15222a}\n#tasklist .trow.active{border-color:#5cc9f5;background:#0f2b36}#tasklist .trow.done{opacity:.6}\n#tasklist .trow.locked{border-style:dashed;opacity:.75}#tasklist .trow>input{margin:3px 0 0;flex:none;accent-color:#5cc9f5}\n#tasklist .tinfo{flex:1;min-width:0}#tasklist .thead{display:flex;gap:6px;align-items:center;flex-wrap:wrap}\n#tasklist .chip{font-size:11px;padding:1px 6px;border-radius:9px;border:1px solid #35505a;color:#a9c2c9}\n#tasklist .chip.ready{border-color:#3c8f6d;color:#8ff0c0}#tasklist .chip.active{border-color:#5cc9f5;color:#9fe4ff}\n#tasklist .chip.done{border-color:#4d6b52;color:#9dc9a8}#tasklist .chip.locked{border-color:#6a5a3c;color:#d8bd8a}\n#tasklist .tchain{margin-top:4px;font-size:12px;padding:2px 8px;background:#0f1d24;border:1px solid #2f5058;color:#9fc7cf;border-radius:6px;cursor:pointer;text-align:left}\n#tasklist .ttree{margin:4px 0 2px;padding:6px 8px;border-left:2px solid #2f5058;background:#101c23;border-radius:0 6px 6px 0;font-size:12px;color:#a9bfc5;display:flex;flex-direction:column;gap:2px}\n#tasklist .tnode.ok{color:#8ff0c0}#tasklist .tacts{display:flex;gap:4px;flex:none;flex-wrap:wrap;justify-content:flex-end}\n#tasklist .tacts button{font-size:12px;padding:3px 8px;border-radius:6px;border:1px solid #2f5058;background:#16262e;color:#cfe6ea;cursor:pointer}\n#tasklist .tacts .go{border-color:#3c8f6d;color:#a9f0c8}#tasklist .tacts .fin{border-color:#5cc9f5;color:#bfeaff}\n#tasklist .tacts .undo{border-color:#7a6a4a;color:#e0cfa0}#tasklist .tacts button:hover{background:#20343d}\n#tasklist .tsec{border:1px dashed #2c4248;border-radius:6px;padding:4px 6px;margin-top:4px}\n#tasklist .tsec>summary{font-size:12px;color:#9db3b8;cursor:pointer}#tasklist{max-height:440px}"
sub("#tasklist .tdesc.off{color:#7d8f94}", "#tasklist .tdesc.off{color:#7d8f94}\n" + css)
sub("勾选你正在做的任务，地图上用彩色框和编号标出目标区域；勾选同步给手机。",
    "按前置依赖自动排：可接的排在上面，未解锁的收在下面。点「进行」会先把没完成的前置自动标完成，点「完成」解锁后续任务。勾选 = 进行中，地图上用彩色框和编号标出目标区域，状态同步给手机。")
open(P, "w", encoding="utf-8", newline="\n").write(s)
print("ok", len(s))
