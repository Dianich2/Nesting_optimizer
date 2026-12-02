#!/usr/bin/env python3
"""Append-only, provenance-bound native A/B experiment. No database access."""
import argparse
import collections
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import tarfile
import time
import uuid

ROOT=Path(__file__).resolve().parents[1]
HEAD='644651ec12c680c197af835dd9555e171dfe3134'
SEEDS=[20261201,20261202,20261203]*2
TARGET=[(c,a) for c in ['simple_control','concave10'] for a in ['genetic','simulated_annealing','hybrid']]
GUARDS=[(c,a) for c in ['simple_control','radial12'] for a in ['baseline','nfp_greedy']]

def require(ok,message):
 if not ok:raise RuntimeError(message)
def sha(path):return hashlib.sha256(Path(path).read_bytes()).hexdigest()
def canonical(value):return json.dumps(value,sort_keys=True,separators=(',',':'))
def append(path,value):
 with path.open('a') as f:f.write(json.dumps(value)+'\n')
def tree_hash(root):
 h=hashlib.sha256()
 for p in sorted(root.rglob('*')):
  if p.is_file():h.update(str(p.relative_to(root)).encode()+b'\0'+p.read_bytes()+b'\0')
 return h.hexdigest()
def shell(args,**kw):return subprocess.run(args,capture_output=True,text=True,timeout=kw.pop('timeout',180),**kw)

def paired_gate(rows,expected):
 groups=collections.defaultdict(list)
 for r in rows:
  if r['phase']=='timing':groups[r['pair_id']].append(r)
 require(set(groups)==set(expected),'missing/unplanned pairs')
 result=[]
 for pair,group in groups.items():
  require(len(group)==2 and {r['variant'] for r in group}=={'A','B'},'pair must have exactly A and B')
  a=next(r for r in group if r['variant']=='A');b=next(r for r in group if r['variant']=='B')
  for field in ['input_hash','seed','case','algorithm','limits','go_version','flags','harness_hash','runner_hash','image','head']:
   require(a[field]==b[field],f'pair mismatch: {pair}/{field}')
  require(a['status']==b['status'],f'outcome changed: {pair}')
  require(a.get('full_deterministic')==b.get('full_deterministic'),f'FULL RESULT CHANGED: {pair}')
  if a['status']=='COMPLETED':result.append({'pair_id':pair,'case':a['case'],'algorithm':a['algorithm'],'wall_ratio':b['duration_ms']/a['duration_ms'],'cpu_ratio':b['cpu_ms']/a['cpu_ms'],'alloc_ratio':b['total_alloc_bytes']/a['total_alloc_bytes'],'rss_ratio':b['rss_peak_kib']/a['rss_peak_kib']})
  else:result.append({'pair_id':pair,'case':a['case'],'algorithm':a['algorithm'],'status':a['status'],'wall_ratio':None})
 return result

