
import subprocess, shutil, time, urllib.request, os, sys
root = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
r = subprocess.run(["taskkill","/F","/IM","TarkovLocalMap.exe"], capture_output=True, text=True, encoding="gbk", errors="replace")
print("kill:", (r.stdout+r.stderr).strip()[:120])
time.sleep(1.5)
shutil.copy2(os.path.join(root,".build","TarkovLocalMap.new.exe"), os.path.join(root,"TarkovLocalMap.exe"))
print("copied", os.path.getsize(os.path.join(root,"TarkovLocalMap.exe")))
DETACHED = 0x00000008 | 0x00000200
p = subprocess.Popen([os.path.join(root,"TarkovLocalMap.exe")], cwd=root, creationflags=DETACHED, close_fds=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
print("pid", p.pid)
for i in range(20):
    time.sleep(0.7)
    try:
        code = urllib.request.urlopen("http://127.0.0.1:8787/", timeout=2).status
        print("http", code, "after", round((i+1)*0.7,1), "s"); break
    except Exception as e:
        last = e
else:
    print("no http:", last)
print(open(os.path.join(root,"app.log"), encoding="utf-8", errors="replace").read()[-400:])
