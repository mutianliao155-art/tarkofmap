import json,os
W=r'C:/Users/XOS/Documents/deepseek-harness/default-workspace'
d=json.load(open(os.path.join(W,'td_maps_full.json'),encoding='utf-8'))['data']['maps']
for mid,m in d.items():
    if (m.get('normalizedName') or '').lower() in ('laboratory','the-lab','icebreaker'):
        print(mid, m.get('normalizedName'), 'keys:', list(m.keys()))
        for k in ('projection','bounds','svgBounds','height','width','minZoom','maxZoom','tileSize'):
            if k in m: print('  ',k, json.dumps(m[k],ensure_ascii=False)[:300])
        print('  floors sample:', json.dumps((m.get('floors') or [])[:3],ensure_ascii=False)[:600])
