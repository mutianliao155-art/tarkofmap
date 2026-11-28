import re,os
W=r'C:/Users/XOS/Documents/deepseek-harness/default-workspace'
src=open(os.path.join(W,'Labs.svg'),encoding='utf-8').read()
body=src[src.index('>',src.index('<svg'))+1:]
# find top-level groups by scanning <g / </g> depth
def groups(text):
    out=[]
    i=0
    while True:
        m=re.search(r'<g\b[^>]*>', text[i:])
        if not m: break
        start=i+m.start(); i=start+1
        depth=0; j=m.start()
        for mm in re.finditer(r'<g\b[^>]*>|</g>', text[start:]):
            if mm.group(0).startswith('</'):
                depth-=1
                if depth<=0: 
                    out.append(text[start:start+mm.end()])
                    i=start+mm.end()
                    break
            else: depth+=1
    return out
gs=groups(body)
print('top groups', len(gs))
for g in gs:
    m=re.match(r'<g[^>]*id="([^"]+)"', g)
    print(m.group(1), len(g))
head='<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" xml:space="preserve" version="1.1" viewBox="0 0 720 586">\n<style>.shadow{filter:drop-shadow(0 0 8px #000)}</style>\n'
names={'Technical_Level':'lab-tech','First_Level':'lab-1','Second_Level':'lab-2'}
for g in gs:
    m=re.match(r'<g[^>]*id="([^"]+)"', g)
    n=names.get(m.group(1))
    if n:
        open(os.path.join(W, n+'.svg'),'w',encoding='utf-8').write(head+g+'\n</svg>\n')
        print('wrote', n, len(g))
