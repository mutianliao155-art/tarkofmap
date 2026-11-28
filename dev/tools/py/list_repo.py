import json,urllib.request,re
u='https://data.jsdelivr.com/v1/packages/gh/the-hideout/tarkov-dev@main?structure=flat'
d=json.load(urllib.request.urlopen(urllib.request.Request(u, headers={'User-Agent':'Mozilla/5.0'}), timeout=60))
files=[f['name'] for f in d.get('files',[])]
print('total', len(files))
hits=[f for f in files if ('map' in f.lower() or 'key' in f.lower()) and f.endswith('.json')]
print(len(hits))
for h in hits[:40]: print(h)