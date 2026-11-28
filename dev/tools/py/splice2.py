
import io
F = r"C:/Users/XOS/Desktop/自定义/塔科夫地图/index.html"
W = r"C:/Users/XOS/Documents/deepseek-harness/default-workspace"
html = io.open(F, encoding="utf-8").read()
block = io.open(W + "/layers.js", encoding="utf-8").read()
a = html.index("const layerState = {")
b = html.index("const image = document.querySelector('img');")
html = html[:a] + block + html[b:]
io.open(F, "w", encoding="utf-8", newline="\n").write(html)
print("ok")
