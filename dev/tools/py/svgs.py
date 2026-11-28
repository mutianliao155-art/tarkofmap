import os,re
D=r'C:/Users/XOS/Desktop/自定义/塔科夫地图'
md=os.path.join(D,'maps')
page={'marker','map','loot','loose','caches','quests','questPins','doors','screen','keylist','keys','tasks','tasklist','legend','floor','manual','layerbox','zoombar','detail'}
for n in sorted(os.listdir(md)):
    if not n.endswith('.svg'): continue
    s=open(os.path.join(md,n),encoding='utf-8',errors='replace').read()
    ids=set(re.findall(r'\bid="([^"]+)"',s))
    clash=ids & page
    print(n,'ids',len(ids),'clash',sorted(clash), 'urlrefs', len(re.findall(r'url\(#',s)))
