#!/usr/bin/env python3
"""Extra single-Optimize heavy profiles, plus bounded pprof text/DOT extraction."""
import argparse
import json
import os
from pathlib import Path
import subprocess
import time


def main():
 p=argparse.ArgumentParser(description=__doc__);p.add_argument('artifacts',type=Path);p.add_argument('--extra',action='store_true');p.add_argument('--cpu-only-extra',action='store_true');p.add_argument('--zero-cpu',action='store_true');a=p.parse_args();out=a.artifacts.resolve();binary=out/'nesting-final.test';image=json.loads(subprocess.check_output(['docker','image','inspect','alpine:3.22']))[0]['Id']
 if a.extra or a.cpu_only_extra or a.zero_cpu:
  if a.cpu_only_extra or a.zero_cpu:binary=out/'nesting-cpu.test'
  for case,algorithm in ([('zero','genetic')] if a.zero_cpu else [('occupied100','baseline'),('occupied100','nfp_greedy'),('radial64','nfp_greedy')]):
   name='nesting-perf-66ad3d2-prof-'+case+'-'+algorithm;stem=('cpu-extra-' if a.cpu_only_extra or a.zero_cpu else 'extra-')+case+'-'+algorithm
   cmd=['docker','run','--rm','--pull=never','--name',name,'--label','nesting.perf=66ad3d2','--network=none','--cpus=2','--memory=1g','--memory-swap=1g','--read-only','--pids-limit=128','--tmpfs','/tmp:rw,noexec,nosuid,size=32m','--user',f'{os.getuid()}:{os.getgid()}','-v',str(binary)+':/bench:ro','-v',str(out)+':/artifacts','-e','NESTING_BASELINE=1','-e','GOMAXPROCS=2','-e','GOMEMLIMIT=768MiB','-e','GOGC=100','-e','BASELINE_CASE='+case,'-e','BASELINE_ALGORITHM='+algorithm,'-e','BASELINE_SEED=20261201','-e','BASELINE_LIMIT=40',image,'/bench','-test.run=^TestPerformanceBaselineRun$','-test.v','-test.timeout=55s','-test.cpuprofile=/artifacts/profiles/'+stem+'.cpu.pprof','-test.memprofile=/artifacts/profiles/'+stem+'.heap.pprof','-test.memprofilerate='+('524288' if a.cpu_only_extra or a.zero_cpu else '4096')]
   begin=time.monotonic()
   try:r=subprocess.run(cmd,capture_output=True,text=True,timeout=65)
   except subprocess.TimeoutExpired:
    info=json.loads(subprocess.check_output(['docker','inspect',name]))[0];assert info['Config']['Labels']['nesting.perf']=='66ad3d2';subprocess.run(['docker','rm','-f',name],capture_output=True,check=True);raise
   (out/'raw'/(stem+'.log')).write_text(r.stdout+r.stderr)
   with (out/'commands.jsonl').open('a') as f:f.write(json.dumps({'argv':cmd,'exit':r.returncode,'elapsed_s':time.monotonic()-begin})+'\n')
   assert r.returncode==0,stem
   row=json.loads(next(x.split('BASELINE_RUN ',1)[1] for x in r.stdout.splitlines() if 'BASELINE_RUN ' in x));corpus=row.pop('corpus',None)
   row.update(phase='cpu-extra' if a.cpu_only_extra or a.zero_cpu else 'profile-extra',instrumented_profile=True,profile='cpu2_mem1g_go126_cold',seed=20261201)
   with (out/'native_runs.jsonl').open('a') as f:f.write(json.dumps(row)+'\n')
   if corpus:
    with (out/'native_corpus.jsonl').open('a') as f:f.write(json.dumps(corpus)+'\n')
   print(stem,row['status'],flush=True)
 for profile in sorted((out/'profiles').glob('*.pprof')):
  binary=out/('nesting-cpu.test' if 'cpu-profile' in profile.name or profile.name.startswith('cpu-extra-') else 'nesting-final.test')
  samples=['cpu'] if '.cpu.' in profile.name else ['alloc_space','alloc_objects','inuse_space','inuse_objects']
  for sample in samples:
   for cumulative in [False,True]:
    cmd=['go','tool','pprof','-top','-nodecount=20','-sample_index='+sample]+(['-cum'] if cumulative else [])+[str(binary),str(profile)]
    r=subprocess.run(cmd,capture_output=True,text=True,timeout=30);assert r.returncode==0,r.stderr
    (profile.parent/(profile.name+'.'+sample+('.cum' if cumulative else '.flat')+'.txt')).write_text(r.stdout+r.stderr)
   if sample=='cpu':
    cmd=['go','tool','pprof','-top','-cum','-nodecount=20','-focus=Optimizer\\)\\.Optimize',str(binary),str(profile)]
    focused=subprocess.run(cmd,capture_output=True,text=True,timeout=30)
    assert focused.returncode==0,focused.stderr
    (profile.parent/(profile.name+'.optimize-focus.cum.txt')).write_text(focused.stdout+focused.stderr)
   if sample=='cpu':
    r=subprocess.run(['go','tool','pprof','-dot','-nodecount=40',str(binary),str(profile)],capture_output=True,text=True,timeout=30);assert r.returncode==0
    (profile.parent/(profile.name+'.dot')).write_text(r.stdout)
  print('pprof extraction',profile.name,'PASS',flush=True)


if __name__=='__main__':main()
