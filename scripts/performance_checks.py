#!/usr/bin/env python3
"""Bounded regression/infrastructure checks against the owned perf PostgreSQL."""
import argparse
import json
import os
from pathlib import Path
import signal
import subprocess
import time


def main():
 p=argparse.ArgumentParser(description=__doc__);p.add_argument('--artifacts',type=Path,required=True);p.add_argument('action',choices=['regression','race','stage18','operational','maintenance','maintenance-http','oracle','static','http','http-resume']);a=p.parse_args();out=a.artifacts.resolve();root=Path(__file__).resolve().parents[1]
 info=json.loads(subprocess.check_output(['docker','inspect','nesting-perf-66ad3d2-postgres-1']))[0]
 assert info['Config']['Labels']['com.docker.compose.project']=='nesting-perf-66ad3d2'
 assert info['NetworkSettings']['Ports']['5432/tcp']==[{'HostIp':'127.0.0.1','HostPort':'15440'}]
 env={k:v for k,v in os.environ.items() if not k.startswith(('NESTING_','DB_','PG','BASELINE_'))}
 from urllib.parse import urlsplit,parse_qs
 target=urlsplit((out/'test-dsn').read_text())
 assert target.scheme=='postgres' and target.hostname=='127.0.0.1' and target.port==15440 and target.path=='/nesting_test' and target.username=='nesting_lab'
 assert parse_qs(target.query)=={'sslmode':['disable']}
 env.update(NESTING_TEST_DSN=(out/'test-dsn').read_text(),NESTING_EXPECTED_TEST_USER='nesting_lab',GOMAXPROCS='2',GOMEMLIMIT='768MiB',GOGC='100')
 commands={
 'regression':(['go','test','-json','-count=1','-timeout=8m','./...'],650),
 'race':(['go','test','-json','-race','-count=1','-timeout=5m','-run','^Test(NativeDeadline|Maintenance|PerformanceBaseline(Run|Manifest|Maintenance)|ProjectResources|GeometryInvariantCore|ValidateProblem|Stage20SchemaGuard)','./internal/nesting','./internal/integration'],400),
 'stage18':([str(out/'integration.test'),'-test.run=^TestStage18MixedLoad$','-test.v','-test.timeout=90s'],110),
 'operational':([str(out/'integration.test'),'-test.run=^TestOperationalGrowth$','-test.v','-test.timeout=270s'],290),
 'maintenance-http':([str(out/'integration.test'),'-test.run=^TestPerformanceBaselineMaintenanceHTTP$','-test.v','-test.timeout=240s'],260),
 'maintenance':([str(out/'integration.test'),'-test.run=^TestPerformanceBaselineMaintenance$','-test.v','-test.timeout=120s'],140),
 'oracle':([str(out/'integration.test'),'-test.run=^TestPerformanceBaselineOracle$','-test.v','-test.timeout=210s'],230),
 'static':(['bash','-c','go build ./... && go vet ./... && golangci-lint run ./...'],300),
 'http':(['python3',str(root/'scripts/performance_http.py'),'--artifacts',str(out),'--soak-seconds','300'],1200),
 }
 commands['http-resume']=(commands['http'][0]+['--resume-system'],1200)
 if a.action=='stage18':env.update(NESTING_STAGE18='1',NESTING_STAGE18_SMOKE='1')
 if a.action=='race':env.update(NESTING_BASELINE='1',BASELINE_CASE='simple_control',BASELINE_ALGORITHM='nfp_greedy',BASELINE_SEED='20261201',BASELINE_LIMIT='5')
 if a.action=='operational':env['NESTING_OPERATIONAL_EXPERIMENT']='1'
 if a.action in ['maintenance','maintenance-http','oracle']:env['NESTING_BASELINE']='1'
 if a.action=='oracle':env['NESTING_BASELINE_CORPUS']=str(out/'native_corpus.jsonl')
 cmd,budget=commands[a.action]
 container_name=None
 if a.action in ['stage18','operational','maintenance','maintenance-http','oracle']:
  from urllib.parse import urlsplit,urlunsplit
  u=urlsplit(env['NESTING_TEST_DSN']);env['NESTING_TEST_DSN']=urlunsplit((u.scheme,u.netloc.rsplit('@',1)[0]+'@postgres:5432',u.path,u.query,u.fragment))
  if a.action=='oracle':env['NESTING_BASELINE_CORPUS']='/artifacts/native_corpus.jsonl'
  container_name='nesting-perf-66ad3d2-check-'+a.action+'-'+str(os.getpid())
  image=json.loads(subprocess.check_output(['docker','image','inspect','alpine:3.22']))[0]['Id']
  launch=['docker','run','--rm','--pull=never','--name',container_name,'--label','nesting.perf=66ad3d2','--network','nesting-perf-66ad3d2_local','--cpus=2','--memory=1g','--memory-swap=1g','--pids-limit=256','--read-only','--tmpfs','/tmp:rw,noexec,nosuid,size=64m','--user',f'{os.getuid()}:{os.getgid()}','-w','/lab/internal/integration','-v',str(out/'integration.test')+':/bench:ro','-v',str(root/'backend/migrations')+':/lab/migrations:ro','-v',str(out)+':/artifacts:ro']
  for key in ['NESTING_TEST_DSN','NESTING_EXPECTED_TEST_USER','GOMAXPROCS','GOMEMLIMIT','GOGC','NESTING_STAGE18','NESTING_STAGE18_SMOKE','NESTING_OPERATIONAL_EXPERIMENT','NESTING_BASELINE','NESTING_BASELINE_CORPUS']:
   if key in env:launch+=['-e',key]
  cmd=launch+[image,'/bench']+cmd[1:]
 start=time.monotonic();status='INFRA_ERROR';code=None
 with (out/(a.action+'.log')).open('w') as log:
  proc=subprocess.Popen(cmd,cwd=root/'backend',env=env,stdout=log,stderr=subprocess.STDOUT,start_new_session=True)
  try:
   code=proc.wait(timeout=budget);status='PASS' if code==0 else 'FAIL'
  except subprocess.TimeoutExpired:
   status='TIMEOUT';os.killpg(proc.pid,signal.SIGTERM)
   if container_name:
    found=subprocess.run(['docker','inspect',container_name],capture_output=True,text=True)
    if found.returncode==0:
     assert json.loads(found.stdout)[0]['Config']['Labels']['nesting.perf']=='66ad3d2'
     subprocess.run(['docker','rm','-f',container_name],capture_output=True,check=True)
   try:proc.wait(timeout=5)
   except subprocess.TimeoutExpired:os.killpg(proc.pid,signal.SIGKILL);proc.wait()
 row={'experiment':a.action,'argv':cmd,'status':status,'exit':code,'elapsed_s':time.monotonic()-start,'watchdog_s':budget,'profile':('lab parent+children aggregate cpu2_mem1g_go126' if container_name else 'production API Compose cpu2_mem1g' if a.action.startswith('http') else 'validation host GOMAXPROCS=2 soft memory 768MiB; no cgroup quota')}
 with (out/'checks_manifest.jsonl').open('a') as f:f.write(json.dumps(row)+'\n')
 print(json.dumps(row),flush=True)
 if status!='PASS':raise SystemExit(1)


if __name__=='__main__':main()
