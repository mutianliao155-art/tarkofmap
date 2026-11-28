
import urllib.request, os
print("POSITION:", urllib.request.urlopen("http://127.0.0.1:8787/position", timeout=5).read()[:200])
html = urllib.request.urlopen("http://127.0.0.1:8787/", timeout=5).read().decode("utf-8","replace")
for marker in ["maprec", "taskscanall", "scanbar", "sider"]:
    print(marker, marker in html, len(html))
data = open(r"C:/Users/XOS/Desktop/自定义/塔科夫地图/TarkovLocalMap.exe","rb").read()
for marker in [b"url.txt", b"app.log", b"listening %s", b"port.txt"]:
    print(marker, data.count(marker))
print("APPLOG:", open(r"C:/Users/XOS/Desktop/自定义/塔科夫地图/app.log", encoding="utf-8", errors="replace").read())
