
import io, re
F = r"C:/Users/XOS/Desktop/自定义/塔科夫地图/index.html"
W = r"C:/Users/XOS/Documents/deepseek-harness/default-workspace"
html = io.open(F, encoding="utf-8").read()
markup = io.open(W + "/layout.html", encoding="utf-8").read()
css = io.open(W + "/layout.css", encoding="utf-8").read()
i = html.index("<main>")
j = html.index("</main>") + len("</main>")
html = html[:i] + markup + html[j:]
html = html.replace("</style>", css + "</style>", 1)
io.open(F, "w", encoding="utf-8", newline="\n").write(html)
print("ok", len(html))
