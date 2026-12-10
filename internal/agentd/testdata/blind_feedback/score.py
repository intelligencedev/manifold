import collections,json,math,pathlib,statistics,sys
p=pathlib.Path(__file__).resolve().parent
refs=json.loads((p/'reference.json').read_text())
cases={c['id']:c for c in json.loads((p/'cases.json').read_text())}
rows=[json.loads(l.split('BLIND_ROW ',1)[1]) for l in pathlib.Path(sys.argv[1]).read_text().splitlines() if 'BLIND_ROW ' in l]
assert len(rows)==len(refs) and {r['id'] for r in rows}==set(refs)
(p/'predictions.json').write_text(json.dumps(rows,indent=2)+'\n')
ok=[r for r in rows if r['status']=='ok']
def gold(r):return refs[r['id']]
def right(r,i):return gold(r)[i]==r[['target','relation'][i]]
assigned=[r for r in rows if gold(r)[0]]
ms=sorted(r['ms'] for r in ok)
counts=collections.Counter(r['status'] for r in rows)
print('status',counts,'target',sum(right(r,0) for r in ok),'relation',sum(right(r,1) for r in ok),'joint',sum(all(right(r,i) for i in (0,1)) for r in ok))
print('abstain',sum(not r['target'] for r in ok),'appropriate',sum(not r['target'] and right(r,0) for r in ok),'recall',sum(gold(r)[0] in r.get('candidates',[]) for r in assigned),'of',len(assigned))
print('false confirms/corrects',*[sum(r['relation']==v and not all(right(r,i) for i in (0,1)) for r in ok) for v in ['confirms','corrects']])
print('tokens',sum(r['input'] for r in ok),sum(r['output'] for r in ok),'ms median/p95',statistics.median(ms) if ms else None,ms[math.ceil(.95*len(ms))-1] if ms else None)
for r in rows:
 if r['status']!='ok' or not all(right(r,i) for i in (0,1)):print(r['id'],cases[r['id']]['followup'],gold(r),r)
