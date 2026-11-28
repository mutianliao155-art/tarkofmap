# plan: cluster cache points per map
import json,collections,math
W=r'C:/Users/XOS/Documents/deepseek-harness/default-workspace'
raw=json.load(open(W+'/td_maps_full.json',encoding='utf-8'))['data']['maps']
by={mp['normalizedName']:mp for mp in raw.values()}
for nm in ['customs','interchange','woods','shoreline','streets-of-tarkov','lighthouse']:
    m=by[nm]; pts=[]
    for c in (m.get('lootContainers') or []):
        t=c['lootContainer']
        if t in ('5d6d2bb386f774785b07a77a','5d6d2b5486f774785c2ba8ea'):
            p=c['position']; pts.append((t,p['x'],p['y'],p['z']))
    exact=len(set((t,round(x,2),round(y,2),round(z,2)) for t,x,y,z in pts))
    # cluster by 1m in xz ignoring y
    clusters=[]
    for t,x,y,z in pts:
        for cl in clusters:
            if cl['t']==t and math.hypot(cl['x']-x, cl['z']-z)<1.5: cl['n']+=1; break
        else: clusters.append({'t':t,'x':x,'z':z,'n':1,'ys':[y]})
    print(nm,'raw',len(pts),'uniq2dp',exact,'clusters',len(clusters), 'barrel',sum(1 for c in clusters if c['t'].startswith('5d6d2bb3')),'box',sum(1 for c in clusters if c['t'].startswith('5d6d2b54')))
    ys=sorted(set(round(p[2],1) for p in pts))
    print('  y values',ys[:12])
