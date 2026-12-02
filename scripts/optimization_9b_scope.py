#!/usr/bin/env python3
"""Disposable performance database scope with explicit ownership gates."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import socket
import subprocess
import time
from urllib.parse import quote, urlsplit

ROOT = Path(__file__).resolve().parents[1]
SCOPE_PORTS = {
    '9b': {'postgres': 15441, 'frontend': 18081, 'api': 18083},
    '9c': {'postgres': 15442, 'frontend': 18084, 'api': 18085},
}

def require(ok, message):
    if not ok:
        raise RuntimeError(message)

def docker(*args):
    r = subprocess.run(['docker', *args], capture_output=True, text=True, timeout=180)
    require(r.returncode == 0, 'Docker command failed: ' + ' '.join(args[:2]))
    return r.stdout

def scope_stage(meta):
    match = re.fullmatch(r'nesting(9[bc])-[0-9a-f]{8}', meta['project'])
    require(match is not None, 'invalid project')
    return match[1]

def scope_ports(meta):
    return SCOPE_PORTS[scope_stage(meta)]

def scope_environment():
    prefixes = ('COMPOSE_', 'STACK_', 'DB_', 'PG', 'GOOSE_', 'MIGRATE_', 'NESTING_')
    return {key: value for key, value in os.environ.items() if not key.startswith(prefixes)}

def check_free_ports(ports):
    for port in ports:
        with socket.socket() as connection:
            # Closed listeners can leave connections in TIME_WAIT when switching variants.
            connection.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            connection.bind(('127.0.0.1', port))
            connection.listen(1)

def check_scope_unused(project):
    resources = [
        (['ps', '-aq'], ['ps', '-a', '--format', '{{.Names}}'], project+'-postgres-1'),
        (['volume', 'ls', '-q'], ['volume', 'ls', '-q'], project+'_postgres-data'),
        (['network', 'ls', '-q'], ['network', 'ls', '--format', '{{.Name}}'], project+'_local'),
    ]
    for selector, list_names, name in resources:
        require(not docker(*selector, '--filter', 'label=com.docker.compose.project='+project).strip(),
                'Compose project label collision')
        require(name not in docker(*list_names).splitlines(), 'Docker resource name collision')

def check_scope_config(out, meta):
    if scope_stage(meta) == '9b' and 'config_hashes' not in meta:
        return  # Historical 9B scope format.
    for name in ('stack.env', 'override.yml', 'test-dsn'):
        path = out/name
        require(path.is_file() and not path.is_symlink(), 'invalid scope file: ' + name)
        require(hashlib.sha256(path.read_bytes()).hexdigest() == meta['config_hashes'][name],
                'scope configuration changed: ' + name)
    if scope_stage(meta) == '9c':
        path = ROOT/'compose.local.yml'
        require(hashlib.sha256(path.read_bytes()).hexdigest() == meta['config_hashes']['compose.local.yml'],
                'scope Compose source changed')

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
    ports = scope_ports(meta)
    require(meta['port'] == ports['postgres'], 'scope DB port mismatch')
    require(meta['volume'] == meta['project']+'_postgres-data', 'scope volume mismatch')
    require(meta['network'] == meta['project']+'_local', 'scope network mismatch')
    check_scope_config(out, meta)
    rows = json.loads(docker('inspect', meta['container_id']))
    r = rows[0]
    if scope_stage(meta) == '9c':
        require(r['Id'] == meta['container_id'], 'database container full ID mismatch')
        limits = r['HostConfig']
        require((limits['NanoCpus'],limits['Memory'],limits['MemorySwap']) == (1_000_000_000,1<<29,1<<29),
                'database cgroup mismatch')
    require(r['Name'] == '/'+meta['project']+'-postgres-1', 'container name mismatch')
    require(r['Config']['Labels'].get('com.docker.compose.project') == meta['project'], 'container owner mismatch')
    mounts = r['Mounts']
    require(len(mounts) == 1 and mounts[0]['Destination'] == '/var/lib/postgresql/data'
            and mounts[0].get('Name') == meta['volume'], 'volume mismatch')
    require(r['NetworkSettings']['Ports']['5432/tcp'] == [{'HostIp':'127.0.0.1','HostPort':str(meta['port'])}], 'DB address mismatch')
    v = json.loads(docker('volume','inspect', meta['volume']))[0]
    require(v['Labels'].get('com.docker.compose.project') == meta['project'], 'volume ownership mismatch')
    n = json.loads(docker('network','inspect',meta['network']))[0]
    require(n['Id'] == meta['network_id'] and n['Labels'].get('com.docker.compose.project') == meta['project'], 'network mismatch')
    if scope_stage(meta) == '9c':
        networks = r['NetworkSettings']['Networks']
        require(set(networks) == {meta['network']} and networks[meta['network']]['NetworkID'] == n['Id'],
                'database container network attachment mismatch')
    u = urlsplit((out/'test-dsn').read_text())
    require(u.scheme=='postgres' and not u.fragment and u.password and (u.hostname,u.port,u.username,u.path,u.query)==('127.0.0.1',meta['port'],'nesting_lab','/nesting_test','sslmode=disable'), 'DSN target mismatch')
    identity = docker('exec',meta['container_id'],'psql','-X','-U','nesting_lab','-d','nesting_test','-Atqc',
                      "SELECT current_database(),current_user,current_schema(),postgis_lib_version()")
    require(identity.startswith('nesting_test|nesting_lab|public|3.4'), 'database identity/PostGIS mismatch')
    return meta

def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--dir',type=Path,required=True)
    p.add_argument('--stage',choices=SCOPE_PORTS,help='Select 9C explicitly when preparing a new scope')
    p.add_argument('action',choices=['prepare','start','guard','checks','cleanup'])
    p.add_argument('--corpus',type=Path)
    p.add_argument('--mode',choices=['oracle','oracle-race','legacy-oracles','legacy-oracles-race','unit','race','integration','integration-race','build','vet','lint','lifecycle'],default='oracle')
    x=p.parse_args();out=x.dir.resolve();out.mkdir(parents=True,exist_ok=True)
    env=scope_environment()
    compose=['docker','compose','-p']
    if x.action=='prepare':
        require(not (out/'scope.json').exists(),'do not overwrite scope')
        stage = x.stage or '9b'
        project = f'nesting{stage}-'+secrets.token_hex(4)
        ports = scope_ports({'project': project})
        check_scope_unused(project)
        check_free_ports(ports.values())
        password = f'{stage}-only:@/#%$+?='+secrets.token_hex(16)
        stack_env = (
            'STACK_DB_NAME=nesting_test\nSTACK_DB_USER=nesting_lab\n'
            f"STACK_DB_PASSWORD='{password}'\n"
            f"STACK_UI_PORT={ports['frontend']}\nSTACK_BROWSER_ORIGIN=http://localhost:{ports['frontend']}\n"
            f"STACK_JWT_ACCESS_SECRET={secrets.token_hex(32)}\nSTACK_JWT_REFRESH_SECRET={secrets.token_hex(32)}\n"
        )
        test_dsn = f"postgres://nesting_lab:{quote(password,safe='')}@127.0.0.1:{ports['postgres']}/nesting_test?sslmode=disable"
        for name, value in [('stack.env', stack_env), ('test-dsn', test_dsn)]:
            with os.fdopen(os.open(out/name, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600), 'w') as stream:
                stream.write(value)
        (out/'override.yml').write_text(
            "services:\n  postgres:\n"
            f"    ports: ['127.0.0.1:{ports['postgres']}:5432']\n"
            "    memswap_limit: 512m\n  api:\n"
            f"    ports: ['127.0.0.1:{ports['api']}:8082']\n"
            "    memswap_limit: 1g\n    environment:\n      GOMAXPROCS: 2\n      GOGC: 100\n"
        )
        (out/'protected-before.json').write_text(json.dumps(protected()))
        (out/'env-before.sha256').write_text(hashlib.sha256((ROOT/'backend/.env').read_bytes()).hexdigest())
        config_hashes = {name: hashlib.sha256((out/name).read_bytes()).hexdigest()
                         for name in ('stack.env', 'test-dsn', 'override.yml')}
        config_hashes['compose.local.yml'] = hashlib.sha256((ROOT/'compose.local.yml').read_bytes()).hexdigest()
        (out/'scope.json').write_text(json.dumps({
            'project': project, 'port': ports['postgres'], 'volume': project+'_postgres-data',
            'network': project+'_local', 'config_hashes': config_hashes,
        }))
        print(f'Prepared unique {stage.upper()} scope');return
    meta=json.loads((out/'scope.json').read_text())
    require(x.stage is None or x.stage == scope_stage(meta), 'stage does not match scope')
    ports = scope_ports(meta)
    check_scope_config(out, meta)
    cmd=compose+[meta['project'],'-f',str(ROOT/'compose.local.yml'),'-f',str(out/'override.yml'),'--env-file',str(out/'stack.env')]
    if x.action=='start':
        guard_protected(out)
        require('container_id' not in meta,'already started')
        check_free_ports(ports.values())
        check_scope_unused(meta['project'])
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
             'integration-race':['go','test','-race','-json','-count=1','./internal/integration','-run','Test.*(Lifecycle|Strict|Oracle|Optimization9B|Lease|RealProcess|Maintenance|Stage20Schema|NativeDeadline|CandidateBudget)'],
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