def run_native(out, meta, case, algorithm, seed, variant, phase, pair, *, binary_stem=None, mode9c=False, operations=1, track_sequences=False, runner=None, scope_dir=None):
 stem=binary_stem or variant
 proof=json.loads((out/(stem+'.json')).read_text());binary=out/(stem+'.test');require(sha(binary)==proof['binary_sha'],'binary changed')
 from optimization_9b_scope import owned, guard_protected
 database_scope=scope_dir or out
 owned(database_scope)
 require(tree_hash(out/('source-'+variant)/'backend')==proof['source_hash'],'source changed')
 run_id=uuid.uuid4().hex;name=('n9c-' if mode9c else 'n9b-')+meta['id'][:8]+'-'+run_id[:12]
 require(shell(['docker','inspect',name]).returncode != 0,'native container name collision')
 artifact_mount=out/'profiles' if mode9c else out
 artifact_mount.mkdir(exist_ok=True)
 cmd=['docker','run','--name',name,'--label','nesting.9b.scope='+meta['id'],'--network=none','--cpus=2','--memory=1g','--memory-swap=1g','--pids-limit=128','--read-only','--tmpfs','/tmp:rw,noexec,nosuid,size=32m','--user',f'{os.getuid()}:{os.getgid()}','-v',str(binary)+':/bench:ro','-v',str(artifact_mount)+':/artifacts','-e','NESTING_BASELINE=1','-e','GOMAXPROCS=2','-e','GOMEMLIMIT=768MiB','-e','GOGC=100','-e','BASELINE_CASE='+case,'-e','BASELINE_ALGORITHM='+algorithm,'-e','BASELINE_SEED='+str(seed),'-e','BASELINE_LIMIT=40','-e','BASELINE_RUN_ID='+run_id]
 if mode9c:
  cmd+=['-e','BASELINE_9C=1','-e','BASELINE_BLOCK='+str(operations),'-e','BASELINE_9C_TRACK_SEQUENCES='+str(int(track_sequences))]
 if phase=='profile':cmd+=['-e','BASELINE_CPU_ONLY=1','-e','BASELINE_PROFILE=/artifacts/'+run_id]
 cmd += [meta['image'],'/bin/sh','-c','echo CGROUP_BEGIN; cat /sys/fs/cgroup/cpu.stat; /bench -test.run=^TestPerformanceBaselineRun$ -test.v -test.timeout=55s; code=$?; echo CGROUP_END; cat /sys/fs/cgroup/cpu.stat; echo MEMORY_PEAK; cat /sys/fs/cgroup/memory.peak; exit "$code"']
 append(out/'commands.jsonl',{'run_id':run_id,'argv':cmd,'utc':time.time()})
 row=meta|proof|{'run_id':run_id,'pair_id':pair,'variant':variant,'phase':phase,'case':case,'algorithm':algorithm,'seed':seed,'host_loadavg':os.getloadavg(),'runner_hash':sha(runner) if runner else sha(Path(__file__))};row.pop('criterion',None)
 if mode9c:row['runner_common_hash']=sha(Path(__file__))
 try:
  r=shell(cmd,timeout=65);text=r.stdout+r.stderr;(out/(run_id+'.log')).write_text(text)
  row['cgroup_data']=text[text.find('CGROUP_END'):].strip() if 'CGROUP_END' in text else None
  found=[l.split('BASELINE_RUN ',1)[1] for l in text.splitlines() if 'BASELINE_RUN ' in l]
  inspection=shell(['docker','inspect',name])
  if inspection.returncode!=0:
   row['status']='INFRA_ERROR'
  else:
   info=json.loads(inspection.stdout)[0];require(info['Config']['Labels'].get('nesting.9b.scope')==meta['id'],'wrong native scope')
   row['docker_id']=info['Id'];row['oom_killed']=info['State']['OOMKilled'];row['actual_limits']={k:info['HostConfig'][k] for k in ['NanoCpus','Memory','MemorySwap','ReadonlyRootfs']}
   if found and r.returncode==0:
    parsed=json.loads(found[-1]);lexical=json.loads(found[-1],parse_int=str,parse_float=str);row.update(parsed)
    corpus=row.pop('corpus',None);row['full_deterministic']=canonical({'result':lexical.get('corpus',{}).get('Result'),'fitness':lexical.get('quality',{}).get('fitness') if lexical.get('quality') else None,'error':parsed.get('error'),'status':parsed['status']})
    if corpus:append(out/'corpus.jsonl',dict(corpus,RunID=run_id,PairID=pair,Variant=variant,Seed=seed))
   else:row['status']='OOM' if info['State']['OOMKilled'] else 'INVALID' if '--- FAIL:' in text else 'INFRA_ERROR'
 except subprocess.TimeoutExpired as e:
  row['status']='WATCHDOG_TIMEOUT'
  output=(e.stdout or b'')+(e.stderr or b'')
  if isinstance(output,bytes):output=output.decode(errors='replace')
  (out/(run_id+'.log')).write_text(output)
 finally:
  found=shell(['docker','inspect',name]);
  if found.returncode==0:
   info=json.loads(found.stdout)[0];require(info['Config']['Labels'].get('nesting.9b.scope')==meta['id'],'refuse native cleanup');require(info['Name']=='/'+name,'native ID/name mismatch')
   require(any(m['Source']==str(binary) and m['Destination']=='/bench' and not m['RW'] for m in info['Mounts']),'binary mount mismatch')
   require(any(m['Source']==str(artifact_mount) and m['Destination']=='/artifacts' for m in info['Mounts']),'artifact mount mismatch')
   guard_protected(database_scope)
   require(shell(['docker','rm','-f',info['Id']]).returncode==0,'native cleanup failed')
 append(out/'runs.jsonl',row);print(phase,variant,case,algorithm,seed,row['status'],round(row.get('duration_ms',0),2),flush=True);return row

