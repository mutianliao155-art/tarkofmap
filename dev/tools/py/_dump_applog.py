
import io
p = r"C:/Users/XOS/Desktop/自定义/塔科夫地图/applog.go"
data = open(p, encoding="utf-8").read().split("\n")
for i in range(39, 44):
    print(i+1, repr(data[i]))
