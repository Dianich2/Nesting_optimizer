#!/usr/bin/env python3
"""Pure negative controls; no Docker daemon or database needed."""
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
import optimization_9b as bench
import optimization_9b_scope as scope

class Gates(unittest.TestCase):
    def test_pair_fail_closed(self):
        a={'phase':'timing','pair_id':'p','variant':'A','input_hash':'h','seed':1,'case':'c','algorithm':'a','limits':{},'go_version':'go','flags':[],'harness_hash':'hh','runner_hash':'rh','image':'immutable','head':bench.HEAD,'status':'COMPLETED','full_deterministic':'result','duration_ms':1,'cpu_ms':1,'total_alloc_bytes':1,'rss_peak_kib':1}
        b=dict(a,variant='B')
        self.assertEqual(len(bench.paired_gate([a,b],['p'])),1)
        for field in ['input_hash','seed','limits','go_version','flags','harness_hash','runner_hash','image','head','full_deterministic','status']:
            with self.subTest(field=field),self.assertRaises(RuntimeError):
                bench.paired_gate([a,dict(b,**{field:'corrupt'})],['p'])
        for rows,expected in [([a],['p']),([a,b,b],['p']),([a,b],['other'])]:
            with self.assertRaises(RuntimeError):bench.paired_gate(rows,expected)

    def test_explicit_require_under_optimization(self):
        with self.assertRaises(RuntimeError):scope.require(False,'refuse')
        with self.assertRaises(RuntimeError):bench.require(False,'refuse')

    def test_protected_change_blocks_before_owned_access(self):
        with tempfile.TemporaryDirectory() as d:
            out=Path(d);(out/'protected-before.json').write_text(json.dumps({'foreign':{'state':'running'}}))
            with patch.object(scope,'protected',return_value={}):
                with self.assertRaisesRegex(RuntimeError,'BEFORE action'):scope.owned(out)

    def test_foreign_scope_never_reaches_docker(self):
        with tempfile.TemporaryDirectory() as d:
            out=Path(d);(out/'scope.json').write_text(json.dumps({'project':'nesting_test_postgres'}))
            with patch.object(scope,'guard_protected'),patch.object(scope,'docker') as api:
                with self.assertRaisesRegex(RuntimeError,'invalid project'):scope.owned(out)
                api.assert_not_called()

    def test_wrong_address_label_and_mount_refused(self):
        import copy
        with tempfile.TemporaryDirectory() as d:
            out=Path(d);project='nesting9b-12345678'
            meta={'project':project,'container_id':'own-id','port':15441,'volume':project+'_postgres-data','network':project+'_local','network_id':'net-id'}
            (out/'scope.json').write_text(json.dumps(meta))
            (out/'test-dsn').write_text('postgres://nesting_lab:synthetic%3A%40%2F@127.0.0.1:15441/nesting_test?sslmode=disable')
            template={'Name':'/'+project+'-postgres-1','Config':{'Labels':{'com.docker.compose.project':project}},'Mounts':[{'Destination':'/var/lib/postgresql/data','Name':meta['volume']}],'NetworkSettings':{'Ports':{'5432/tcp':[{'HostIp':'127.0.0.1','HostPort':'15441'}]}}}
            active=copy.deepcopy(template)
            def api(*args):
                if args[0]=='inspect':return json.dumps([active])
                if args[0]=='volume':return json.dumps([{'Labels':{'com.docker.compose.project':project}}])
                if args[0]=='network':return json.dumps([{'Id':'net-id','Labels':{'com.docker.compose.project':project}}])
                if args[0]=='exec':return 'nesting_test|nesting_lab|public|3.4.2'
                raise RuntimeError('unexpected command')
            with patch.object(scope,'guard_protected'),patch.object(scope,'docker',side_effect=api):
                self.assertEqual(scope.owned(out),meta)
                active['Config']['Labels']['com.docker.compose.project']='foreign'
                with self.assertRaisesRegex(RuntimeError,'owner mismatch'):scope.owned(out)
                active=copy.deepcopy(template);active['Mounts'][0]['Name']='protected-volume'
                with self.assertRaisesRegex(RuntimeError,'volume mismatch'):scope.owned(out)
                active=copy.deepcopy(template);active['NetworkSettings']['Ports']['5432/tcp'][0]['HostPort']='5436'
                with self.assertRaisesRegex(RuntimeError,'address mismatch'):scope.owned(out)
                active=copy.deepcopy(template)
                (out/'test-dsn').write_text('postgres://nesting_lab:fake@127.0.0.1:5436/nesting_test?sslmode=disable')
                with self.assertRaisesRegex(RuntimeError,'DSN target mismatch'):scope.owned(out)
                (out/'test-dsn').write_text('http://nesting_lab:fake@127.0.0.1:15441/nesting_test?sslmode=disable')
                with self.assertRaisesRegex(RuntimeError,'DSN target mismatch'):scope.owned(out)

    def test_service_identity_uses_full_docker_ids(self):
        import optimization_9b_production as prod
        cid='a'*64
        with tempfile.TemporaryDirectory() as d:
            with patch.object(prod,'docker',side_effect=lambda *args:cid if '--no-trunc' in args else cid[:12]):
                self.assertEqual(prod.services(Path(d),{'project':'nesting9b-12345678','container_id':cid}),{})

    def test_synthetic_password_policy_and_uniqueness(self):
        from optimization_9b_production import synthetic_password
        a,b=synthetic_password(),synthetic_password()
        self.assertNotEqual(a,b)
        self.assertTrue(12<=len(a)<=72 and a.isascii())
        self.assertTrue(any(c.isupper() for c in a) and any(c.islower() for c in a))
        self.assertTrue(any(c.isdigit() for c in a) and any(not c.isalnum() for c in a))

if __name__=='__main__':unittest.main()