def main():
 p=argparse.ArgumentParser(description=__doc__);p.add_argument('--dir',type=Path,required=True);p.add_argument('action',choices=['init','freeze','pilot','timing','differential','profiles','gate','selftest','resume','guard-confirmation']);p.add_argument('--variant',choices=['A','B']);x=p.parse_args();out=x.dir.resolve();out.mkdir(parents=True,exist_ok=True)
 if x.action=='selftest':
  row={'phase':'timing','pair_id':'p','variant':'A','input_hash':'h','seed':1,'case':'c','algorithm':'a','limits':{},'go_version':'g','flags':[],'harness_hash':'hh','runner_hash':'rh','image':'immutable-image','head':HEAD,'status':'COMPLETED','full_deterministic':'result','duration_ms':1,'cpu_ms':1,'total_alloc_bytes':1,'rss_peak_kib':1};b=dict(row,variant='B');paired_gate([row,b],['p'])
  for bad in [[row],[row,b,b],[row,dict(b,seed=2)],[row,dict(b,full_deterministic='corrupt')],[row,dict(b,status='TIMEOUT')]]:
   try:paired_gate(bad,['p'])
   except RuntimeError:continue
   raise RuntimeError('negative paired gate accepted corrupt input')
  print('Paired negative/self tests PASS');return
 if x.action=='init':
  require(not (out/'experiment.json').exists(),'do not reuse an experiment directory')
  require(shell(['git','rev-parse','HEAD'],cwd=ROOT).stdout.strip()==HEAD,'unexpected HEAD')
  image=json.loads(shell(['docker','image','inspect','alpine:3.22']).stdout)[0]['Id']
  meta={'id':uuid.uuid4().hex,'head':HEAD,'started':time.time(),'budget_s':5400,'image':image,'go_version':shell(['go','version']).stdout.strip(),'flags':['-trimpath','CGO_ENABLED=0'],'limits':{'cpu':2,'memory':1073741824,'swap':0,'gomaxprocs':2,'gomemlimit':'768MiB','gogc':100},'targets':TARGET,'guards':GUARDS,'criterion':{'wall_median_max_ratio':.90,'direction_wins':5,'minimum_pairs':6,'alternative_alloc_ratio':.90,'alternative_cpu_ratio':.95,'alternative_wall_max_ratio':1.0,'rss_max_ratio':1.05,'stable_guard_regression':1.05},'selection':'6 target combinations; mixed/constrained and remaining geometries differential only, not underpowered timing claims'}
  (out/'experiment.json').write_text(json.dumps(meta,indent=2));return
 meta=json.loads((out/'experiment.json').read_text())
 if x.action=='resume':
  require(not (out/'resume-window.json').exists(),'do not overwrite continuation window')
  (out/'resume-window.json').write_text(json.dumps({'started':time.time(),'budget_s':5400,'reason':'explicit user continuation 2026-12-02; existing timing preserved'}));return
 window=json.loads((out/'resume-window.json').read_text()) if (out/'resume-window.json').exists() else meta
 require(time.time()-window['started']<window['budget_s'] or x.action in ['gate','freeze'],'bounded experiment budget exhausted')
 if x.action=='freeze':
  require(x.variant is not None,'choose variant');dest=out/('source-'+x.variant);require(not dest.exists(),'source snapshot already frozen')
  if x.variant=='A':
   changed=shell(['git','diff','--name-only'],cwd=ROOT).stdout.splitlines();require(all(f.endswith('_test.go') or f.startswith('scripts/') for f in changed),'A must have no production patch')
  with tarfile.open(out/'head.tar') as tf:tf.extractall(dest,filter='data')
  for f in ROOT.rglob('*.go'):
   if '.git' not in f.parts and 'node_modules' not in f.parts:
    rel=f.relative_to(ROOT);target=dest/rel;target.parent.mkdir(parents=True,exist_ok=True);shutil.copyfile(f,target)
  env=os.environ.copy();env.update(CGO_ENABLED='0',GOTOOLCHAIN='local');binary=out/(x.variant+'.test')
  r=shell(['go','test','-trimpath','-c','-o',str(binary),'./internal/nesting'],cwd=dest/'backend',env=env);require(r.returncode==0,r.stdout+r.stderr)
  proof={'variant':x.variant,'source_hash':tree_hash(dest/'backend'),'binary_sha':sha(binary),'harness_hash':sha(dest/'backend/internal/nesting/performance_baseline_test.go'),'go_version':meta['go_version'],'flags':meta['flags']};(out/(x.variant+'.json')).write_text(json.dumps(proof,indent=2));print('Frozen',x.variant,proof['binary_sha']);return
 def run(case,algorithm,seed,variant,phase,pair):
  return run_native(out,meta,case,algorithm,seed,variant,phase,pair)
 if x.action=='gate':
  rows=[json.loads(l) for l in (out/'runs.jsonl').read_text().splitlines()];plan=json.loads((out/'pairs.json').read_text());result=paired_gate(rows,[p['pair_id'] for p in plan]);(out/'paired-results.json').write_text(json.dumps(result,indent=2));print('Full deterministic paired gate PASS',len(result));return
 if x.action=='pilot':
  for c,a in [('simple_control',a) for a in ['baseline','nfp_greedy','genetic','simulated_annealing','hybrid']]:run(c,a,SEEDS[0],x.variant or 'A','pilot',None)
 elif x.action=='profiles':
  for c in ['simple_control','concave10']:run(c,'genetic',SEEDS[0],x.variant or 'A','profile',None)
 elif x.action=='timing':
  plan=[]
  for i,seed in enumerate(SEEDS):
   for case,alg in TARGET+GUARDS:plan.append({'pair_id':f'{case}-{alg}-{i}','case':case,'algorithm':alg,'seed':seed,'order':['A','B'] if i%2==0 else ['B','A']})
  require(not (out/'pairs.json').exists(),'do not overwrite plan');(out/'pairs.json').write_text(json.dumps(plan,indent=2))
  for job in plan:
   pair=[]
   for variant in job['order']:pair.append(run(job['case'],job['algorithm'],job['seed'],variant,'timing',job['pair_id']))
   require(pair[0]['status']==pair[1]['status'] and pair[0].get('full_deterministic')==pair[1].get('full_deterministic'),'STOP: deterministic result/outcome differs; preserve evidence')
 elif x.action=='guard-confirmation':
  require(not (out/'guard-confirmation-plan.json').exists(),'do not repeat confirmation until desired outcome')
  plan={'reason':'initial radial12 Baseline wall ratio 1.095, CPU ratio .980; bounded confirmation of noisy millisecond guard','pairs':6,'seeds':SEEDS,'rule':'single confirmation only; sustained >5% regression in 5/6 pairs rejects patch; preserve both series'}
  (out/'guard-confirmation-plan.json').write_text(json.dumps(plan,indent=2))
  for i,seed in enumerate(SEEDS):
   pair=[run('radial12','baseline',seed,v,'guard-confirmation','guard-confirmation-'+str(i)) for v in (['A','B'] if i%2==0 else ['B','A'])]
   require(pair[0]['status']==pair[1]['status']=='COMPLETED' and pair[0]['full_deterministic']==pair[1]['full_deterministic'],'STOP: confirmation changed full result')
 elif x.action=='differential':
  cases=['mixed_polygons','constrained_space','holes10','occupied2_24','zero','full','touch_shifted','angles36']
  for case in cases:
   for alg in ['baseline','nfp_greedy','genetic','simulated_annealing','hybrid']:
    pair=[run(case,alg,SEEDS[0],v,'differential',case+'-'+alg) for v in ['A','B']]
    require(pair[0]['status']==pair[1]['status'] and pair[0].get('full_deterministic')==pair[1].get('full_deterministic'),'STOP: full differential mismatch')

if __name__=='__main__':main()
