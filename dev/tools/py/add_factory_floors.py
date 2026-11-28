import json, shutil, os
D = r'C:/Users/XOS/Desktop/自定义/塔科夫地图'
p = os.path.join(D, 'maps.json')
shutil.copy(p, os.path.join(D, 'maps.json.bak-floors'))
m = json.load(open(p, encoding='utf-8'))
floors = [
    {'Image':'maps/Factory.svg','Name':'地下','Low':-10000,'High':-0.6,'Group':'Basement'},
    {'Image':'maps/Factory.svg','Name':'地面','Low':-0.6,'High':3.2,'Group':'Ground_Floor'},
    {'Image':'maps/Factory.svg','Name':'二楼','Low':3.2,'High':6.3,'Group':'Second_Floor'},
    {'Image':'maps/Factory.svg','Name':'三楼','Low':6.3,'High':10000,'Group':'Third_Floor'},
]
for k in ('factory4_day','factory4_night'):
    m[k]['Floors'] = floors
    m[k]['Low'] = -10000
    m[k]['High'] = 10000
json.dump(m, open(p,'w',encoding='utf-8'), ensure_ascii=False, indent=2)
print('ok', len(open(p, encoding='utf-8').read()))
