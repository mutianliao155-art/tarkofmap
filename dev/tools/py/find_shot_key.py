import os, glob
roots = [os.path.expandvars(r"%APPDATA%\Battlestate Games"), os.path.expandvars(r"%LOCALAPPDATA%\Battlestate Games"), r"C:\Users\XOS\Documents\Escape from Tarkov"]
hits = []
for root in roots:
    for dirpath, dirnames, filenames in os.walk(root):
        for fn in filenames:
            if fn.lower().endswith((".ini",".cfg",".json",".dat",".txt",".xml")):
                p = os.path.join(dirpath, fn)
                try:
                    data = open(p, "rb").read()
                except Exception:
                    continue
                if b"Screenshot" in data or b"screenshot" in data:
                    hits.append((p, len(data)))
for p, n in hits[:15]:
    print(n, p)
