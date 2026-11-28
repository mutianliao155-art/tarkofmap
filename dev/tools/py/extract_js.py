
import pathlib, re
p = pathlib.Path(r"C:/Users/XOS/Desktop/自定义/塔科夫地图/index.html")
s = p.read_text(encoding="utf-8")
i = s.index('<script src="qr.js"></script>')
start = s.index('<script>', i) + len('<script>')
end = s.index('</script>', start)
js = s[start:end]
out = pathlib.Path(r"C:/Users/XOS/Documents/deepseek-harness/default-workspace/index_inline.js")
out.write_text(js, encoding="utf-8")
print("chars", len(js))
