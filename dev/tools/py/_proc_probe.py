
import subprocess, os, json
out = subprocess.run(["tasklist","/FI","IMAGENAME eq TarkovLocalMap.exe","/FO","CSV"], capture_output=True, text=True, encoding="gbk", errors="replace").stdout
print("TASKLIST:", out.strip())
ns = subprocess.run(["netstat","-ano"], capture_output=True, text=True, encoding="gbk", errors="replace").stdout
for line in ns.splitlines():
    if ":8787" in line or "Tarkov" in line:
        print("NET:", line.strip())
for name in ["TarkovLocalMap.exe","url.txt","app.log",".build/TarkovLocalMap.new.exe"]:
    p = os.path.join(r"C:/Users/XOS/Desktop/自定义/塔科夫地图", name)
    if os.path.exists(p):
        st = os.stat(p)
        print(name, st.st_size, round(st.st_mtime))
print("APP.LOG:")
print(open(r"C:/Users/XOS/Desktop/自定义/塔科夫地图/app.log", encoding="utf-8", errors="replace").read() if os.path.exists(r"C:/Users/XOS/Desktop/自定义/塔科夫地图/app.log") else "(none)")
