#!/usr/bin/env python3
"""Bounded real production-image comparison in an owned performance scope."""
import argparse
from concurrent.futures import ThreadPoolExecutor
import hashlib
import json
from pathlib import Path
import subprocess
import secrets
from threading import Barrier, Lock
import time
import urllib.error
import urllib.request
import uuid
from optimization_9b_scope import (
    ROOT, check_free_ports, docker, guard_protected, owned, require,
    scope_environment, scope_ports, scope_stage,
)


class NoRedirect(urllib.request.HTTPRedirectHandler):
    """Keep test credentials and requests at the selected loopback origin."""

    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def service_container(meta, service, cid, *, running=True):
    row=json.loads(docker('inspect',cid))[0]
    require(row['Id']==cid and row['Name']=='/'+meta['project']+'-'+service+'-1','service ID/name mismatch')
    require(row['Config']['Labels'].get('com.docker.compose.project')==meta['project'],'service ownership mismatch')
    require(all(m['Type']=='tmpfs' and m['Destination']=='/tmp' for m in row['Mounts']),'unexpected production bind/volume mount')
    if running:
        target={'api':'8082/tcp','frontend':'8080/tcp'}[service]
        port=str(scope_ports(meta)[service])
        ports=row['NetworkSettings']['Ports']
        require(ports[target]==[{'HostIp':'127.0.0.1','HostPort':port}],'service address mismatch')
        if scope_stage(meta)=='9c':
            network=row['NetworkSettings']['Networks']
            require(set(network)=={meta['network']} and network[meta['network']]['NetworkID']==meta['network_id'],
                    'service network mismatch')
    return row


def services(out, meta):
    path=out/'services.json'
    expected=json.loads(path.read_text()) if path.exists() else {}
    for service,cid in expected.items():
        service_container(meta,service,cid)
    actual=set(docker('ps','-aq','--no-trunc','--filter','label=com.docker.compose.project='+meta['project']).split())
    require(actual==set(expected.values())|{meta['container_id']},'unexpected resources in production scope')
    return expected


def synthetic_password():
    return '9B!'+secrets.token_urlsafe(24)+'aA1'


def saved_image(out, variant, tag):
    rows=[json.loads(line) for line in (out/'production-images.jsonl').read_text().splitlines()]
    ids={row['id'] for row in rows if row['variant']==variant and row['tag']==tag}
    require(len(ids)==1,'missing or ambiguous frozen image identity')
    return ids.pop()


def experiment_scope(out, explicit_scope):
    scope = explicit_scope.resolve() if explicit_scope is not None else out
    if scope != out:
        experiment = json.loads((out/'experiment.json').read_text())
        require(experiment['stage']=='9c' and Path(experiment['scope_dir'])==scope,
                'selected scope does not match the 9C experiment manifest')
    return scope


