"""Cache the public map photos for offline hover. Argument: application folder."""
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
import json
import re
import sys
import time
from urllib.request import urlopen

def cache(name):
    photo = re.fullmatch(r'guide-images/doll-([0-9]+\.webp)', name)
    if not photo:
        raise ValueError(name)
    target = root / name
    if target.is_file():
        return
    url = 'https://www.eftarkov.com/uploads/infoImg/' + photo[1]
    for attempt in range(4):
        try:
            with urlopen(url, timeout=25) as response:
                data = response.read()
            if data[:4] != b'RIFF' or data[8:12] != b'WEBP' or int.from_bytes(data[4:8], 'little')+8 != len(data):
                raise ValueError('invalid webp')
            part = target.with_suffix('.part')
            part.write_bytes(data)
            part.replace(target)
            return
        except (OSError, ValueError):
            if attempt == 3:
                raise
            time.sleep(2**attempt)


if __name__ == '__main__':
    root = Path(sys.argv[1]).resolve(strict=True)
    (root / 'guide-images').mkdir(exist_ok=True)
    layers = json.loads(Path('dolls.json').read_text('utf8'))
    paths = sorted({path for rows in layers.values() for p in rows for path in p['pics']})
    with ThreadPoolExecutor(4) as pool:
        for i, _ in enumerate(pool.map(cache, paths), 1):
            if i % 50 == 0 or i == len(paths):
                print(i, '/', len(paths), flush=True)
