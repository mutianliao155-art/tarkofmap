
import os, time
d = r"C:/Users/XOS/Desktop/自定义/塔科夫地图"
for n in sorted(os.listdir(d)):
    if n.endswith(".go") or n in ("url.txt","app.log","port.txt","TarkovLocalMap.exe"):
        st = os.stat(os.path.join(d,n))
        print(n, st.st_size, time.strftime("%H:%M:%S", time.localtime(st.st_mtime)))
