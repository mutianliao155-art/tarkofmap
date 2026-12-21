"""Refresh public Wiki doll coordinates. Run from repository root with Python 3."""
import json
import math
import re
from pathlib import Path
from urllib.request import urlopen

SITE = 'https://www.eftarkov.com'
MAPS = dict(line.split() for line in """
653e6760052c01c1c805532f sandbox
55f2d3fd4bdc2d5f408b4567 factory
56f40101d2720b2a4d8b45d6 bigmap
5704e3c2d2720bac5b8b4567 woods
5704e4dad2720bb55b8b4567 lighthouse
5704e554d2720bac5b8b456e shoreline
5714dbc024597771384a510d interchange
5704e5fad2720bc05b8b4567 rezervbase
5714dc692459777137212e12 tarkovstreets
6733700029c367a3d40b02af labyrinth
""".strip().splitlines())


def fetch(path):
    with urlopen(SITE + path, timeout=30) as response:
        return response.read().decode('utf8')


def projector(js, mid, target):
    # Read numeric calibration only. Never execute remote scripts.
    block = js.split("'" + mid + "': {", 1)[1].split('floor', 1)[0]
    numbers = {k: float(v) for k, v in re.findall(r'(\w+):\s*(-?[\d.]+)', block)}
    a = numbers.get('xFromX', numbers.get('scaleX'))
    b = numbers.get('xFromZ', 0)
    c = numbers.get('yFromX', 0)
    d = numbers.get('yFromZ', numbers.get('scaleZ'))
    det = a*d - b*c
    samples = [tuple(map(float, row)) for row in re.findall(
        r'x:\s*([-\d.]+),\s*z:\s*([-\d.]+),\s*dx:\s*([-\d.]+),\s*dy:\s*([-\d.]+)', block)]
    if 'correctionPoints' in block and not samples:
        raise ValueError(mid)

    def offset(x, z):
        sx = sy = sw = 0
        for px, pz, dx, dy in samples:
            dist = math.hypot(x-px, z-pz)
            if dist < .05:
                return dx, dy
            if dist <= numbers.get('correctionRadius', math.inf):
                w = dist ** -numbers.get('correctionPower', 2)
                sx, sy, sw = sx+w*dx, sy+w*dy, sw+w
        return (sx/sw, sy/sw) if sw else (0, 0)

    def convert(point):
        X = float(point['x']) - numbers['originX']
        Y = float(point['y']) - numbers['originY']
        dx = dy = 0
        for _ in range(40):
            x = ((X-dx)*d - (Y-dy)*b)/det
            z = ((Y-dy)*a - (X-dx)*c)/det
            dx, dy = offset(x, z)
            if math.hypot(a*x+b*z+dx-X, c*x+d*z+dy-Y) < .01:
                break
        else:
            raise ValueError(('projection', mid, point['id']))
        def axis(i, j, k):
            return round(target[i]*x + target[j]*z + target[k], 6)
        u, v = axis('A','B','C'), axis('D','E','F')
        if not (0 <= u <= 1 and 0 <= v <= 1):
            raise ValueError((mid, u, v))
        return u, v
    return convert


def photos(marker):
    paths = []
    for url in marker.get('image_urls') or []:
        match = re.fullmatch(r'/uploads/infoImg/([0-9]+\.webp)', url)
        if not match:
            raise ValueError(url)
        paths.append('guide-images/doll-' + match[1])
    return paths


def main():
    maps = json.loads(Path('maps.json').read_text('utf8'))
    out = {}
    js = None
    for mid, key in MAPS.items():
        page = fetch('/map/' + mid)
        if js is None:
            js = fetch(re.search(r'src="(/assets/js/interactive-map.js[^"]*)"', page)[1])
        data = json.loads(page.split('id="map-config" type="application/json">')[1].split('</script>')[0])
        # Local Labyrinth raster has a different crop. Keep its verified marker layer.
        if key == 'labyrinth':
            local = json.loads(Path('yx-markers.json').read_text('utf8'))[key]
            tagged = {p['title']: photos(p) for p in data['markers'] if '玩偶' in p['category']}
            rows = [dict(u=r['u'], v=r['v'], t=r['n'], pics=tagged[r['n']]) for r in local if '玩偶' in r['c']]
            if len(rows) != 15:
                raise ValueError('Check local Labyrinth markers')
            out[key] = rows
            continue
        project = projector(js, mid, maps[key])
        floors = {f['key']: f['name'] for f in data['floors']}
        rows = []
        for p in data['markers']:
            if '玩偶' not in p['category'] or p['marker_type'] != 'point':
                continue
            u, v = project(p)
            f = str(p['floor_key'])
            title = p['category'] if key == 'labyrinth' else '玩偶刷点'
            rows.append(dict(u=u, v=v, f=f, t=title+' · '+floors[f], pics=photos(p)))
        if not rows or data['mapId'] != mid:
            raise ValueError(key)
        print(key, len(rows), sorted({r['f'] for r in rows}))
        out[key] = rows
    Path('dolls.json').write_text(json.dumps(out, ensure_ascii=False, indent=1)+'\n', 'utf8')


if __name__ == '__main__':
    main()
