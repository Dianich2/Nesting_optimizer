"""Plan and report regressions without Docker or performance measurements."""
import json
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import patch

from optimization_9c import (
    DOCKER_LIMITS, GUARDS, HEAD, TARGETS, jobs, permit_measurements, prove_pair, run_plan,
)
from summarize_optimization_9c import stats

class PlanTests(unittest.TestCase):
    def test_timing_plan_keeps_six_balanced_pairs_and_preserves_cold_guards(self):
        plan = list(jobs('timing', None))
        groups = {}
        for pair in plan:
            key = pair['case'], pair['algorithm'], pair['operations']
            groups.setdefault(key, []).append(pair)
        self.assertEqual(len(plan), len({pair['pair_id'] for pair in plan}))
        self.assertEqual(set(groups), {(c,a,1) for c,a in TARGETS+GUARDS} | {(c,a,128) for c,a in GUARDS})
        for pairs in groups.values():
            self.assertEqual(len(pairs), 6)
            orders = {}
            for pair in pairs:
                orders.setdefault(pair['seed'], set()).add(tuple(pair['order']))
            self.assertEqual(len(orders), 3)
            self.assertTrue(all(v == {('A','B'),('B','A')} for v in orders.values()))

    def test_confirmation_is_one_guard_with_six_block_pairs(self):
        pairs = list(jobs('guard-confirmation', None, GUARDS[0]))
        self.assertEqual(len(pairs), 6)
        self.assertEqual({(p['case'],p['algorithm'],p['operations']) for p in pairs}, {(*GUARDS[0],128)})
        with self.assertRaises(RuntimeError):
            list(jobs('guard-confirmation', None, TARGETS[0]))

    def test_pair_gate_fails_closed_without_requiring_physical_work_equality(self):
        plan = next(jobs('timing', None))
        a = {key:plan[key] for key in ('pair_id','case','algorithm','seed','operations')}
        a.update(variant='A', phase='timing', input_hash='hash', head='head', limits={}, image='image',
                 flags=[], go_version='go', harness_hash='harness', runner_hash='runner',
                 runner_common_hash='common', actual_limits=DOCKER_LIMITS, full_deterministic='result',
                 candidates=100)
        b = dict(a, variant='B', candidates=10)
        prove_pair([a,b], plan)
        for key, value in [('seed', 0),('operations', 2),('input_hash','other'),('full_deterministic','other')]:
            with self.subTest(key=key), self.assertRaises(RuntimeError):
                prove_pair([a,dict(b,**{key:value})],plan)
        with self.assertRaises(RuntimeError):
            prove_pair([b,a],plan)

    def test_profiles_resume_preserves_existing_plan_and_only_counts_requested_variant(self):
        with TemporaryDirectory() as temporary:
            out = Path(temporary)
            plan = list(jobs('profiles', 'B'))
            saved = out/'profiles-B-plan.json'
            source = json.dumps(plan)
            saved.write_text(source)
            existing = [
                {'pair_id':job['pair_id'],'run_id':'A-'+job['pair_id'],'variant':'A','status':'COMPLETED'}
                for job in plan
            ]
            existing.append({'pair_id':plan[0]['pair_id'],'run_id':'B-1','variant':'B','status':'COMPLETED'})
            (out/'runs.jsonl').write_text(''.join(json.dumps(row)+'\n' for row in existing))
            metadata = {'id':'previous','started':0,'budget_s':5400,
                        'artifact_cap_bytes':1<<20,'profile_cap_bytes':1<<20}
            (out/'resume-window.json').write_text(json.dumps(
                {'origin_id':'previous','head':HEAD,'deadline':10010,'allowed_actions':['profiles']}
            ))
            with patch('optimization_9c.time.time',return_value=10000), \
                 patch('optimization_9c.run_native',return_value={'run_id':'B-2','status':'COMPLETED'}) as run:
                run_plan(out, metadata, 'profiles', 'B')
                run.assert_called_once()
                self.assertEqual(run.call_args.args[2],plan[1]['case'])
                self.assertEqual(run.call_args.args[5],'B')
                with self.assertRaises(RuntimeError):
                    permit_measurements(out,metadata,'timing')
            self.assertEqual(saved.read_text(),source)
            with patch('optimization_9c.time.time',return_value=10010):
                self.assertFalse(permit_measurements(out,metadata,'profiles'))

    def test_ratios_are_paired(self):
        pairs = [({'m':2}, {'m':1}), ({'m':4},{'m':3}), ({'m':100},{'m':10})]
        self.assertEqual(stats(pairs, 'm')['paired_ratio'], 0.5)

if __name__ == '__main__':
    unittest.main()
