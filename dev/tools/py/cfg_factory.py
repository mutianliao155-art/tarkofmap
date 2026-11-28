
import re
W = r"C:/Users/XOS/Documents/deepseek-harness/default-workspace"
t = open(W + "/eft_locator.js", encoding="utf-8").read()
i = t.find("'55f2d3fd4bdc2d5f408b4567'")
print(t[i:i+900])
