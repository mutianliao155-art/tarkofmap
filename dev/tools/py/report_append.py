# -*- coding: utf-8 -*-
import io,sys
sys.stdout=io.TextIOWrapper(sys.stdout.buffer,encoding='utf-8')
notes=open('dev/reports/eftarkov-notes.md',encoding='utf-8').read()
with open('dev/reports/data-refresh.md','a',encoding='utf-8') as f: f.write('\n'+notes)
print('appended', len(notes))
