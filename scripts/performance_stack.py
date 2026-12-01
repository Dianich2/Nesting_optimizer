#!/usr/bin/env python3
"""Own disposable perf stack; never reads backend/.env or existing DB credentials."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import secrets
import socket
import subprocess
import time
from urllib.parse import quote

PROJECT = 'nesting-perf-66ad3d2'
ROOT = Path(__file__).resolve().parents[1]


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--artifacts', type=Path, required=True)
    p.add_argument('action', choices=['prepare', 'build', 'start', 'api', 'idle', 'cleanup'])
    a = p.parse_args(); out = a.artifacts.resolve(); out.mkdir(parents=True, exist_ok=True)
    env = {k: v for k, v in os.environ.items() if not k.startswith(('STACK_', 'DB_', 'GOOSE_', 'MIGRATE_', 'NESTING_')) and k != 'PGOPTIONS'}
    compose = ['docker', 'compose', '-p', PROJECT, '-f', str(ROOT/'compose.local.yml'), '-f', str(out/'override.yml'), '--env-file', str(out/'stack.env'), '--profile', 'tools']

    def run(cmd, label, timeout=300):
        start = time.monotonic()
        result = subprocess.run(cmd, env=env, capture_output=True, timeout=timeout, text=True)
        (out/(label+'.log')).write_text(result.stdout + result.stderr)
        with (out/'commands.jsonl').open('a') as f: f.write(json.dumps({'argv': cmd, 'exit': result.returncode, 'elapsed_s':time.monotonic()-start, 'time':time.time()})+'\n')
        if result.returncode: raise RuntimeError(label+' failed; inspect sanitized command/log before sharing')
        print(label+': PASS', flush=True)
        return result.stdout

    def inspect():
        x = json.loads(subprocess.check_output(['docker','inspect',PROJECT+'-postgres-1']))[0]
        assert x['Config']['Labels']['com.docker.compose.project']==PROJECT
        assert any(m.get('Name')==PROJECT+'_postgres-data' for m in x['Mounts'])
        return x

    def protected():
        ids = subprocess.check_output(['docker','ps','-aq'],text=True).split()
        rows = json.loads(subprocess.check_output(['docker','inspect',*ids]))
        return {r['Id']:{'name':r['Name'],'image':r['Image'],'started':r['State']['StartedAt'],'status':r['State']['Status'],'mounts':r['Mounts'],'networks':sorted(r['NetworkSettings']['Networks'])} for r in rows if r['Config'].get('Labels',{}).get('com.docker.compose.project')!=PROJECT and r['Config'].get('Labels',{}).get('nesting.perf')!='66ad3d2'}

    if a.action=='prepare':
        assert not subprocess.check_output(['docker','ps','-aq','--filter','label=com.docker.compose.project='+PROJECT]).strip()
        assert not subprocess.check_output(['docker','volume','ls','-q','--filter','label=com.docker.compose.project='+PROJECT]).strip()
        assert not subprocess.check_output(['docker','network','ls','-q','--filter','label=com.docker.compose.project='+PROJECT]).strip()
        for port in [15440,18080,18082]:
            with socket.socket() as s:s.bind(('127.0.0.1',port))
        password='perf-only:@/#%$+?='+secrets.token_hex(16)
        (out/'stack.env').write_text("STACK_DB_NAME=nesting_test\nSTACK_DB_USER=nesting_lab\nSTACK_DB_PASSWORD='"+password+"'\nSTACK_UI_PORT=18080\nSTACK_BROWSER_ORIGIN=http://localhost:18080\nSTACK_JWT_ACCESS_SECRET="+secrets.token_hex(32)+"\nSTACK_JWT_REFRESH_SECRET="+secrets.token_hex(32)+'\n')
        (out/'test-dsn').write_text('postgres://nesting_lab:'+quote(password,safe='')+'@127.0.0.1:15440/nesting_test?sslmode=disable')
        for name in ['stack.env','test-dsn']:(out/name).chmod(0o600)
        (out/'override.yml').write_text('''services:
  postgres:
    ports: ['127.0.0.1:15440:5432']
    memswap_limit: 512m
    command: [postgres, -c, shared_preload_libraries=pg_stat_statements]
  api:
    ports: ['127.0.0.1:18082:8082']
    memswap_limit: 1g
    environment:
      GOMAXPROCS: 2
      GOGC: 100
''')
        (out/'protected-before.json').write_text(json.dumps(protected()))
        (out/'env-before.sha256').write_text(hashlib.sha256((ROOT/'backend/.env').read_bytes()).hexdigest())
        environment={'head':subprocess.check_output(['git','rev-parse','HEAD'],cwd=ROOT,text=True).strip(),'branch':subprocess.check_output(['git','branch','-vv'],cwd=ROOT,text=True),'status_at_stack_prepare':subprocess.check_output(['git','status','--short'],cwd=ROOT,text=True),'utc':time.strftime('%Y-%m-%dT%H:%M:%SZ',time.gmtime()),'os':platform.platform(),'arch':platform.machine(),'cpu':subprocess.check_output(['lscpu'],text=True),'memory':Path('/proc/meminfo').read_text(),'loadavg':Path('/proc/loadavg').read_text(),'disk':subprocess.check_output(['df','-h',str(out)],text=True),'go':subprocess.check_output(['go','version'],text=True),'node':subprocess.check_output(['node','--version'],text=True),'docker':subprocess.check_output(['docker','version','--format','{{.Server.Version}}'],text=True),'compose':subprocess.check_output(['docker','compose','version'],text=True),'limits':{'native_api_cpu':2,'native_api_ram_bytes':1073741824,'native_api_swap_bytes':0,'gomaxprocs':2,'gomemlimit':'768MiB','gogc':100,'db_cpu':1,'db_ram_bytes':536870912,'workers':2,'queue':4,'production_deadline_s':120,'pure_diagnostic_deadline_s':40},'binary_sha256':hashlib.sha256((out/'nesting.test').read_bytes()).hexdigest(),'notes':'Shared host; CPU quotas, not dedicated cpusets. Native Go1.26 host-built static test executable; production API pinned Go1.25.7 image. Separate series.'}
        (out/'environment.json').write_text(json.dumps(environment,indent=2))
        print('Prepared own project and private synthetic configuration',flush=True)
    elif a.action=='build':run(compose+['build','api','migrate','frontend'],'stack-build')
    elif a.action=='start':
        run(compose+['up','-d','--wait','postgres'],'postgres-start')
        inspect()
        identity=run(compose+['exec','-T','postgres','psql','-X','-U','nesting_lab','-d','nesting_test','-Atqc','SELECT current_database(),current_user,current_schema(),inet_server_port(),postgis_version()'],'database-identity')
        # Unix socket identity has no server TCP port; confirm published mapping independently.
        assert identity.startswith('nesting_test|nesting_lab|public|')
        ports=inspect()['NetworkSettings']['Ports']['5432/tcp'];assert ports==[{'HostIp':'127.0.0.1','HostPort':'15440'}]
        run(compose+['exec','-T','postgres','psql','-X','-v','ON_ERROR_STOP=1','-U','nesting_lab','-d','nesting_test','-c','CREATE EXTENSION pg_stat_statements'],'own-statements-extension')
        run(compose+['run','--rm','--no-deps','migrate','check'],'migrate-check')
        run(compose+['run','--rm','--no-deps','migrate','up'],'migrate-up')
    elif a.action=='api':run(compose+['up','-d','--wait','api','frontend'],'production-stack-readiness')
    elif a.action=='idle':run(compose+['stop','frontend','api'],'owned-services-idle')
    elif a.action=='cleanup':
        inspect()
        v=json.loads(subprocess.check_output(['docker','volume','inspect',PROJECT+'_postgres-data']))[0]
        assert v['Labels']['com.docker.compose.project']==PROJECT
        run(compose+['down','--volumes'],'owned-cleanup')
        before=json.loads((out/'protected-before.json').read_text());after=protected()
        assert all(after.get(k)==v for k,v in before.items()),'Protected resources changed'
        assert hashlib.sha256((ROOT/'backend/.env').read_bytes()).hexdigest()==(out/'env-before.sha256').read_text()
        (out/'isolation.json').write_text(json.dumps({'protected_unchanged':True,'working_env_unchanged':True,'own_project_removed':True}))
        print('Protected resources and working env unchanged',flush=True)


if __name__=='__main__':main()
