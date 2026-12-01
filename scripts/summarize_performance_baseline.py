#!/usr/bin/env python3
"""Validate opt-in baseline artifacts, produce descriptive CSV/tables/SVG plots.

Quantiles: nearest rank; p95 only for n>=100, p99 only for n>=1000.
Native profiling/pilots are excluded from primary repeated timing statistics.
"""
import argparse
import collections
import csv
import hashlib
import html
import json
import math
from pathlib import Path
import statistics
import xml.etree.ElementTree as ET

ALGORITHMS=['baseline','nfp_greedy','genetic','simulated_annealing','hybrid']
COLORS=['#2563eb','#059669','#d97706','#dc2626','#9333ea']


def load(path):return [json.loads(x) for x in path.read_text().splitlines()] if path.exists() else []
def write_csv(path,rows,keys=None):
 keys=keys or sorted(set().union(*(r.keys() for r in rows)))
 with path.open('w',newline='') as f:
  w=csv.DictWriter(f,fieldnames=keys);w.writeheader();w.writerows({k:json.dumps(v) if isinstance(v,(dict,list)) else v for k,v in r.items()} for r in rows)
def stats(xs):
 if not xs:return {'n':0,'median':None,'min':None,'max':None,'p95':None,'p99':None}
 xs=sorted(xs);n=len(xs)
 return dict(n=n,median=statistics.median(xs),min=xs[0],max=xs[-1],p95=xs[math.ceil(.95*n)-1] if n>=100 else None,p99=xs[math.ceil(.99*n)-1] if n>=1000 else None)
def canonical(v):return json.dumps(v,sort_keys=True,separators=(',',':'))


