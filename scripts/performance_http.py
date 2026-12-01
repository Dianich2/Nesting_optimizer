#!/usr/bin/env python3
"""Bounded real production HTTP diagnostics, only the explicitly owned perf stack.

JWTs stay in memory. PostgreSQL identity/labels/port guards precede fixture writes.
No retired preview API. Each HTTP sample includes connection setup and JSON decode.
"""
import argparse
from concurrent.futures import ThreadPoolExecutor
import csv
import json
from pathlib import Path
import subprocess
import threading
import time
import urllib.error
import urllib.request
import uuid

ALGORITHMS=['baseline','nfp_greedy','genetic','simulated_annealing','hybrid']
CID='nesting-perf-66ad3d2-postgres-1'


def main():
 p=argparse.ArgumentParser(description=__doc__);p.add_argument('--artifacts',type=Path,required=True);p.add_argument('--soak-seconds',type=int,default=300);p.add_argument('--resume-system',action='store_true');a=p.parse_args();out=a.artifacts.resolve();lock=threading.Lock();rows=[];phases=[]
 assert 0<=a.soak_seconds<=600
 info=json.loads(subprocess.check_output(['docker','inspect',CID]))[0]
 assert info['Config']['Labels']['com.docker.compose.project']=='nesting-perf-66ad3d2'
 assert info['NetworkSettings']['Ports']['5432/tcp']==[{'HostIp':'127.0.0.1','HostPort':'15440'}]

 for service,internal,external in [('api','8082/tcp','18082'),('frontend','8080/tcp','18080')]:
  owned=json.loads(subprocess.check_output(['docker','inspect','nesting-perf-66ad3d2-'+service+'-1']))[0]
  assert owned['Config']['Labels']['com.docker.compose.project']=='nesting-perf-66ad3d2'
  assert owned['NetworkSettings']['Ports'][internal]==[{'HostIp':'127.0.0.1','HostPort':external}]
 def sql(query):
  x=subprocess.run(['docker','exec','-i',CID,'psql','-X','-v','ON_ERROR_STOP=1','-U','nesting_lab','-d','nesting_test','-Atq'],input=query,text=True,capture_output=True,timeout=30)
  if x.returncode:raise RuntimeError('own test SQL failed; query type needs inspection')
  return x.stdout.strip()
 assert sql('SELECT current_database(),current_user,current_schema(),postgis_version()').startswith('nesting_test|nesting_lab|public|')

 def call(method,path,body=None,key=None,token=None,target='direct',workload='setup'):
  assert target in ['direct','proxy']
  base='http://127.0.0.1:18082/api/v1' if target=='direct' else 'http://localhost:18080/api/v1'
  headers={'Content-Type':'application/json'}
  if token:headers['Authorization']='Bearer '+token
  if key:headers['Idempotency-Key']=key
  request=urllib.request.Request(base+path,data=None if body is None else json.dumps(body).encode(),headers=headers,method=method)
  start=time.monotonic();error=None;data={};status=None
  try:
   with urllib.request.urlopen(request,timeout=130) as response:
    status=response.status;raw=response.read();data=json.loads(raw) if raw else {}
  except urllib.error.HTTPError as e:
   status=e.code;raw=e.read();data=json.loads(raw) if raw else {}
  except (OSError,ValueError) as e:error=type(e).__name__
  elapsed=(time.monotonic()-start)*1000
  kind='POST native' if method=='POST' and path.endswith('/nesting') and not (workload in ['replay','read-heavy','soak-replay','idempotency-replay','same-uuid'] or workload.startswith('read-c')) else method+' '+('history' if '/history' in path else 'status' if '/operations/' in path else 'placements' if '/placements' in path else 'replay' if method=='POST' and path.endswith('/nesting') else 'setup')
  if workload=='same-uuid':kind='POST duplicate'
  row={'attempt':2 if a.resume_system else 1,'workload':workload,'type':kind,'target':target,'method':method,'status':status,'latency_ms':elapsed,'code':data.get('error',{}).get('code') if isinstance(data,dict) else None,'network_error':error,'algorithm':body.get('algorithm') if isinstance(body,dict) else None,'started_unix':time.time()-elapsed/1000,'quantity':sum(x['quantity'] for x in body.get('patterns',[])) if isinstance(body,dict) and 'patterns' in body else None,'keep_existing':body.get('keep_existing') if isinstance(body,dict) else None,'rotations_count':len(body.get('allowed_rotations',[])) if isinstance(body,dict) else None}
  with lock:
   rows.append(row)
   with (out/'http_requests.jsonl').open('a') as f:f.write(json.dumps(row)+'\n')
  return status,data

 def check(result,expected=200):
  if result[0]!=expected:raise AssertionError(f'HTTP expected {expected}, got {result[0]} code={result[1].get("error",{}).get("code")}')
  return result[1]

 suffix=uuid.uuid4().hex[:8];password='Synthetic-perf-password-2026!';tokens=[];owners=[]
 if a.resume_system:
  recorded=json.loads((out/'http_cases.jsonl').read_text().splitlines()[0]);sid=int(recorded['surface_id'])
  project=int(sql(f'SELECT project_id FROM project_surfaces WHERE id={sid}'))
  primary=int(sql(f'SELECT user_id FROM projects WHERE id={project}'))
  users=json.loads(sql("SELECT json_agg(x ORDER BY id) FROM (SELECT id,login FROM users)x"))
  assert len(users)==2 and users[0]['id']==primary and all(x['login'].startswith('perf_') for x in users)
  for user in users:
   auth=check(call('POST','/auth/login',{'identifier':user['login'],'password':password}));tokens.append(auth['access_token']);owners.append(user['id'])
  token=tokens[0]
  pattern=int(sql(f"SELECT id FROM project_patterns WHERE project_id={project} AND name='rect'"))
  concave=int(sql(f"SELECT id FROM project_patterns WHERE project_id={project} AND name='concave'"))
  # Remove only the valid manual fixture left by the failed pilot URL assertion.
  manual_ids=json.loads(sql(f"SELECT coalesce(json_agg(p.id),'[]') FROM placements p WHERE p.project_surface_id IN (SELECT s.id FROM project_surfaces s WHERE s.project_id={project} AND NOT EXISTS(SELECT 1 FROM nesting_runs r WHERE r.project_surface_id=s.id))"))
  assert len(manual_ids)<=1
  for placement in manual_ids:check(call('DELETE',f'/projects/{project}/placements/{placement}',token=token,workload='pilot-manual-cleanup'),204)
 else:
  for n in range(2):
   login=f'perf_{suffix}_{n}'
   user=check(call('POST','/users',{'login':login,'email':login+'@example.invalid','password':password,'first_name':'Perf','last_name':'Synthetic'}),201);owners.append(user['id'])
   auth=check(call('POST','/auth/login',{'identifier':login,'password':password}));tokens.append(auth['access_token'])
  token=tokens[0]
  project=check(call('POST','/projects',{'name':'Perf '+suffix},token=token),201)['id']
  # Fixtures are direct SQL in the already identity-gated disposable database.
  pattern=int(sql(f"INSERT INTO project_patterns(project_id,name,geometry) VALUES({project},'rect',ST_MakeEnvelope(0,0,10,10)) RETURNING id;"))
  concave=int(sql(f"INSERT INTO project_patterns(project_id,name,geometry) VALUES({project},'concave',ST_GeomFromText('POLYGON((0 0,10 0,10 4,4 4,4 10,0 10,0 0))')) RETURNING id;"))
 def surface(complexity=False,occupied=False,zero=False):
  wkt='POLYGON((0 0,100 0,100 100,0 100,0 0))'
  if complexity:wkt='POLYGON((0 0,100 0,100 100,0 100,0 0),(40 40,40 60,60 60,60 40,40 40))'
  if zero:wkt='POLYGON((0 0,5 0,5 5,0 5,0 0))'
  sid=int(sql(f"INSERT INTO project_surfaces(project_id,name,geometry) VALUES({project},'perf',ST_GeomFromText('{wkt}')) RETURNING id;"))
  if occupied:sql(f'INSERT INTO placements(project_surface_id,project_pattern_id,x,y,rotation) VALUES({sid},{pattern},85,85,0);')
  return sid

 def path(s):return f'/projects/{project}/surfaces/{s}'
 def body(algorithm='baseline',complexity=False,keep=False,quantity=None):return {'algorithm':algorithm,'patterns':[{'project_pattern_id':concave if complexity else pattern,'quantity':quantity or (4 if complexity else 2)}],'allowed_rotations':[0,90,180,270] if complexity else [0,90],'keep_existing':keep}

 cases=[]
 for algorithm in ALGORITHMS:
  for complexity in [False,True]:
   for occupied in [False,True]:
    for keep in [False,True]:cases.append((algorithm,complexity,occupied,keep,False))
  cases.append((algorithm,False,False,False,True))
 # Matched direct/proxy inputs; production RNG deliberately unchanged and unseeded.
 for target in ['direct','proxy']:
  selected=[] if a.resume_system else cases if target=='direct' else [(a,c,False,False,False) for a in ALGORITHMS for c in [False,True]]
  for algorithm,complexity,occupied,keep,zero in selected:
   sid=surface(complexity,occupied,zero);key=str(uuid.uuid4());b=body(algorithm,complexity,keep)
   result=check(call('POST',path(sid)+'/nesting',b,key,token,target,f'single-{algorithm}-complex{complexity}-occupied{occupied}-keep{keep}-zero{zero}'))
   metrics=result['metrics'];unplaced=sum(x['quantity'] for x in result['unplaced'])
   assert metrics['requested_count']==metrics['placed_count']+unplaced
   if zero:assert metrics['placed_count']==0
   saved=int(sql(f'SELECT count(*) FROM placements WHERE project_surface_id={sid}'));assert saved==metrics['placed_count']+(1 if occupied and keep else 0)
   before=sql(f'SELECT count(*) FROM nesting_runs WHERE project_surface_id={sid}')
   replay=check(call('POST',path(sid)+'/nesting',b,key,token,target,'idempotency-replay'));assert result==replay
   assert sql(f'SELECT count(*) FROM nesting_runs WHERE project_surface_id={sid}')==before
   check(call('GET',path(sid)+'/nesting/operations/'+key,token=token,target=target,workload='single-status'))
   check(call('GET',path(sid)+'/nesting/history',token=token,target=target,workload='single-history'))
   # Independent PostGIS oracle reconstructs persisted transforms, not bbox tests.
   bad=int(sql(f"WITH g AS (SELECT p.id,ST_Translate(ST_Rotate(ST_Translate(pp.geometry,-ST_X(ST_Centroid(ST_Envelope(pp.geometry))),-ST_Y(ST_Centroid(ST_Envelope(pp.geometry)))),radians(p.rotation)),p.x,p.y) geom,s.geometry sheet FROM placements p JOIN project_patterns pp ON pp.id=p.project_pattern_id JOIN project_surfaces s ON s.id=p.project_surface_id WHERE s.id={sid}) SELECT (SELECT count(*) FROM g WHERE NOT ST_IsValid(geom) OR NOT ST_CoveredBy(geom,sheet))+(SELECT count(*) FROM g a JOIN g b ON a.id<b.id WHERE ST_Relate(a.geom,b.geom,'2********'));"))
   assert bad==0,'independent SQL oracle rejected placement'
   with (out/'http_cases.jsonl').open('a') as f:f.write(json.dumps({'target':target,'algorithm':algorithm,'complexity':complexity,'occupied':occupied,'keep':keep,'zero':zero,'metrics':metrics,'sql_valid':True,'surface_id':sid})+'\n')
   print('single',target,algorithm,complexity,occupied,keep,zero,'PASS',flush=True)

 # Manual placement, ownership, cancellation while a real native optimizer works.
 sid=surface();manual=check(call('POST',path(sid)+'/placements',{'project_pattern_id':pattern,'x':50,'y':50,'rotation':0},token=token,workload='manual'),201)
 check(call('DELETE',f'/projects/{project}/placements/'+str(manual['id']),token=token,workload='manual'),204)
 check(call('GET',path(sid)+'/nesting/history',token=tokens[1],workload='ownership'),404)
 key=str(uuid.uuid4());b=body('genetic',quantity=20)
 with ThreadPoolExecutor(max_workers=2) as pool:
  task=pool.submit(call,'POST',path(sid)+'/nesting',b,key,token,'direct','cancel-native')
  for _ in range(100):
   state=check(call('GET',path(sid)+'/nesting/operations/'+key,token=token,workload='cancel-status'))
   if state['status']=='running':break
   time.sleep(.02)
  check(call('GET',path(sid)+'/nesting/history',token=token,workload='busy-history'))
  check(call('DELETE',path(sid)+'/nesting/operations/'+key,token=token,workload='cancel'),204)
  code,_=task.result(timeout=130);assert code==409
 assert sql(f'SELECT count(*) FROM placements WHERE project_surface_id={sid}')=='0'

 for clients in [1,2,4,8]:
  fixtures=[surface() for _ in range(clients*2)];start=time.monotonic()
  with ThreadPoolExecutor(max_workers=clients) as pool:
   futures=[pool.submit(call,'POST',path(s)+'/nesting',body('simulated_annealing',quantity=6),str(uuid.uuid4()),token,'direct',f'native-c{clients}') for s in fixtures]
   results=[f.result(timeout=135) for f in futures]
  assert all(r[0] in [200,503] for r in results)
  phases.append({'workload':f'native-c{clients}','clients':clients,'offered':len(fixtures),'elapsed_s':time.monotonic()-start,'accepted':sum(r[0]==200 for r in results),'rejected':sum(r[0]==503 for r in results)})

 # Independent owners use separate real JWT sessions and project snapshots.
 other_project=check(call('POST','/projects',{'name':'Perf other '+suffix},token=tokens[1]),201)['id']
 other_pattern=int(sql(f"INSERT INTO project_patterns(project_id,name,geometry) VALUES({other_project},'other',ST_MakeEnvelope(0,0,10,10)) RETURNING id;"))
 other_surface=int(sql(f"INSERT INTO project_surfaces(project_id,name,geometry) VALUES({other_project},'other',ST_MakeEnvelope(0,0,100,100)) RETURNING id;"))
 own_surface=surface();other_body=body('simulated_annealing',quantity=6);other_body['patterns'][0]['project_pattern_id']=other_pattern
 with ThreadPoolExecutor(max_workers=2) as pool:
  first=pool.submit(call,'POST',path(own_surface)+'/nesting',body('simulated_annealing',quantity=6),str(uuid.uuid4()),token,'direct','independent-owners')
  second=pool.submit(call,'POST',f'/projects/{other_project}/surfaces/{other_surface}/nesting',other_body,str(uuid.uuid4()),tokens[1],'direct','independent-owners')
  check(first.result(timeout=135));check(second.result(timeout=135))
 # Same UUID on one surface: all replies identical, exactly one durable history.
 sid=surface();key=str(uuid.uuid4());b=body('simulated_annealing',quantity=6)
 with ThreadPoolExecutor(max_workers=4) as pool:
  results=list(pool.map(lambda _:call('POST',path(sid)+'/nesting',b,key,token,'direct','same-uuid'),range(4)))
 assert all(r==results[0] and r[0]==200 for r in results)
 assert sql(f'SELECT count(*) FROM nesting_runs WHERE project_surface_id={sid}')=='1'
 # Independent UUIDs race on one snapshot: stale writes must be rejected.
 sid=surface()
 with ThreadPoolExecutor(max_workers=2) as pool:
  results=list(pool.map(lambda _:call('POST',path(sid)+'/nesting',b,str(uuid.uuid4()),token,'direct','same-surface'),range(2)))
 assert sorted(r[0] for r in results)==[200,409]

 sid=surface();key=str(uuid.uuid4());b=body();check(call('POST',path(sid)+'/nesting',b,key,token))
 def read_job(i,workload):
  choice=i%3
  if choice==0:return call('POST',path(sid)+'/nesting',b,key,token,'direct',workload)
  return call('GET',path(sid)+('/nesting/history' if choice==1 else '/nesting/operations/'+key),token=token,workload=workload)
 for clients in [16,32,64]:
  start=time.monotonic()
  with ThreadPoolExecutor(max_workers=clients) as pool:results=list(pool.map(lambda i:read_job(i,f'read-c{clients}'),range(600)))
  assert all(r[0]==200 for r in results)
  phases.append({'workload':f'read-c{clients}','clients':clients,'offered':600,'elapsed_s':time.monotonic()-start,'accepted':600,'rejected':0})

 # Five-minute closed-loop steady state, 4 clients, 150ms think time.
 if a.soak_seconds:
  fixtures=[surface() for _ in range(4)];began=time.monotonic();end=began+a.soak_seconds;stop=threading.Event()
  def resource():
   while not stop.is_set():
    stats=subprocess.run(['docker','stats','--no-stream','--format','{{json .}}','nesting-perf-66ad3d2-api-1',CID],capture_output=True,text=True,timeout=10).stdout
    activity=sql("SELECT json_build_object('active',(SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND state='active'),'locks_waiting',(SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock'),'wal_bytes',(SELECT wal_bytes FROM pg_stat_wal),'running',(SELECT count(*) FROM nesting_operations WHERE state='running'));")
    with (out/'resources.jsonl').open('a') as f:f.write(json.dumps({'time':time.time(),'docker_stats':[json.loads(x) for x in stats.splitlines() if x], 'sql':json.loads(activity)})+'\n')
    stop.wait(10)
  monitor=threading.Thread(target=resource);monitor.start()
  def client(n):
   i=0
   while time.monotonic()<end:
    if i%5==0:check(call('POST',path(fixtures[n])+'/nesting',b,str(uuid.uuid4()),token,'direct','soak-native'))
    elif i%5==4:check(call('GET',path(fixtures[n])+'/placements',token=token,workload='soak-placements'))
    else:check(read_job(i,'soak-replay' if i%3==0 else 'soak-read'))
    i+=1;time.sleep(.15)
   return i
  try:
   with ThreadPoolExecutor(max_workers=4) as pool:counts=list(pool.map(client,range(4)))
  finally:stop.set();monitor.join()
  phases.append({'workload':'soak','clients':4,'think_time_s':.15,'offered':sum(counts),'elapsed_s':time.monotonic()-began,'accepted':sum(counts),'rejected':0})

 # Reconcile both links, state, failures and absence of partial active operations.
 invariant=sql("SELECT (SELECT count(*) FROM nesting_operations WHERE state='running')+(SELECT count(*) FROM nesting_operations o FULL JOIN nesting_runs r USING(project_surface_id,operation_key) WHERE o.operation_key IS NULL OR r.operation_key IS NULL OR (o.state='completed')<>(r.status='completed') OR (o.state='running')<>(r.status='running'));")
 assert invariant=='0','terminal/link invariant'
 bad_geometry=sql("WITH g AS (SELECT p.id,p.project_surface_id,ST_Translate(ST_Rotate(ST_Translate(pp.geometry,-ST_X(ST_Centroid(ST_Envelope(pp.geometry))),-ST_Y(ST_Centroid(ST_Envelope(pp.geometry)))),radians(p.rotation)),p.x,p.y) geom,s.geometry sheet FROM placements p JOIN project_patterns pp ON pp.id=p.project_pattern_id JOIN project_surfaces s ON s.id=p.project_surface_id) SELECT (SELECT count(*) FROM g WHERE NOT ST_IsValid(geom) OR NOT ST_CoveredBy(geom,sheet))+(SELECT count(*) FROM g a JOIN g b ON a.project_surface_id=b.project_surface_id AND a.id<b.id WHERE ST_Relate(a.geom,b.geom,'2********'));")
 assert bad_geometry=='0','post-load SQL geometry invariant'
 invalid_history=sql("SELECT count(*) FROM nesting_runs r JOIN nesting_operations o USING(project_surface_id,operation_key) WHERE (r.status<>'completed' AND (r.placed_count IS NOT NULL OR r.duration_ms IS NOT NULL OR r.utilization IS NOT NULL)) OR (o.state='failed' AND r.status<>CASE o.response#>>'{Failure,Code}' WHEN 'nesting_timeout' THEN 'timeout' WHEN 'nesting_cancelled' THEN 'cancelled' ELSE 'failed' END) OR (o.state='completed' AND r.placed_count IS DISTINCT FROM (o.response#>>'{Result,Metrics,PlacedCount}')::int);")
 assert invalid_history=='0','post-load history metric/state invariant'
 summary=sql("SELECT json_build_object('operations',(SELECT count(*) FROM nesting_operations),'history',(SELECT count(*) FROM nesting_runs),'placements',(SELECT count(*) FROM placements),'states',(SELECT json_agg(x) FROM (SELECT state,count(*) FROM nesting_operations GROUP BY state)x));")
 (out/'http_invariants.json').write_text(summary)
 with (out/'load_phases.json').open('w') as f:json.dump(phases,f,indent=2)
 with (out/'http_requests.csv').open('w',newline='') as f:
  w=csv.DictWriter(f,fieldnames=rows[0]);w.writeheader();w.writerows(rows)
 print('Production direct/proxy, native/load/soak invariants PASS',len(rows),'HTTP requests',flush=True)


if __name__=='__main__':main()
