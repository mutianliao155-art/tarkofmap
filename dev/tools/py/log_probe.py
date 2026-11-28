import os, glob, re
root = r"D:\Battlestate Games\Logs"
dirs = sorted([d for d in glob.glob(os.path.join(root, "log_*")) if os.path.isdir(d)])
for d in dirs[-4:]:
    print(os.path.basename(d), sorted(os.path.basename(x) for x in glob.glob(os.path.join(d, "*"))) [:12])
pat = re.compile(r"(GameStart|GameEnd|NetworkGame|Raid|Ended|Started|profileStatus|LeftGame|Disconnect|Location:|scene preset)")
d = dirs[-1]
for fn in glob.glob(os.path.join(d, "*.log")):
    with open(fn, encoding="utf-8", errors="replace") as fh:
        n = 0
        for line in fh:
            if pat.search(line):
                print(" ", os.path.basename(fn), "|", line.strip()[:180]); n += 1
                if n >= 8: break
