
import xml.etree.ElementTree as ET, json, sys
NS='{http://www.w3.org/2000/svg}'
def info(path):
    t=ET.parse(path).getroot()
    rows=[]
    for g in t:
        tag=g.tag.replace(NS,'')
        desc=len(g.findall('.//'+NS+'path'))+len(g.findall('.//'+NS+'rect'))
        rows.append([g.get('id') or tag, tag, len(list(g)), desc, (g.get('style') or '')[:22]])
    return rows
for name in ['55f2d3fd4bdc2d5f408b4567_1','653e6760052c01c1c805532f_1','56f40101d2720b2a4d8b45d6_1']:
    print('==',name)
    for r in info(name.join(['C:/Users/XOS/Documents/deepseek-harness/default-workspace/eft_svg/','.svg'])): print(r)