def main():
    p=argparse.ArgumentParser(description=__doc__);p.add_argument('--dir',required=True,type=Path)
    p.add_argument('action',choices=['build','start','http','browser','audit','stop']);p.add_argument('--variant',choices=['A','B'],required=True)
    p.add_argument('--scope-dir',type=Path,help='Explicit owned 9C scope for separate experiment artifacts')
    p.add_argument('--resume-load',action='store_true',help='Resume load after completed 9C fixture scenarios')
    a=p.parse_args()
    out=a.dir.resolve()
    scope=experiment_scope(out,a.scope_dir)
    meta=owned(scope)
    stage=scope_stage(meta)
    require(scope==out or stage=='9c','split artifact/scope directories require an owned 9C DB')
    current=services(scope,meta)
    ports=scope_ports(meta)
    env=scope_environment()
    suffix='-'+a.variant.lower()
    image=meta['project']+'-api'+suffix
    migration=meta['project']+'-migration'+(suffix if stage=='9c' else '')
    ui=meta['project']+'-frontend'+(suffix if stage=='9c' else '')
    source=out/('source-'+a.variant)/'backend';db=f'nesting{stage}_'+a.variant.lower()
    runtime=out/('production-'+a.variant+'.yml')
    definition='services:\n  api:\n    image: '+image+'\n    build:\n      context: '+str(source)+'\n    environment:\n      DB_NAME: '+db+'\n  frontend:\n    image: '+ui+'\n  migrate:\n    image: '+migration+'\n    build:\n      context: '+str(out/'source-A/backend')+'\n    environment:\n      DB_NAME: '+db+'\n      MIGRATE_EXPECT_DATABASE: '+db+'\n'
    if runtime.exists():require(runtime.read_text()==definition,'production config changed')
    else:runtime.write_text(definition)
    compose=['docker','compose','-p',meta['project'],'-f',str(ROOT/'compose.local.yml'),'-f',str(scope/'override.yml'),'-f',str(runtime),'--env-file',str(scope/'stack.env'),'--profile','tools']
    def command(cmd,label,timeout=600):
        owned(scope);services(scope,meta)
        stamp=uuid.uuid4().hex;start=time.time();r=subprocess.run(cmd,cwd=ROOT,env=env,capture_output=True,text=True,timeout=timeout)
        log=out/(label+'-'+stamp+'.log');log.write_text(r.stdout+r.stderr)
        with (out/'production-commands.jsonl').open('a') as f:f.write(json.dumps({'variant':a.variant,'action':label,'argv':cmd,'exit':r.returncode,'seconds':time.time()-start,'log':str(log)})+'\n')
        return r.returncode, log
    def sql(query,target='nesting_test',*,require_postgis=True):
        owned(scope);services(scope,meta)
        require(target in ['nesting_test',db],'unexpected database')
        if stage=='9c':
            # Verify the same psql session the fixture statement will run in.
            postgis = " AND to_regprocedure('public.postgis_lib_version()') IS NOT NULL" if require_postgis else ""
            query=(
                f"SELECT current_database() = '{target}' AND current_user = 'nesting_lab' "
                f"AND current_schema() = 'public'{postgis} AS owned_target \\gset\n"
                f"\\if :owned_target\n{query.rstrip().rstrip(';')};\n"
                "\\else\nSELECT 1 / 0;\n\\endif\n"
            )
        r=subprocess.run(['docker','exec','-i',meta['container_id'],'psql','-X','-v','ON_ERROR_STOP=1','-U','nesting_lab','-d',target,'-Atq'],input=query,text=True,capture_output=True,timeout=30)
        require(r.returncode==0,'owned SQL failed');return r.stdout.strip()
    if a.action in ['build','start'] and not current:
        check_free_ports([ports['frontend'],ports['api']])
    if a.action=='build':
        if stage=='9c':
            from optimization_9b import tree_hash
            proof=json.loads((out/(a.variant+'.json')).read_text())
            require(tree_hash(source)==proof['source_hash'],'production build source changed since native freeze')
            require((source/'Dockerfile').read_bytes()==(out/'source-A/backend/Dockerfile').read_bytes(),
                    'production A/B Dockerfiles differ')
        binary=out/('production-'+a.variant+'.api')
        require(not binary.exists(),'production binary already saved')
        code,log=command(compose+['build','api','migrate','frontend'],'production-build',900)
        require(code==0,'production-build failed: '+str(log))
        print('production-build PASS',flush=True)
        for tag in [image,migration,ui]:
            info=json.loads(docker('image','inspect',tag))[0]
            with (out/'production-images.jsonl').open('a') as f:f.write(json.dumps({'variant':a.variant,'tag':tag,'id':info['Id'],'digests':info['RepoDigests']})+'\n')
        name=meta['project']+'-extract-'+a.variant.lower()
        require(subprocess.run(['docker','inspect',name],capture_output=True).returncode!=0,'extract collision')
        owned(scope);services(scope,meta)
        label=f'nesting.{stage}.scope'
        cid=docker('create','--name',name,'--label',label+'='+meta['project'],'--network=none',image).strip()
        r=json.loads(docker('inspect',cid))[0]
        require(r['Id']==cid and r['Name']=='/'+name and r['Config']['Labels'].get(label)==meta['project'] and not r['Mounts'],'extract owner mismatch')
        docker('cp',cid+':/app/api',str(binary));guard_protected(scope)
        docker('rm',cid)
        (out/('production-'+a.variant+'.sha256')).write_text(hashlib.sha256(binary.read_bytes()).hexdigest())
        if stage=='9c':
            build_info=subprocess.run(['go','version','-m',str(binary)],env=env,capture_output=True,text=True,timeout=10)
            require(build_info.returncode==0 and build_info.stdout.splitlines()[0].endswith('go1.25.7'),
                    'production toolchain mismatch')
            (out/('production-'+a.variant+'-buildinfo.txt')).write_text(build_info.stdout)
        return
    if a.action=='stop':
        for service in ['frontend','api']:
            if service in current:
                owned(scope);services(scope,meta);docker('stop','--time','150',current[service]);guard_protected(scope)
                service_container(meta,service,current[service],running=False)
                docker('rm',current[service]);current.pop(service);(scope/'services.json').write_text(json.dumps(current))
        print('Owned production services removed');return
    if a.action=='start':
        require(not current,'stop owned variant before replacement')
        if stage=='9c':
            for tag in [image,migration,ui]:
                require(json.loads(docker('image','inspect',tag))[0]['Id']==saved_image(out,a.variant,tag),
                        'container image changed before start')
        require(sql("SELECT count(*) FROM pg_database WHERE datname='"+db+"';")=='0','database already exists; refuse reuse')
        sql('CREATE DATABASE '+db+';');sql('CREATE EXTENSION postgis;',db,require_postgis=False)
        require(sql('SELECT current_database(),current_user,current_schema(),postgis_lib_version();',db).startswith(db+'|nesting_lab|public|3.4'),'production identity gate failed')
        for action in ['check','up','status','up']:
            # Explicit one-shot container, retained until ownership inspection, never --rm.
            name=meta['project']+'-migrate-'+uuid.uuid4().hex[:8]
            require(subprocess.run(['docker','inspect',name],capture_output=True).returncode!=0,'migration name collision')
            cmd=compose+['run','--name',name,'--no-deps','--pull','never','migrate',action]
            code,log=command(cmd,'migration-'+action)
            inspected=subprocess.run(['docker','inspect',name],capture_output=True,text=True,timeout=15)
            if inspected.returncode==0:
                r=json.loads(inspected.stdout)[0]
                require(r['Config']['Labels'].get('com.docker.compose.project')==meta['project'] and r['Name']=='/'+name and not r['Mounts'],'migration ownership mismatch')
                guard_protected(scope);docker('rm',r['Id'])
            require(code==inspected.returncode==0,'migration-'+action+' failed: '+str(log))
            print('migration-'+action+' PASS',flush=True)
        # Start only services whose configuration and image tags were frozen above.
        stamp=uuid.uuid4().hex
        owned(scope);services(scope,meta)
        cmd=compose+['up','-d','--no-deps','--no-build','--pull','never','--wait','api','frontend']
        r=subprocess.run(cmd,env=env,capture_output=True,text=True,timeout=100)
        log=out/('start-'+a.variant+'-'+stamp+'.log')
        log.write_text(r.stdout+r.stderr)
        with (out/'production-commands.jsonl').open('a') as f:
            f.write(json.dumps({'variant':a.variant,'action':'start','argv':cmd,'exit':r.returncode,'log':str(log)})+'\n')
        for service in ['api','frontend']:
            info=json.loads(docker('inspect',meta['project']+'-'+service+'-1'))[0]
            require(info['Config']['Labels'].get('com.docker.compose.project')==meta['project'] and all(m['Type']=='tmpfs' and m['Destination']=='/tmp' for m in info['Mounts']),'new service owner mismatch')
            current[service]=info['Id'];(scope/'services.json').write_text(json.dumps(current))
        services(scope,meta);require(r.returncode==0,'production readiness failed')
        print('Production '+a.variant+' readiness PASS');return
    require(set(current)=={'api','frontend'},'production services missing')
    actual=json.loads(docker('inspect',current['api']))[0];require(actual['Config']['Image']==image,'wrong production variant')
    if stage=='9c':
        require(actual['Image']==saved_image(out,a.variant,image),'running API image identity changed')
        expected_env={'DB_HOST':'postgres','DB_PORT':'5432','DB_USER':'nesting_lab','DB_NAME':db,
                      'DB_SSL_MODE':'disable','NESTING_WORKERS':'2','NESTING_QUEUE':'4',
                      'GOMAXPROCS':'2','GOMEMLIMIT':'768MiB','GOGC':'100'}
        actual_env=dict(entry.split('=',1) for entry in actual['Config']['Env'])
        require(all(actual_env.get(key)==value for key,value in expected_env.items()),'running API target or limits mismatch')
        limits=actual['HostConfig']
        require((limits['NanoCpus'],limits['Memory'],limits['MemorySwap'])==(2_000_000_000,1<<30,1<<30),
                'running API cgroup mismatch')
    if a.action=='audit':
        links=int(sql("SELECT (SELECT count(*) FROM nesting_operations WHERE state='running')+(SELECT count(*) FROM nesting_operations o FULL JOIN nesting_runs r USING(project_surface_id,operation_key) WHERE o.operation_key IS NULL OR r.operation_key IS NULL OR (o.state='completed')<>(r.status='completed') OR (o.state='running')<>(r.status='running'))",db))
        invalid=int(sql("WITH g AS (SELECT p.id,p.project_surface_id,ST_Translate(ST_Rotate(ST_Translate(pp.geometry,-((ST_XMin(pp.geometry)+ST_XMax(pp.geometry))*0.5),-((ST_YMin(pp.geometry)+ST_YMax(pp.geometry))*0.5)),radians(p.rotation)),p.x,p.y) geom,s.geometry sheet FROM placements p JOIN project_patterns pp ON pp.id=p.project_pattern_id JOIN project_surfaces s ON s.id=p.project_surface_id) SELECT (SELECT count(*) FROM g WHERE NOT ST_IsValid(geom) OR NOT ST_CoveredBy(geom,sheet))+(SELECT count(*) FROM g a JOIN g b ON a.project_surface_id=b.project_surface_id AND a.id<b.id WHERE ST_Relate(a.geom,b.geom,'2********'))",db))
        require(links==invalid==0,'post-drain links or geometry invariant failed')
        counts=json.loads(sql("SELECT json_build_object('operations',(SELECT count(*) FROM nesting_operations),'history',(SELECT count(*) FROM nesting_runs),'placements',(SELECT count(*) FROM placements),'purged',(SELECT count(*) FROM nesting_operations WHERE result_purged_at IS NOT NULL))",db))
        require(counts['operations']==counts['history'],'history count mismatch')
        (out/('production-audit-'+a.variant+'-'+uuid.uuid4().hex+'.json')).write_text(json.dumps({'counts':counts,'invalid_links_or_running':links,'invalid_geometry':invalid},indent=2));print('Production '+a.variant+' post-drain SQL audit PASS');return
    ui_origin=f"http://localhost:{ports['frontend']}"
    if a.action=='browser':
        env.update(NESTING_DOCKER_URL=ui_origin,NESTING_API_TARGET=ui_origin,E2E_CHROME='/usr/bin/google-chrome')
        playwright=ROOT/'frontend/node_modules/.bin/playwright'
        require(playwright.is_file(),'local Playwright executable missing')
        cmd=[str(playwright),'test','--config=playwright.docker.config.mjs','--output='+str(out/('browser-'+a.variant))]
        stamp=uuid.uuid4().hex
        with (out/('browser-'+a.variant+'-'+stamp+'.log')).open('w') as f:r=subprocess.run(cmd,cwd=ROOT/'frontend',env=env,stdout=f,stderr=subprocess.STDOUT,timeout=300)
        require(r.returncode==0,'browser smoke failed');print('Production browser '+a.variant+' PASS');return
    http_origin=ui_origin if stage=='9c' else f"http://127.0.0.1:{ports['api']}"
    http_opener=urllib.request.build_opener(urllib.request.ProxyHandler({}),NoRedirect())
    http_run_id=uuid.uuid4().hex
    log_lock=Lock()
    def call(method,path,body=None,key=None,token=None,phase='setup',barrier=None):
        owned(scope);services(scope,meta)
        headers={'Content-Type':'application/json'}
        if token:headers['Authorization']='Bearer '+token
        if key:headers['Idempotency-Key']=key
        request=urllib.request.Request(http_origin+'/api/v1'+path,data=None if body is None else json.dumps(body).encode(),headers=headers,method=method)
        if barrier is not None:
            barrier.wait(timeout=45)
        start=time.monotonic()
        network_error=None
        try:
            with http_opener.open(request,timeout=130) as r:code=r.status;raw=r.read()
        except urllib.error.HTTPError as e:
            with e:
                code=e.code;raw=e.read()
        except (urllib.error.URLError, TimeoutError) as e:
            code=None;raw=b'';network_error=type(e).__name__
        elapsed_ms=(time.monotonic()-start)*1000
        malformed=False
        try:
            value=json.loads(raw) if raw else {}
        except ValueError:
            malformed=True;value={}
        row={'variant':a.variant,'phase':phase,'algorithm':body.get('algorithm') if body else None,'method':method,'status':code,'latency_ms':elapsed_ms,'response':value if phase not in ['setup'] else None,'transport':'nginx' if stage=='9c' else 'direct','run_id':http_run_id,'network_error':network_error,'malformed_json':malformed}
        with log_lock, (out/'production-http.jsonl').open('a') as f:
            f.write(json.dumps(row)+'\n')
        require(network_error is None and not malformed,'production HTTP transport or response error: '+phase)
        return code,value
    def check(result,code=200):require(result[0]==code,'unexpected HTTP status '+str(result[0]));return result[1]
    def new_user():
        login=f'n{stage}_'+uuid.uuid4().hex[:8];password=synthetic_password()
        check(call('POST','/users',{'login':login,'email':login+'@example.invalid','password':password,'first_name':'Bench','last_name':'Synthetic'}),201)
        return check(call('POST','/auth/login',{'identifier':login,'password':password}))['access_token']
    if a.resume_load:
        require(stage=='9c' and a.action=='http','resume-load requires the 9C HTTP action')
        prior=[json.loads(line) for line in (out/'production-http.jsonl').read_text().splitlines()]
        require(any(row['variant']==a.variant and row['phase']=='manual' and row['status']==204
                    for row in prior),'complete the fixture scenarios before resuming load')
    token=new_user()
    other_owner=new_user() if stage=='9c' and not a.resume_load else None
    project=check(call('POST','/projects',{'name':stage.upper()+' comparison'},token=token),201)['id']
    pattern=int(sql(f"INSERT INTO project_patterns(project_id,name,geometry) VALUES({project},'rect',ST_MakeEnvelope(0,0,10,10)) RETURNING id;",db))
    concave=int(sql(f"INSERT INTO project_patterns(project_id,name,geometry) VALUES({project},'concave',ST_GeomFromText('POLYGON((0 0,10 0,10 4,4 4,4 10,0 10,0 0))')) RETURNING id;",db))
    def surface(kind):
        wkt='POLYGON((0 0,100 0,100 100,0 100,0 0))' if kind!='zero' else 'POLYGON((0 0,5 0,5 5,0 5,0 0))'
        sid=int(sql(f"INSERT INTO project_surfaces(project_id,name,geometry) VALUES({project},'{stage}',ST_GeomFromText('{wkt}')) RETURNING id;",db))
        if kind=='occupied':sql(f'INSERT INTO placements(project_surface_id,project_pattern_id,x,y,rotation) VALUES({sid},{pattern},85,85,0);',db)
        return sid
    def path(sid):return f'/projects/{project}/surfaces/{sid}'
    def body(algorithm,kind):return {'algorithm':algorithm,'patterns':[{'project_pattern_id':concave if kind=='mixed' else pattern,'quantity':2},{'project_pattern_id':pattern,'quantity':1}] if kind=='mixed' else [{'project_pattern_id':pattern,'quantity':2}],'allowed_rotations':[0,90,180,270],'keep_existing':kind=='occupied'}
    if not a.resume_load:
        for algorithm in ['baseline','nfp_greedy','genetic','simulated_annealing','hybrid']:
            for kind in ['common','mixed','occupied','zero']:
                sid=surface(kind);key=str(uuid.uuid4());b=body(algorithm,kind)
                result=check(call('POST',path(sid)+'/nesting',b,key,token,algorithm+'-'+kind))
                require(result['metrics']['requested_count']==result['metrics']['placed_count']+sum(x['quantity'] for x in result['unplaced']),'quantity lost')
                if kind=='zero':require(result['metrics']['placed_count']==0,'zero invalid')
                require(int(sql(f'SELECT count(*) FROM placements WHERE project_surface_id={sid}',db))==result['metrics']['placed_count']+(kind=='occupied'),'saved count mismatch')
                require(check(call('POST',path(sid)+'/nesting',b,key,token,'replay'))==result,'replay changed')
                check(call('GET',path(sid)+'/nesting/operations/'+key,token=token,phase='status'))
                check(call('GET',path(sid)+'/nesting/history',token=token,phase='history'))
                if other_owner is not None and kind=='mixed':
                    check(call('GET',path(sid)+'/nesting/operations/'+key,token=other_owner,phase='ownership'),404)
                conflict=dict(b,allowed_rotations=[0]);check(call('POST',path(sid)+'/nesting',conflict,key,token,'conflict'),409)
                invalid=sql(f"WITH g AS (SELECT p.id,ST_Translate(ST_Rotate(ST_Translate(pp.geometry,-((ST_XMin(pp.geometry)+ST_XMax(pp.geometry))*0.5),-((ST_YMin(pp.geometry)+ST_YMax(pp.geometry))*0.5)),radians(p.rotation)),p.x,p.y) geom,s.geometry sheet FROM placements p JOIN project_patterns pp ON pp.id=p.project_pattern_id JOIN project_surfaces s ON s.id=p.project_surface_id WHERE s.id={sid}) SELECT (SELECT count(*) FROM g WHERE NOT ST_IsValid(geom) OR NOT ST_CoveredBy(geom,sheet))+(SELECT count(*) FROM g a JOIN g b ON a.id<b.id WHERE ST_Relate(a.geom,b.geom,'2********'));",db)
                require(invalid=='0','production SQL oracle rejected placement')
                print('production',a.variant,algorithm,kind,'PASS',flush=True)
        # Deliberately prepare the existing retention marker on an owned terminal
        # result, then exercise the real production 410/replay/history paths.
        retained=sql(f'SELECT count(*) FROM nesting_runs WHERE project_surface_id={sid}',db)
        sql(f"UPDATE nesting_operations SET result_purged_at=clock_timestamp(),response=jsonb_build_object('Status',state,'ResultExpired',true) WHERE project_surface_id={sid} AND operation_key='{key}'",db)
        check(call('POST',path(sid)+'/nesting',b,key,token,'expired-replay'),410)
        check(call('GET',path(sid)+'/nesting/operations/'+key,token=token,phase='expired-status'),410)
        check(call('GET',path(sid)+'/nesting/history',token=token,phase='expired-history'))
        require(sql(f'SELECT count(*) FROM nesting_runs WHERE project_surface_id={sid}',db)==retained,'410 changed history')
        sid=surface('common');stale=body('simulated_annealing','common');stale['patterns'][0]['quantity']=6
        gate=Barrier(2) if stage=='9c' else None
        with ThreadPoolExecutor(max_workers=2) as pool:
            outcomes=list(pool.map(lambda _:call('POST',path(sid)+'/nesting',stale,str(uuid.uuid4()),token,'stale-snapshot',gate),range(2)))
        require(sorted(code for code,_ in outcomes)==[200,409],'same snapshot stale scenario failed')
        if stage=='9c':
            require(sql(f"SELECT count(*) FROM nesting_runs WHERE project_surface_id={sid} AND status='completed'",db)=='1',
                    'stale operation changed the completed layout history')
        sid=surface('common');manual=check(call('POST',path(sid)+'/placements',{'project_pattern_id':pattern,'x':50,'y':50,'rotation':0},token=token,phase='manual'),201)
        check(call('DELETE',f'/projects/{project}/placements/'+str(manual['id']),token=token,phase='manual'),204)
    for clients in [1,2,4,8]:
        sheets=[surface('common') for _ in range(clients)]
        resource_before=docker('exec',current['api'],'cat','/sys/fs/cgroup/cpu.stat','/sys/fs/cgroup/memory.peak')
        start=time.monotonic()
        def load_client(sid):
            outcomes=[]
            for i in range(4):
                outcomes.append(call('POST',path(sid)+'/nesting',body('simulated_annealing','common'),str(uuid.uuid4()),token,'concurrency-'+str(clients)))
                if i<3:time.sleep(.05)
            return outcomes
        with ThreadPoolExecutor(max_workers=clients) as pool:
            outcomes=[item for batch in pool.map(load_client,sheets) for item in batch]
        require(all(code in [200,503] for code,_ in outcomes),'unexpected concurrent outcome')
        elapsed=time.monotonic()-start
        owned(scope);services(scope,meta)
        resource_after=docker('exec',current['api'],'cat','/sys/fs/cgroup/cpu.stat','/sys/fs/cgroup/memory.peak')
        activity=sql("SELECT json_build_object('connections',(SELECT count(*) FROM pg_stat_activity WHERE datname=current_database()),'running',(SELECT count(*) FROM nesting_operations WHERE state='running'),'expired_results',(SELECT count(*) FROM nesting_operations WHERE result_purged_at IS NOT NULL))",db)
        with (out/'production-concurrency.jsonl').open('a') as f:f.write(json.dumps({'variant':a.variant,'clients':clients,'n':len(outcomes),'elapsed_s':elapsed,'statuses':[code for code,_ in outcomes],'think_s':.05,'workload':'four closed-loop SA two-rectangle requests per client; independent surfaces; guarded setup overhead included in throughput, excluded from request latency','cgroup_before':resource_before,'cgroup_after':resource_after,'sql_activity':json.loads(activity)})+'\n')
    if stage=='9c':
        # Send more simultaneous long requests than the two workers plus four waiters.
        # Match the same input and routes in both variants.
        overload=body('genetic','common')
        overload['patterns'][0]['quantity']=10
        sheets=[surface('common') for _ in range(8)]
        gate=Barrier(len(sheets))
        def loaded_request(sheet):
            return call('POST',path(sheet)+'/nesting',overload,str(uuid.uuid4()),token,'queue-overload',gate)
        with ThreadPoolExecutor(max_workers=len(sheets)) as pool:
            codes=[code for code,_ in pool.map(loaded_request,sheets)]
        require(set(codes)=={200,503},'queue overload did not produce both success and refusal')
    key=str(uuid.uuid4());sid=surface('common');b=body('genetic','common');b['patterns'][0]['quantity']=20
    with ThreadPoolExecutor(max_workers=2) as pool:
        work=pool.submit(call,'POST',path(sid)+'/nesting',b,key,token,'cancel-native')
        for _ in range(100):
            code,state=call('GET',path(sid)+'/nesting/operations/'+key,token=token,phase='cancel-status')
            if code==200 and state['status']=='running':break
            time.sleep(.02)
        check(call('DELETE',path(sid)+'/nesting/operations/'+key,token=token,phase='cancel'),204)
        code,value=work.result(timeout=130)
        require(code==409,'cancel did not yield 409')
        if stage=='9c':
            require(value.get('error',{}).get('code')=='nesting_cancelled','unexpected cancel outcome')
    require(sql(f'SELECT count(*) FROM placements WHERE project_surface_id={sid}',db)=='0','cancel persisted placements')
    for service,cid in current.items():
        stats=docker('stats','--no-stream','--format','{{json .}}',cid)
        (out/('production-'+a.variant+'-'+service+'-stats.json')).write_text(stats)
    print('Production HTTP '+a.variant+' PASS')

if __name__=='__main__':main()
