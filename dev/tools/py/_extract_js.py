import re,io
src=open(r'C:/Users/XOS/Desktop/自定义/塔科夫地图/index.html',encoding='utf-8').read()
m=re.findall(r'<script>(.*?)</script>',src,re.S)
print('scripts',len(m),[len(x) for x in m])
open(r'C:/Users/XOS/Desktop/自定义/塔科夫地图/dev/.tmp-index-script.js','w',encoding='utf-8').write('\n'.join(m))