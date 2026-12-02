#!/usr/bin/env python3
"""Fail-closed tests for the 9C scope without a Docker daemon."""
import hashlib
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import optimization_9b_production as production
import optimization_9b_scope as scope


class ScopeTests(unittest.TestCase):
    def test_split_production_artifacts_require_the_manifest_scope(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            artifacts = root/'ring'
            artifacts.mkdir()
            scope_dir = root/'first'
            (artifacts/'experiment.json').write_text(json.dumps({
                'stage': '9c', 'scope_dir': str(scope_dir),
            }))
            self.assertEqual(production.experiment_scope(artifacts, scope_dir), scope_dir)
            self.assertEqual(production.experiment_scope(artifacts, None), artifacts)
            with self.assertRaisesRegex(RuntimeError, 'does not match'):
                production.experiment_scope(artifacts, root/'another')

    def test_reserved_ports_are_disjoint(self):
        baseline = scope.scope_ports({'project': 'nesting9b-12345678'})
        current = scope.scope_ports({'project': 'nesting9c-12345678'})
        self.assertTrue(set(baseline.values()).isdisjoint(current.values()))
        self.assertTrue(set(current.values()).isdisjoint({5435, 5436}))
        with self.assertRaisesRegex(RuntimeError, 'invalid project'):
            scope.scope_stage({'project': 'nesting9c-not-safe'})

    def test_unlabeled_resource_collision_is_rejected(self):
        def fake_docker(*args):
            if args == ('volume', 'ls', '-q'):
                return 'nesting9c-12345678_postgres-data\n'
            return ''

        with patch.object(scope, 'docker', side_effect=fake_docker):
            with self.assertRaisesRegex(RuntimeError, 'name collision'):
                scope.check_scope_unused('nesting9c-12345678')

    def test_modified_input_stops_before_docker_inspection(self):
        with tempfile.TemporaryDirectory() as directory:
            artifacts = Path(directory)
            project = 'nesting9c-12345678'
            config = {'stack.env': 'private\n', 'override.yml': 'services: {}\n', 'test-dsn': 'synthetic'}
            for name, value in config.items():
                (artifacts/name).write_text(value)
            hashes = {name: hashlib.sha256(value.encode()).hexdigest() for name, value in config.items()}
            hashes['compose.local.yml'] = hashlib.sha256((scope.ROOT/'compose.local.yml').read_bytes()).hexdigest()
            options = {
                'project': project,
                'port': 15442,
                'volume': project+'_postgres-data',
                'network': project+'_local',
                'config_hashes': hashes,
            }
            scope.check_scope_config(artifacts, options)
            (artifacts/'scope.json').write_text(json.dumps(options))
            (artifacts/'override.yml').write_text('services: {postgres: {network_mode: host}}')
            with patch.object(scope, 'guard_protected'), patch.object(scope, 'docker') as docker:
                with self.assertRaisesRegex(RuntimeError, 'configuration changed'):
                    scope.owned(artifacts)
                docker.assert_not_called()

    def test_running_service_rejects_foreign_network(self):
        cid = 'a'*64
        meta = {'project': 'nesting9c-12345678', 'network': 'owned_local', 'network_id': 'owned'}
        row = {
            'Id': cid,
            'Name': '/nesting9c-12345678-api-1',
            'Config': {'Labels': {'com.docker.compose.project': meta['project']}},
            'Mounts': [],
            'NetworkSettings': {
                'Ports': {'8082/tcp': [{'HostIp': '127.0.0.1', 'HostPort': '18085'}]},
                'Networks': {'owned_local': {'NetworkID': 'foreign'}},
            },
        }
        with patch.object(production, 'docker', return_value=json.dumps([row])):
            with self.assertRaisesRegex(RuntimeError, 'network mismatch'):
                production.service_container(meta, 'api', cid)


if __name__ == '__main__':
    unittest.main()
