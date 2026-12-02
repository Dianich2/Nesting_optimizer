#!/usr/bin/env python3
"""Disposable 9B database scope. Explicit ownership gates, including under -O."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import secrets
import socket
import subprocess
import time
from urllib.parse import quote, urlsplit

ROOT = Path(__file__).resolve().parents[1]

def require(ok, message):
    if not ok:
        raise RuntimeError(message)

def docker(*args):
    r = subprocess.run(['docker', *args], capture_output=True, text=True, timeout=180)
    require(r.returncode == 0, 'Docker command failed: ' + ' '.join(args[:2]))
    return r.stdout

def protected():
    ids = docker('ps', '-aq').split()
    rows = json.loads(docker('inspect', *ids)) if ids else []
    return {r['Id']: {'name': r['Name'], 'image': r['Image'], 'started': r['State']['StartedAt'],
                     'status': r['State']['Status'], 'mounts': r['Mounts'],
                     'networks': sorted(r['NetworkSettings']['Networks'])} for r in rows}

def guard_protected(out):
    before = json.loads((out/'protected-before.json').read_text())
    now = protected()
    require(all(now.get(k) == v for k, v in before.items()), 'protected resources changed BEFORE action')
    require(hashlib.sha256((ROOT/'backend/.env').read_bytes()).hexdigest() ==
            (out/'env-before.sha256').read_text(), 'working env changed')

def owned(out):
    guard_protected(out)
    meta = json.loads((out/'scope.json').read_text())
    require(meta['project'].startswith('nesting9b-') and len(meta['project']) == 18, 'invalid project')
    rows = json.loads(docker('inspect', meta['container_id']))
    r = rows[0]
    require(r['Name'] == '/'+meta['project']+'-postgres-1', 'container name mismatch')
    require(r['Config']['Labels'].get('com.docker.compose.project') == meta['project'], 'container owner mismatch')
    mounts = [m for m in r['Mounts'] if m['Destination'] == '/var/lib/postgresql/data']
    require(len(mounts) == 1 and mounts[0]['Name'] == meta['volume'], 'volume mismatch')
    require(r['NetworkSettings']['Ports']['5432/tcp'] == [{'HostIp':'127.0.0.1','HostPort':str(meta['port'])}], 'DB address mismatch')
    v = json.loads(docker('volume','inspect', meta['volume']))[0]
    require(v['Labels'].get('com.docker.compose.project') == meta['project'], 'volume ownership mismatch')
    n = json.loads(docker('network','inspect',meta['network']))[0]
    require(n['Id'] == meta['network_id'] and n['Labels'].get('com.docker.compose.project') == meta['project'], 'network mismatch')
    u = urlsplit((out/'test-dsn').read_text())
    require(u.scheme=='postgres' and not u.fragment and u.password and (u.hostname,u.port,u.username,u.path,u.query)==('127.0.0.1',meta['port'],'nesting_lab','/nesting_test','sslmode=disable'), 'DSN target mismatch')
    identity = docker('exec',meta['container_id'],'psql','-X','-U','nesting_lab','-d','nesting_test','-Atqc',
                      "SELECT current_database(),current_user,current_schema(),postgis_lib_version()")
    require(identity.startswith('nesting_test|nesting_lab|public|3.4'), 'database identity/PostGIS mismatch')
    return meta

def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--dir',type=Path,required=True)
    p.add_argument('action',choices=['prepare','start','guard','checks','cleanup'])
    p.add_argument('--corpus',type=Path)
    p.add_argument('--mode',choices=['oracle','oracle-race','legacy-oracles','legacy-oracles-race','unit','race','integration','integration-race','build','vet','lint','lifecycle'],default='oracle')
    x=p.parse_args();out=x.dir.resolve();out.mkdir(parents=True,exist_ok=True)
    env={k:v for k,v in os.environ.items() if not k.startswith(('STACK_','DB_','PG','GOOSE_','MIGRATE_','NESTING_'))}
    compose=['docker','compose','-p']
    if x.action=='prepare':
        require(not (out/'scope.json').exists(),'do not overwrite scope')
        project='nesting9b-'+secrets.token_hex(4)
        for kind, args in [('container',['ps','-aq']),('volume',['volume','ls','-q']),('network',['network','ls','-q'])]:
            require(not docker(*args,'--filter','label=com.docker.compose.project='+project).strip(),'scope collision: '+kind)
        for port in [15441,18081,18083]:
            with socket.socket() as s:s.bind(('127.0.0.1',port))
        password='9b-only:@/#%$+?='+secrets.token_hex(16)
        (out/'stack.env').write_text("STACK_DB_NAME=nesting_test\nSTACK_DB_USER=nesting_lab\nSTACK_DB_PASSWORD='"+password+"'\nSTACK_UI_PORT=18081\nSTACK_BROWSER_ORIGIN=http://localhost:18081\nSTACK_JWT_ACCESS_SECRET="+secrets.token_hex(32)+"\nSTACK_JWT_REFRESH_SECRET="+secrets.token_hex(32)+'\n')
        (out/'test-dsn').write_text('postgres://nesting_lab:'+quote(password,safe='')+'@127.0.0.1:15441/nesting_test?sslmode=disable')
        for f in ['stack.env','test-dsn']:(out/f).chmod(0o600)
        (out/'override.yml').write_text("services:\n  postgres:\n    ports: ['127.0.0.1:15441:5432']\n    memswap_limit: 512m\n  api:\n    ports: ['127.0.0.1:18083:8082']\n    memswap_limit: 1g\n    environment:\n      GOMAXPROCS: 2\n      GOGC: 100\n")
        (out/'protected-before.json').write_text(json.dumps(protected()))
        (out/'env-before.sha256').write_text(hashlib.sha256((ROOT/'backend/.env').read_bytes()).hexdigest())
        (out/'scope.json').write_text(json.dumps({'project':project,'port':15441,'volume':project+'_postgres-data','network':project+'_local'}))
        print('Prepared unique 9B scope');return
    meta=json.loads((out/'scope.json').read_text())
    require(meta['project'].startswith('nesting9b-') and len(meta['project'])==18,'invalid scope')
    cmd=compose+[meta['project'],'-f',str(ROOT/'compose.local.yml'),'-f',str(out/'override.yml'),'--env-file',str(out/'stack.env')]
    if x.action=='start':
        guard_protected(out)
        require('container_id' not in meta,'already started')
        for args in [['ps','-aq'],['volume','ls','-q'],['network','ls','-q']]:
            require(not docker(*args,'--filter','label=com.docker.compose.project='+meta['project']).strip(),'scope collision before up')
        r=subprocess.run(cmd+['up','-d','--wait','postgres'],env=env,capture_output=True,text=True,timeout=120)
        (out/'postgres-start.log').write_text(r.stdout+r.stderr);require(r.returncode==0,'postgres start failed')
        meta['container_id']=json.loads(docker('inspect',meta['project']+'-postgres-1'))[0]['Id']
        meta['network_id']=json.loads(docker('network','inspect',meta['network']))[0]['Id']
        (out/'scope.json').write_text(json.dumps(meta));owned(out);print('Owned PostGIS address/identity gate PASS');return
    meta=owned(out)
    if x.action=='guard':print('Protected + owned resource gates PASS');return
    if x.action=='cleanup':
        # Individual immutable IDs, never a global down/prune or name-only removal.
        require(set(docker('ps','-aq','--no-trunc','--filter','label=com.docker.compose.project='+meta['project']).split())=={meta['container_id']},'unexpected resources in scope')
        original=json.loads(docker('inspect',meta['container_id']))[0]
        volume=json.loads(docker('volume','inspect',meta['volume']))[0]
        stable=['Driver','Mountpoint','CreatedAt','Labels']
        volume_identity={key:volume[key] for key in stable}
        docker('stop','--time','30',meta['container_id']);guard_protected(out)
        stopped=json.loads(docker('inspect',meta['container_id']))[0]
        require(all(stopped[key]==original[key] for key in ['Id','Name','Image','Mounts']),'stopped container identity changed')
        require(stopped['Config']['Labels']==original['Config']['Labels'] and stopped['State']['Status']=='exited','stopped container ownership/state mismatch')
        docker('rm',meta['container_id']);guard_protected(out)
        volume_now=json.loads(docker('volume','inspect',meta['volume']))[0]
        require({key:volume_now[key] for key in stable}==volume_identity,'volume identity changed before removal')
        docker('volume','rm',meta['volume']);guard_protected(out)
        network=json.loads(docker('network','inspect',meta['network_id']))[0]
        require(network['Labels'].get('com.docker.compose.project')==meta['project'] and network['Id']==meta['network_id'],'network identity changed before removal')
        docker('network','rm',meta['network_id']);guard_protected(out)
        (out/'cleanup.json').write_text(json.dumps({'protected_unchanged':True,'env_unchanged':True,'owned_scope_removed':True}));print('Owned cleanup PASS');return
    env.update(NESTING_TEST_DSN=(out/'test-dsn').read_text(),NESTING_EXPECTED_TEST_USER='nesting_lab',GOMAXPROCS='2',GOMEMLIMIT='768MiB',GOGC='100',GOTOOLCHAIN='local')
    actions={'unit':['go','test','-json','-count=1','./...'], 'race':['go','test','-race','-json','-count=1','./...'],
             'integration':['go','test','-json','-count=1','./internal/integration'],
             'integration-race':['go','test','-race','-json','-count=1','./internal/integration','-run','Test.*(Lifecycle|Strict|Oracle|Optimization9B|Lease|RealProcess|Maintenance|Stage20Schema)'],
             'lifecycle':['go','test','-json','-count=1','./internal/integration','-run','^Test(Stage19PendingIdentityChanges|Stage19StatusTransportFaults|Stage20CancelDuringSQLLockHTTP|Stage18IndependentOwners|Stage18HeterogeneousOccupied)$'],
             'legacy-oracles':['go','test','-json','-count=1','./internal/integration','-run','^Test(GeometryCorpusPostGISOracle|Stage17CoveragePostGIS|StrictTransitionPostGIS|StrictMatrixPostGIS)$'],
             'legacy-oracles-race':['go','test','-race','-json','-count=1','./internal/integration','-run','^Test(GeometryCorpusPostGISOracle|Stage17CoveragePostGIS|StrictTransitionPostGIS|StrictMatrixPostGIS)$'],
             'build':['go','build','./...'],'vet':['go','vet','./...'],'lint':['golangci-lint','run','./...'],
             'oracle-race':['go','test','-race','-json','-count=1','./internal/integration','-run','Test(PerformanceBaselineOracle|Optimization9BIndependentTransforms)$'],
             'oracle':['go','test','-json','-count=1','./internal/integration','-run','Test(PerformanceBaselineOracle|Optimization9BIndependentTransforms)$']}
    if x.mode in ['unit','race','build','vet','lint']:env.pop('NESTING_TEST_DSN',None)
    if x.mode in ['legacy-oracles','legacy-oracles-race']:
        env.update(NESTING_INVARIANT_CORPUS=str(out/'legacy-corpus/stage17-corpus.json'),NESTING_COVERAGE_CORPUS=str(out/'legacy-corpus/coverage.json'),NESTING_STRICT_TRANSITION=str(out/'legacy-corpus/strict-transition.json'),NESTING_STRICT_MATRIX=str(out/'legacy-corpus/strict-matrix.json'))
    if x.mode=='lifecycle':env['NESTING_STAGE18']='1'
    if x.mode in ['oracle','oracle-race']:
        corpus=x.corpus.resolve() if x.corpus else out/'corpus.jsonl'
        env.update(NESTING_BASELINE='1',NESTING_BASELINE_CORPUS=str(corpus),NESTING_9B_CORPUS=str(corpus))
    stamp=str(time.time_ns());log=out/(x.mode+'-'+stamp+'.log')
    with log.open('w') as f:r=subprocess.run(actions[x.mode],cwd=ROOT/'backend',env=env,stdout=f,stderr=subprocess.STDOUT,timeout=1200)
    with (out/'checks.jsonl').open('a') as f:f.write(json.dumps({'mode':x.mode,'argv':actions[x.mode],'exit':r.returncode,'log':str(log),'time':time.time()})+'\n')
    require(r.returncode==0,'check failed: '+str(log));print(x.mode+' PASS: '+str(log))

if __name__=='__main__':main()
