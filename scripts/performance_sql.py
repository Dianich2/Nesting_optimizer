#!/usr/bin/env python3
"""Read plans/stats only in the owned perf DB. EXPLAIN writes are rolled back."""
import argparse
import json
from pathlib import Path
import re
import subprocess
import time


def main():
 p=argparse.ArgumentParser(description=__doc__);p.add_argument('--artifacts',type=Path,required=True);p.add_argument('--warm',action='store_true');a=p.parse_args();out=a.artifacts.resolve();root=Path(__file__).resolve().parents[1]
 cid='nesting-perf-66ad3d2-postgres-1'
 info=json.loads(subprocess.check_output(['docker','inspect',cid]))[0]
 assert info['Config']['Labels']['com.docker.compose.project']=='nesting-perf-66ad3d2'
 assert info['NetworkSettings']['Ports']['5432/tcp']==[{'HostIp':'127.0.0.1','HostPort':'15440'}]

 def sql(q):
  p=subprocess.run(['docker','exec','-i',cid,'psql','-X','-v','ON_ERROR_STOP=1','-U','nesting_lab','-d','nesting_test','-Atq'],input=q,text=True,capture_output=True,timeout=60)
  if p.returncode:raise RuntimeError('own SQL diagnostic failed: '+p.stderr[:200])
  return p.stdout.strip()
 assert sql('SELECT current_database(),current_user,current_schema(),postgis_version()').startswith('nesting_test|nesting_lab|public|')
 project,user,surface,pattern=map(int,sql('SELECT p.id,p.user_id,s.id,pp.id FROM projects p JOIN project_surfaces s ON s.project_id=p.id JOIN project_patterns pp ON pp.project_id=p.id ORDER BY p.id,s.id,pp.id LIMIT 1').split('|'))
 key=sql(f'SELECT operation_key FROM nesting_operations WHERE project_surface_id={surface} LIMIT 1')
 qdir=root/'backend/internal/repository/postgres'
 def query(file,name):
  s=(qdir/file).read_text();return re.search(r'const '+name+r' = `([\s\S]*?)`',s)[1]
 def bind(q,params):
  return re.sub(r'\$(\d+)',lambda m:params[int(m[1])-1],q)
 common=[str(surface),str(project),str(user)]
 jobs={
 'surface_snapshot':bind(query('project_surface_queries.go','getProjectSurfaceByIDQuery'),common),
 'patterns_source':bind(query('project_pattern_queries.go','getProjectPatternsByIDsQuery'),[f"ARRAY[{pattern}]",str(project),str(user)]),
 'placements_collision':bind(query('placement_queries.go','listPlacementsForCollisionCheckQuery'),common),
 'uuid_lookup':f"SELECT request_hash,response FROM nesting_operations WHERE project_surface_id={surface} AND operation_key='{key}'::uuid",
 }
 source=(qdir/'nesting_run_repository.go').read_text();history=re.search(r'err := r.db.SelectContext\(ctx, &rows, `([\s\S]*?)`',source)[1]
 for offset in [0,1000]:jobs['history_offset'+str(offset)]=bind(history,[str(user),str(project),str(surface),'20',str(offset)])
 op=(qdir/'nesting_operation_repository.go').read_text()
 expiry=re.search(r'GetContext\(ctx, &count, `([\s\S]*?)`\+lock\+`([\s\S]*?)`',op)
 assert expiry
 for global_scope in [False,True]:jobs['expiry_global' if global_scope else 'expiry_scoped']=bind(expiry[1]+('FOR UPDATE SKIP LOCKED' if global_scope else 'FOR UPDATE')+expiry[2],[str(surface),'NULL::uuid',str(project),str(user),'100','true' if global_scope else 'false'])
 compact=re.search(r'func \(r \*NestingOperationRepository\) CompactBatch[\s\S]*?GetContext\(ctx, &count, `([\s\S]*?)`',op)[1]
 jobs['compaction']=bind(compact,['100','2592000'])
 jobs['placement_insert']=bind(query('placement_queries.go','createPlacementQuery'),[str(project),str(surface),str(pattern),'50','50','0',str(user)])
 growth_schema=None
 growth_log=out/'operational.log'
 if growth_log.exists():
  match=re.search(r'OPERATION_SCHEMA (test_\d+)',growth_log.read_text())
  if match:
   growth_schema=match[1]
   for offset in [0,1000,4980]:jobs['growth_history_offset'+str(offset)]=bind(history,['1','1','1','20',str(offset)])
 worker_schema=None
 maintenance_log=out/'maintenance.log'
 if maintenance_log.exists():
  for line in maintenance_log.read_text().splitlines():
   if 'MAINTENANCE_BASELINE ' in line:
    record=json.loads(line.split('MAINTENANCE_BASELINE ',1)[1])
    if not record['enabled']:worker_schema=record['schema']
  if worker_schema:
   assert re.fullmatch(r'test_\d+',worker_schema)
   jobs['worker_backlog_compaction']=bind(compact,['100','2592000'])
 plan_dir=out/('plans_warm' if a.warm else 'plans');plan_dir.mkdir(exist_ok=True);summary=[]
 for name,q in jobs.items():
  # Roll back all queries uniformly, including data-modifying CTEs and inserts.
  schema=growth_schema if name.startswith('growth_') else worker_schema if name=='worker_backlog_compaction' else 'public'
  prefix='SET LOCAL search_path='+schema+',public;\n'
  setup=''
  if name.startswith('expiry_'):
   # New expired UUIDs/history exist only inside this diagnostic transaction.
   setup=f"""WITH registered AS (INSERT INTO nesting_operations(project_surface_id,operation_key,request_hash,response,state,lease_token,lease_expires_at) SELECT {surface},gen_random_uuid(),decode(repeat('00',32),'hex'),'{{"Status":"running"}}'::jsonb,'running',gen_random_uuid(),clock_timestamp()-interval '1 hour' FROM generate_series(1,100) RETURNING project_surface_id,operation_key) INSERT INTO nesting_runs(project_surface_id,operation_key,algorithm,keep_existing,requested_count,parameters,status,started_at) SELECT project_surface_id,operation_key,'baseline',false,1,'{{}}'::jsonb,'running',clock_timestamp()-interval '1 hour' FROM registered;\n"""
  probe=('SAVEPOINT warmup;\n\\o /dev/null\n'+q+';\n\\o\nROLLBACK TO SAVEPOINT warmup;\n') if a.warm else ''
  raw=sql('BEGIN;\n'+prefix+'SET LOCAL statement_timeout=\'20s\';\n'+setup+probe+'EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) '+q+';\nROLLBACK;')
  plans=json.loads(raw);(plan_dir/(name+'.json')).write_text(json.dumps({'query':q,'explain':plans,'transaction':'ROLLBACK'},indent=2));x=plans[0]
  summary.append({'query':name,'planning_ms':x['Planning Time'],'execution_ms':x['Execution Time'],'actual_rows':x['Plan']['Actual Rows'],'shared_hit_blocks':x['Plan'].get('Shared Hit Blocks'),'shared_read_blocks':x['Plan'].get('Shared Read Blocks'),'plan':x['Plan']['Node Type']})
 sizes=sql("SELECT coalesce(json_agg(x),'[]') FROM (SELECT schemaname,relname,pg_total_relation_size(relid) total_bytes,pg_table_size(relid) table_toast_bytes,pg_indexes_size(relid) index_bytes,n_live_tup,n_dead_tup FROM pg_stat_user_tables WHERE relname IN ('nesting_operations','nesting_runs','placements') ORDER BY schemaname,relname)x")
 stats=sql("SELECT json_agg(x) FROM (SELECT calls,total_exec_time,mean_exec_time,rows,shared_blks_hit,shared_blks_read,left(query,1200) query FROM pg_stat_statements WHERE dbid=(SELECT oid FROM pg_database WHERE datname=current_database()) ORDER BY total_exec_time DESC LIMIT 30)x")
 activity=sql("SELECT json_agg(x) FROM (SELECT state,wait_event_type,wait_event,count(*) FROM pg_stat_activity WHERE datname=current_database() GROUP BY 1,2,3)x")
 (out/('sql_metrics_warm.json' if a.warm else 'sql_metrics.json')).write_text(json.dumps({'time':time.time(),'backend_mode':'warm same backend after rollback warmup' if a.warm else 'cold new backend per query','plans':summary,'relations':json.loads(sizes),'statements':json.loads(stats),'activity':json.loads(activity),'wal':sql('SELECT wal_bytes FROM pg_stat_wal'),'wal_scope':'Own PostgreSQL cluster; accumulated since bootstrap, not per-query or per-request'},indent=2))
 import csv
 with (out/('sql_metrics_warm.csv' if a.warm else 'sql_metrics.csv')).open('w',newline='') as f:w=csv.DictWriter(f,fieldnames=summary[0]);w.writeheader();w.writerows(summary)
 print('Own SQL plans/stats PASS',len(jobs),'queries; writes rolled back')


if __name__=='__main__':main()
