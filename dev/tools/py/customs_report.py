import json, io, os
root = os.path.dirname(os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__)))))
dst_dir = os.path.join(root, "dev", "reports")
os.makedirs(dst_dir, exist_ok=True)
data = json.load(io.open(os.path.join(root, "extracts.json"), encoding="utf-8"))
rows = data.get("bigmap", [])
def need_of(r):
    n = r.get("need")
    if isinstance(n, str):
        return "；".join([n]) if n else ""
    if isinstance(n, list):
        return "；".join(str(x) for x in n)
    return ""
def clean(s):
    return str(s if s is not None else "").replace("|", "\\|")
out = []
out.append("# 海关（bigmap）出口核对清单")
out.append("")
out.append("2026-11-19 更新：已按你的选择删掉全部「海关电站电闸」假条件（28 条都中了这个批量误填），保留真条件；你常走的 6 个口（老加油站 / 拖车停车场 / 十字路口 / RUAF路障 / 宿舍载具 / ZB-1011）已标 verified。")
out.append("")
ncond = sum(1 for r in rows if need_of(r))
out.append("当前共 %d 条带条件的出口（条件见下表）：冒绿烟（老加油站 PMC）、ZB-1013（4 号仓库拉闸 + 钥匙）、2 万卢布（宿舍载具）、Voron 纸条（走私者地堡 / 走私者的船）、合作撤离（地下室锅炉房）。" % ncond)
out.append("")
out.append("| # | 出口名 | 阵营 | 条件 | 开关 | u,v | 状态 |")
out.append("|---|---|---|---|---|---|---|")
for i, r in enumerate(rows, 1):
    sw = (r.get("sw") or {}).get("n") or "—"
    state = "已核对（你常走）" if r.get("verified") else ("不走" if r.get("skip") else "待核对")
    out.append("| %d | %s | %s | %s | %s | %.3f, %.3f | %s |" % (
        i, clean(r.get("name")), clean(r.get("faction")), clean(need_of(r)) or "无", clean(sw),
        float(r.get("u", 0)), float(r.get("v", 0)), state))
out.append("")
out.append("## 怎么往下用")
out.append("")
out.append("- 你在图上点出口图标可以直接把它指定成路线终点；点了另一个阵营的会被 dim 掉，但点了也能指定。")
out.append("- 带条件的出口默认不参选，这一局条件真满足了就在「最近的撤离点」里点「条件?」，变成「条件✓」才按它算，下一局自动清零。")
out.append("- 「不走」的口请告诉我编号或名字，我给它写 skip: true，图上会变暗、路线永不选它。")
out.append("")
io.open(os.path.join(dst_dir, "customs-exits.md"), "w", encoding="utf-8", newline="\n").write("\n".join(out))
print("ok", len(rows))