def line_svg(path,title,xlabel,ylabel,series,log_y=False,note=''):
 # Standalone SVG follows existing plot_lab_metrics.py; no project dependency.
 w,h=1050,480;l,r,t,b=95,25,80,105
 values=[p for _,points in series for p in points]
 if not values:return
 xmin=min(x for x,y in values);xmax=max(x for x,y in values);xmax=max(xmax,xmin+1)
 transform=lambda y:math.log10(y) if log_y else y
 ymin=min(transform(y) for x,y in values) if log_y else 0;ymax=max(transform(y) for x,y in values);ymax=max(ymax,ymin+1e-6)
 pad=(ymax-ymin)*.08;ymin-=pad if log_y else 0;ymax+=pad
 def point(x,y):return l+(x-xmin)/(xmax-xmin)*(w-l-r),h-b-(transform(y)-ymin)/(ymax-ymin)*(h-t-b)
 svg=[f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {w} {h}" role="img" aria-label="{html.escape(title)}">','<rect width="100%" height="100%" fill="white"/>',f'<text x="{l}" y="28" font-family="sans-serif" font-size="19">{html.escape(title)}</text>',f'<text x="{l}" y="53" font-family="sans-serif" font-size="11">{html.escape(note)}</text>']
 for i in range(6):
  y=ymin+(ymax-ymin)*i/5;value=10**y if log_y else y;py=h-b-(y-ymin)/(ymax-ymin)*(h-t-b)
  svg += [f'<line x1="{l}" y1="{py}" x2="{w-r}" y2="{py}" stroke="#ddd"/>',f'<text x="{l-8}" y="{py+4}" text-anchor="end" font-family="sans-serif" font-size="12">{value:.3g}</text>']
 for i in range(6):
  x=xmin+(xmax-xmin)*i/5;px=point(x,values[0][1])[0];svg.append(f'<text x="{px}" y="{h-b+24}" text-anchor="middle" font-family="sans-serif" font-size="12">{x:.3g}</text>')
 for i,(name,points) in enumerate(series):
  xy=[point(x,y) for x,y in points];svg.append(f'<polyline points="'+ ' '.join(f'{x:.2f},{y:.2f}' for x,y in xy)+f'" fill="none" stroke="{COLORS[i%5]}" stroke-width="2"/>')
  for x,y in xy:svg.append(f'<circle cx="{x}" cy="{y}" r="3" fill="{COLORS[i%5]}"/>')
  svg.append(f'<text x="{l+(i%3)*300}" y="{h-20-(i//3)*18}" font-family="sans-serif" font-size="12" fill="{COLORS[i%5]}">{html.escape(name)}</text>')
 svg += [f'<text x="{w/2}" y="{h-58}" text-anchor="middle" font-family="sans-serif" font-size="13">{html.escape(xlabel)}</text>',f'<text transform="translate(20 {h/2}) rotate(-90)" text-anchor="middle" font-family="sans-serif" font-size="13">{html.escape(ylabel)}</text>','</svg>']
 text='\n'.join(svg);ET.fromstring(text);path.write_text(text)


def main():
 p=argparse.ArgumentParser(description=__doc__);p.add_argument('artifacts',type=Path);a=p.parse_args();out=a.artifacts
 native=load(out/'native_runs.jsonl');fixtures=json.loads((out/'fixtures_manifest.json').read_text());fixture_map={f['case']:f for f in fixtures}
 for f in fixtures:
  f['canonical_sha256']=hashlib.sha256(canonical(f['problem']).encode()).hexdigest()
  problem=f['problem']
  vertices=lambda poly:len(poly['Exterior']['Points'])+sum(len(h['Points']) for h in poly.get('Holes') or [])
  f['surface_vertices']=vertices(problem['Surface']);f['surface_holes']=len(problem['Surface'].get('Holes') or [])
  f['requested_count']=sum(x['Quantity'] for x in problem['Patterns'])
  f['pattern_vertices']={str(x['PatternID']):vertices(x['Geometry']) for x in problem['Patterns']}
  f['obstacle_count']=len(problem['Obstacles'] or []);f['total_vertices_scope']='unique supplied geometries, including each obstacle; pattern quantities not multiplied'

 (out/'fixtures_manifest.json').write_text(json.dumps(fixtures,indent=2))
 corpus=load(out/'native_corpus.jsonl')
 for row in corpus:
  assert canonical(row['Problem'])==canonical(fixture_map[row['Name']]['problem']),f'Changed dataset: {row["Name"]}'
  assert len(row['Formed'])==row['Result']['Metrics']['PlacedCount']
  metrics=row['Result']['Metrics'];unplaced=sum(x['Quantity'] for x in row['Result']['Unplaced'] or [])
  assert metrics['RequestedCount']==metrics['PlacedCount']+unplaced
  assert math.isclose(metrics['Utilization'],metrics['PlacedArea']/metrics['SurfaceArea'],rel_tol=1e-9,abs_tol=1e-12)
 # Normalize an early harness field label; raw Go logs remain untouched.
 for r in native:
  if 'heap_live_bytes' in r:r['heap_alloc_bytes']=r.pop('heap_live_bytes')
  r['heap_alloc_definition']='runtime.MemStats.HeapAlloc; may include uncollected garbage; not peak/live GC heap'
  timed=r['status']=='COMPLETED' and not r['instrumented_profile']
  r['ns_op']=round(r['duration_ms']*1e6) if timed else None
  r['B_op']=r['total_alloc_bytes'] if timed else None
  r['allocs_op']=r['allocs'] if timed else None
  if r['status']=='COMPLETED':
   assert math.isclose(r['quality']['metrics']['PlacedArea'],r['quality']['fitness']['PlacedArea'],rel_tol=1e-9,abs_tol=1e-9)
 (out/'native_runs.jsonl').write_text(''.join(json.dumps(r)+'\n' for r in native))
 primary=[r for r in native if r['phase'].startswith(('repeat','heavy-repeat')) and not r['instrumented_profile']]
 # Slow heavy pilot-only runs remain explicitly n=1, never mixed with warm-up for common cases.
 primary += [r for r in native if r['phase']=='heavy-pilot' and not any(x['case']==r['case'] and x['algorithm']==r['algorithm'] for x in primary)]
 groups=collections.defaultdict(list)
 for r in primary:groups[r['case'],r['algorithm']].append(r)
 summary=[]
 for (case,algorithm),rows in sorted(groups.items()):
  valid=[r for r in rows if r['status']=='COMPLETED' and r.get('quality',{}).get('valid')]
  xs=[r['duration_ms'] for r in valid];s=stats(xs)
  row={'case':case,'algorithm':algorithm,'profile':'cpu2_mem1g_go126_cold','statuses':dict(collections.Counter(r['status'] for r in rows)),**s}
  for key in ['total_alloc_bytes','allocs','cpu_ms','rss_peak_kib','gc_count','gc_pause_ns','nfp_calls','cache_hits','cache_misses']:
   row[key+'_median']=statistics.median(r[key] for r in valid) if valid else None
  for key in ['PlacedCount','RequestedCount','PlacedArea','SurfaceArea','Utilization']:
   values=[r['quality']['metrics'][key] for r in valid];row[key+'_min']=min(values) if values else None;row[key+'_max']=max(values) if values else None
  for key in ['UsedArea','UsedHeight']:
   values=[r['quality']['fitness'][key] for r in valid];row[key+'_median']=statistics.median(values) if values else None
  row['seed_values']=sorted(set(r['seed'] for r in rows));summary.append(row)
 write_csv(out/'native_summary.csv',summary);(out/'native_summary.json').write_text(json.dumps(summary,indent=2))
 write_csv(out/'native_runs.csv',native)
 manifest=[]
 for f in fixtures:
  for algorithm in ALGORITHMS:
   done=[r for r in native if r['case']==f['case'] and r['algorithm']==algorithm]
   manifest.append({'case':f['case'],'algorithm':algorithm,'status':'SKIP' if not done else 'PASS' if all(r['status']=='COMPLETED' for r in done) else 'PARTIAL','outcomes':dict(collections.Counter(r['status'] for r in done)),'runs':len(done),'reason':'Bounded selected heavy matrix; no full Cartesian product' if not done else None})
 (out/'workload_manifest.json').write_text(json.dumps(manifest,indent=2))
 # Keep profiling rows separate from n=1 operation timings in plots and statistics.
 mapping={(r['case'],r['algorithm']):r for r in summary}
 lines=['|Case|Algorithm|n completed|ms median [min,max]|Placed min..max|Used area median|TotalAlloc MiB median|','|---|---|---:|---|---|---:|---:|']
 for r in summary:
  wall=f"{r['median']:.3f} [{r['min']:.3f},{r['max']:.3f}]" if r['n'] else str(r['statuses'])
  alloc=f"{r['total_alloc_bytes_median']/2**20:.2f}" if r['n'] else ''
  lines.append(f"|{r['case']}|{r['algorithm']}|{r['n']}|{wall}|{r['PlacedCount_min']}..{r['PlacedCount_max']}|{r['UsedArea_median']}|{alloc}|")
 (out/'native_table.md').write_text('\n'.join(lines)+'\n')
 for title,cases,filename in [('rectangles',[(6,'rect6'),(20,'rect20'),(50,'rect50'),(100,'rect100')],'scaling-count.svg'),('radial vertices',[(12,'radial12'),(32,'radial32'),(64,'radial64')],'scaling-vertices.svg'),('allowed rotations',[(2,'angles2'),(4,'angles4'),(12,'angles12'),(36,'angles36')],'scaling-rotations.svg')]:
  series=[]
  for algorithm in ALGORITHMS[:2]:
   points=[(x,mapping[name,algorithm]['median']) for x,name in cases if (name,algorithm) in mapping and mapping[name,algorithm]['n']]
   series.append((algorithm,points))
  line_svg(out/filename,'Native scaling: '+title,title,'Optimize milliseconds (log10 scale)',series,True,'Cold cpu2 / 1GiB; n=3 or 6 per point; completed medians only; timeout/missing points omitted, see manifest')
 common=['simple_control','mixed_polygons','with_obstacle','constrained_space']
 line_svg(out/'native-time.svg','Five algorithms / four standard problems','case index: 1 simple, 2 mixed, 3 obstacle, 4 constrained','Optimize milliseconds (log10 scale)',[(alg,[(i+1,mapping[c,alg]['median']) for i,c in enumerate(common) if (c,alg) in mapping and mapping[c,alg]['n']]) for alg in ALGORITHMS],True,'Cold cpu2 / 1GiB; n=6; min/max in native_summary.csv; no profiling or warm-up samples')
 line_svg(out/'native-quality.svg','Placed quantity / identical standard problems','case index: 1 simple, 2 mixed, 3 obstacle, 4 constrained','Placed quantity (minimum across measured seeds)',[(alg,[(i+1,mapping[c,alg]['PlacedCount_min']) for i,c in enumerate(common) if (c,alg) in mapping and mapping[c,alg]['n']]) for alg in ALGORITHMS],False,'Quality also includes used area/height, strict geometry and source invariants; see CSV')
 for key,filename,title,unit,divisor in [('total_alloc_bytes_median','native-allocations.svg','Total allocations','Allocated MiB per Optimize',2**20),('cpu_ms_median','native-cpu.svg','Optimize CPU time','CPU milliseconds',1),('rss_peak_kib_median','native-rss.svg','Process RSS peak','Linux getrusage MaxRSS MiB',1024)]:
  line_svg(out/filename,title+' / standard problems','case index: 1 simple, 2 mixed, 3 obstacle, 4 constrained',unit,[(alg,[(i+1,mapping[c,alg][key]/divisor) for i,c in enumerate(common) if (c,alg) in mapping and mapping[c,alg]['n']]) for alg in ALGORITHMS],key!='rss_peak_kib_median','Cold cpu2 / 1GiB; n=6; RSS includes fixture/runtime, allocations are not peak RAM; log scale for CPU/allocations')
 http=load(out/'http_requests.jsonl');http_groups=collections.defaultdict(list)
 for r in http:http_groups[r['workload'],r['type'],r['target'],r['status']].append(r)
 hs=[]
 for keys,rs in sorted(http_groups.items(),key=lambda x:str(x[0])):
  hs.append(dict(zip(['workload','type','target','status'],keys))|stats([r['latency_ms'] for r in rs]))
 write_csv(out/'http_summary.csv',hs,['workload','type','target','status','n','median','min','max','p95','p99'])
 if http:write_csv(out/'http_requests.csv',http)
 phases=json.loads((out/'load_phases.json').read_text()) if (out/'load_phases.json').exists() else []
 for phase in phases:phase['completed_per_second']=phase['accepted']/phase['elapsed_s'];phase['offered_per_second']=phase['offered']/phase['elapsed_s']
 write_csv(out/'load_summary.csv',phases,['workload','clients','offered','elapsed_s','accepted','rejected','think_time_s','completed_per_second','offered_per_second'])
 soak=collections.defaultdict(list)
 for r in http:
  if r['workload'].startswith('soak') and r['status']==200:soak[r['type']].append(r['latency_ms'])
 line_svg(out/'http-latency.svg','Steady state HTTP latency by request class','Latency milliseconds','Empirical CDF',[(key+f' (n={len(xs)})',[(x,(i+1)/len(xs)) for i,x in enumerate(sorted(xs)) if i%max(1,len(xs)//200)==0 or i==len(xs)-1]) for key,xs in sorted(soak.items())],False,'4 closed-loop clients, 150ms think time; completed HTTP200; rejected outcomes remain in CSV')
 growth=[];maintenance=[]
 for name,marker,dest in [('operational.log','GROWTH_ROW ',growth),('maintenance.log','MAINTENANCE_BASELINE ',maintenance)]:
  log=out/name
  if log.exists():
   for line in log.read_text().splitlines():
    if marker in line:dest.append(json.loads(line.split(marker,1)[1]))
 write_csv(out/'growth.csv',growth,['checkpoint_saves','elapsed_ms','operations','uc_latency_p50_ms','uc_latency_p95_ms','uc_latency_max_ms','pool_open','pool_in_use','pool_wait_count','goroutines'])
 write_csv(out/'maintenance.csv',maintenance,['schema','enabled','fixture','before','after','expired','purged','batches','read_sql_ms','elapsed_ms','pool'])
 if growth:
  line_svg(out/'growth.svg','Infrastructure fixture growth (not native optimizer throughput)','Committed saves','Bytes',[(label,[(r['checkpoint_saves'],r['operations']['nesting_operations'][key]) for r in growth]) for label,key in [('logical JSON','logical_json_bytes'),('stored JSON','stored_json_bytes'),('relation including indexes/TOAST','total_relation_bytes')]],False,'Gated Baseline fixture; 5000 commits + 100 expiry; logical payload and physical disk are different metrics')
 worker_http=[];worker_http_summary=[]
 worker_log=out/'maintenance-http.log'
 if worker_log.exists():
  for line in worker_log.read_text().splitlines():
   if 'MAINTENANCE_HTTP_BASELINE ' not in line:continue
   case=json.loads(line.split('MAINTENANCE_HTTP_BASELINE ',1)[1]);samples=case.pop('samples')
   (out/('worker-http-on.json' if case['enabled'] else 'worker-http-off.json')).write_text(json.dumps(case,indent=2))
   by_type=collections.defaultdict(list)
   for sample in samples:
    endpoint=sample['Endpoint'];kind='POST native' if endpoint.startswith('POST') else 'GET history' if '/history' in endpoint else 'GET status' if '/operations/' in endpoint else 'GET placements'
    row={'enabled':case['enabled'],'type':kind,'latency_ms':sample['Milliseconds'],'http_status':sample['Status'],'network_error':sample['Error'],'started_unix_ms':sample['StartedUnixMS'],'profile':'test API Go1.26/pool8/GOMEM384MiB; parent+child cpu2_mem1g'}
    worker_http.append(row);by_type[kind].append(row['latency_ms'])
   for kind,xs in by_type.items():worker_http_summary.append({'enabled':case['enabled'],'type':kind,**stats(xs)})
 write_csv(out/'maintenance_http_requests.csv',worker_http,['enabled','type','latency_ms','http_status','network_error','started_unix_ms','profile'])
 write_csv(out/'maintenance_http_summary.csv',worker_http_summary,['enabled','type','n','median','min','max','p95','p99'])
 if maintenance:
  on=next(r for r in maintenance if r['enabled'])
  line_svg(out/'compaction.svg','Compaction: logical payload and physical relation','0 before, 1 after','Bytes (log10 scale)',[(name,[(0,on['before'][key]),(1,on['after'][key])]) for name,key in [('logical JSON','logical_json_bytes'),('stored JSON','stored_json_bytes'),('physical relation','relation_bytes')]],True,'n=1 infrastructure experiment; 200 payloads, batches of 100; physical space is not reclaimed by compaction')
 for prefix,title in [('native-c','Native load (SA, six parts)'),('read-c','Read/replay-heavy load')]:
  chosen=[r for r in phases if r['workload'].startswith(prefix)]
  line_svg(out/('load-native.svg' if prefix=='native-c' else 'load-read.svg'),title,'Concurrent clients','Requests per second',[(name,[(r['clients'],r[key]/r['elapsed_s']) for r in chosen]) for name,key in [('completed','accepted'),('rejected','rejected')]],False,'One closed-loop phase per point; not a capacity/SLA estimate; native n=2/4/8/16, read n=600')
 if worker_http_summary:
  kinds=sorted(set(r['type'] for r in worker_http_summary))
  line_svg(out/'worker-http.svg','HTTP latency with worker off/on (test API)','0 worker off, 1 worker on','Latency p95 milliseconds',[(kind,[(int(r['enabled']),r['p95']) for r in worker_http_summary if r['type']==kind]) for kind in kinds],False,'One phase per mode; 4 clients; POST n=100, each GET n=300; pool8/GOMEM384MiB, not production pool25')
 stage18=[];lablog=out/'stage18.log'
 if lablog.exists():
  for line in lablog.read_text().splitlines():
   if 'LOAD_PHASE_JSON ' not in line:continue
   phase=json.loads(line.split('LOAD_PHASE_JSON ',1)[1]);samples=phase.pop('Samples')
   (out/'stage18_diagnostics.json').write_text(json.dumps(phase,indent=2))
   for sample in samples:stage18.append(dict(sample,profile='test API Go1.26/pool8/GOMEM384MiB; aggregate cpu2_mem1g'))
 write_csv(out/'stage18_requests.csv',stage18,['StartedUnixMS','Algorithm','Endpoint','Status','Milliseconds','Error','profile'])
 status={'native':dict(collections.Counter(r['status'] for r in native)),'corpus_rows':len(corpus),'http_rows':len(http),'http_statuses':dict(collections.Counter(r['status'] for r in http)),'workload_combinations':len(manifest),'skipped_combinations':sum(x['status']=='SKIP' for x in manifest),'checks':load(out/'checks_manifest.jsonl')}
 (out/'results_summary.json').write_text(json.dumps(status,indent=2))
 print(json.dumps({k:v for k,v in status.items() if k!='checks'},indent=2))


if __name__=='__main__':main()
