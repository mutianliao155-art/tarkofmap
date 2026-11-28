import os, glob, re, collections
root = r"D:\Battlestate Games\Logs"
dirs = sorted([d for d in glob.glob(os.path.join(root, "log_*")) if os.path.isdir(d)])
for d in dirs[-2:]:
    f = glob.glob(os.path.join(d, "*application_000.log"))[0]
    c = collections.Counter()
    ends = []
    with open(f, encoding="utf-8", errors="replace") as fh:
        for line in fh:
            m = re.search(r"(TRACE-NetworkGame\w+)", line)
            if m:
                c[m.group(1)] += 1
                if "End" in m.group(1) or "Leave" in m.group(1) or "Destroy" in m.group(1):
                    ends.append(line.strip()[:170])
    print("==", os.path.basename(d))
    for k, v in c.most_common(20): print("  ", v, k)
    for e in ends[:5]: print("   END:", e)
