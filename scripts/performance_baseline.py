#!/usr/bin/env python3
"""Opt-in cold native baseline. Requires a prebuilt static nesting test binary.

Every measurement has a fresh process, optimizer, RNG and production-sized cache.
Docker needs access; run sequentially. No production service or database touched.
"""
import argparse
import csv
import hashlib
import json
import os
from pathlib import Path
import subprocess
import time

ALGORITHMS = ['baseline', 'nfp_greedy', 'genetic', 'simulated_annealing', 'hybrid']
COMMON = ['simple_control', 'mixed_polygons', 'with_obstacle', 'constrained_space',
          'rect20', 'concave10', 'holes10', 'radial12', 'occupied2_24', 'zero']
SEEDS = [20261201, 20261202, 20261203]


def command(args, timeout=60):
    return subprocess.run(args, capture_output=True, text=True, timeout=timeout, check=False)


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--artifacts', type=Path, required=True)
    p.add_argument('--binary', type=Path, required=True)
    p.add_argument('--mode', choices=['manifest', 'pilot', 'repeat', 'heavy', 'profiles', 'profiles-cpu', 'repeat-slow'], required=True)
    p.add_argument('--budget-minutes', type=float, default=65)
    args = p.parse_args()
    out = args.artifacts.resolve()
    out.mkdir(parents=True, exist_ok=True)
    (out / 'raw').mkdir(exist_ok=True)
    (out / 'profiles').mkdir(exist_ok=True)
    image = json.loads(command(['docker', 'image', 'inspect', 'alpine:3.22']).stdout)[0]['Id']
    binary = args.binary.resolve()
    started = time.monotonic()
    origin_path = out / 'experiment_started'
    if not origin_path.exists(): origin_path.write_text(str(time.time()))
    remaining = max(0, 75*60 - (time.time()-float(origin_path.read_text())))
    deadline = started + min(args.budget_minutes * 60, remaining)
    sequence = len(list((out / 'raw').glob('*.log')))

    def run(case, algorithm, seed, phase, limit=40, profile=False, cpu_only=False):
        nonlocal sequence
        sequence += 1
        name = f'nesting-perf-66ad3d2-native-{os.getpid()}-{sequence}'
        identity = f'{sequence:04d}-{phase}-{case}-{algorithm}-{seed}'
        base = ['docker', 'run', '--pull=never', '--rm', '--name', name,
                '--label', 'nesting.perf=66ad3d2', '--network=none', '--cpus=2',
                '--memory=1g', '--memory-swap=1g', '--pids-limit=128', '--read-only',
                '--tmpfs', '/tmp:rw,noexec,nosuid,size=32m', '--user', f'{os.getuid()}:{os.getgid()}',
                '-v', f'{binary}:/bench:ro', '-v', f'{out}:/artifacts',
                '-e', 'GOMAXPROCS=2', '-e', 'GOMEMLIMIT=768MiB', '-e', 'GOGC=100',
                '-e', 'NESTING_BASELINE=1', '-e', f'BASELINE_CASE={case}',
                '-e', f'BASELINE_ALGORITHM={algorithm}', '-e', f'BASELINE_SEED={seed}',
                '-e', f'BASELINE_LIMIT={limit}']
        if cpu_only:
            base += ['-e', 'BASELINE_CPU_ONLY=1']
        if profile:
            base += ['-e', f'BASELINE_PROFILE=/artifacts/profiles/{identity}']
        pattern = '^TestPerformanceBaselineManifest$' if phase == 'manifest' else '^TestPerformanceBaselineRun$'
        cmd = base + [image, '/bench', '-test.run=' + pattern, '-test.v', f'-test.timeout={limit+15}s']
        with (out / 'commands.jsonl').open('a') as f:
            f.write(json.dumps({'argv': cmd, 'time': time.time()}) + '\n')
        row = dict(case=case, algorithm=algorithm, seed=seed, phase=phase, host_loadavg=os.getloadavg(),
                   profile='cpu2_mem1g_go126_cold', instrumented_profile=profile)
        process_begin = time.monotonic()
        try:
            result = command(cmd, limit + 25)
            text = result.stdout + result.stderr
            (out / 'raw' / (identity + '.log')).write_text(text)
            if phase == 'manifest':
                fixtures = [json.loads(x.split('BASELINE_FIXTURE ', 1)[1])
                            for x in text.splitlines() if 'BASELINE_FIXTURE ' in x]
                assert result.returncode == 0 and len(fixtures) >= 25
                for fixture in fixtures:
                    ps = [fixture['problem']['Surface']] + [x['Geometry'] for x in fixture['problem']['Patterns']] + (fixture['problem']['Obstacles'] or [])
                    fixture['total_vertices'] = sum(len(x['Exterior']['Points']) + sum(len(h['Points']) for h in x.get('Holes') or []) for x in ps)
                    fixture['total_holes'] = sum(len(x.get('Holes') or []) for x in ps)
                (out / 'fixtures_manifest.json').write_text(json.dumps(fixtures, indent=2))
                return
            records = [json.loads(x.split('BASELINE_RUN ', 1)[1]) for x in text.splitlines() if 'BASELINE_RUN ' in x]
            if records and result.returncode == 0:
                row.update(records[-1])
                corpus = row.pop('corpus', None)
                if corpus:
                    with (out / 'native_corpus.jsonl').open('a') as f:
                        f.write(json.dumps(corpus) + '\n')
                if row['status'] == 'ERROR':
                    row['status'] = 'COMPLEXITY' if any(s in row.get('error', '').lower() for s in ['budget', 'complexity', 'limit exceeded']) else 'INVALID'
            else:
                row.update(status='OOM' if result.returncode == 137 else 'INVALID' if '--- FAIL:' in text else 'INFRA_ERROR', exit=result.returncode)
        except subprocess.TimeoutExpired:
            # Never kill a container without verifying its own unique name and label.
            info = command(['docker', 'inspect', name])
            if info.returncode == 0:
                assert json.loads(info.stdout)[0]['Config']['Labels']['nesting.perf'] == '66ad3d2'
                command(['docker', 'rm', '-f', name])
            row.update(status='TIMEOUT', watchdog_s=limit + 25, optimize_elapsed_unknown=True)
        row['process_wall_ms'] = (time.monotonic()-process_begin)*1000
        with (out / 'native_runs.jsonl').open('a') as f:
            f.write(json.dumps(row) + '\n')
        print(f'{identity}: {row["status"]} {row.get("duration_ms", "")} ms', flush=True)
        return row

    if args.mode == 'manifest':
        run('', '', SEEDS[0], 'manifest')
    elif args.mode == 'pilot':
        for case in COMMON:
            for algorithm in ALGORITHMS:
                if time.monotonic() > deadline:
                    raise SystemExit('Bounded pilot budget exhausted; keep partial manifest')
                run(case, algorithm, SEEDS[0], 'pilot')
    elif args.mode == 'repeat':
        rows = [json.loads(x) for x in (out / 'native_runs.jsonl').read_text().splitlines()]
        pilot = {(r['case'], r['algorithm']): r for r in rows if r['phase'] == 'pilot'}
        # Alternate algorithms at each independent repetition, never re-use caches.
        for repeat in range(6):
            for case in COMMON:
                for algorithm in ALGORITHMS[repeat % 5:] + ALGORITHMS[:repeat % 5]:
                    r = pilot[case, algorithm]
                    fast = r['status'] == 'COMPLETED' and r['duration_ms'] < 8000
                    n = 6 if fast else 3
                    if repeat >= n:
                        continue
                    if time.monotonic() > deadline:
                        raise SystemExit('Bounded repeat budget exhausted; retain partial results')
                    run(case, algorithm, SEEDS[repeat % 3], f'repeat{repeat+1}')
    elif args.mode == 'repeat-slow':
        rows = [json.loads(x) for x in (out / 'native_runs.jsonl').read_text().splitlines()]
        for repeat in range(3,6):
            for case in COMMON:
                for algorithm in ALGORITHMS[repeat % 5:] + ALGORITHMS[:repeat % 5]:
                    seed=SEEDS[repeat % 3]
                    done=[r for r in rows if r['case']==case and r['algorithm']==algorithm and r['seed']==seed and r['phase'].startswith('repeat')]
                    if len(done)>=2:continue
                    if time.monotonic()>deadline:raise SystemExit('Bounded supplemental repeat budget exhausted')
                    row=run(case,algorithm,seed,f'repeat{repeat+1}-supplement')
                    rows.append(row)
    elif args.mode == 'heavy':
        fixtures = json.loads((out / 'fixtures_manifest.json').read_text())
        jobs = [(f['case'], a) for f in fixtures if f['case'] not in COMMON for a in ALGORITHMS[:2]]
        jobs += [('rect50', a) for a in ALGORITHMS[2:]]
        for case, algorithm in jobs:
            if time.monotonic() > deadline:
                raise SystemExit('Bounded heavy budget exhausted')
            r = run(case, algorithm, SEEDS[0], 'heavy-pilot', limit=3 if case == 'stress500' else 40)
            if r['status'] == 'COMPLETED' and r['duration_ms'] < 10000:
                for i in range(3):
                    run(case, algorithm, SEEDS[i], f'heavy-repeat{i+1}')
    elif args.mode in ['profiles', 'profiles-cpu']:
        for case, algorithm in [(c, a) for c in ['simple_control', 'concave10'] for a in ALGORITHMS] + [('occupied2_24', 'baseline'), ('occupied2_24', 'nfp_greedy')]:
            if time.monotonic() > deadline:
                raise SystemExit('Bounded profile budget exhausted')
            run(case, algorithm, SEEDS[0], 'cpu-profile' if args.mode=='profiles-cpu' else 'profile', profile=True, cpu_only=args.mode=='profiles-cpu')
    # Flat CSV keeps quality nested as JSON and missing metrics empty, never fabricated zeros.
    if (out / 'native_runs.jsonl').exists():
        rows = [json.loads(x) for x in (out / 'native_runs.jsonl').read_text().splitlines()]
        keys = sorted(set().union(*(r.keys() for r in rows)))
        with (out / 'native_runs.csv').open('w', newline='') as f:
            w = csv.DictWriter(f, fieldnames=keys); w.writeheader()
            w.writerows({k: json.dumps(v) if isinstance(v, (dict, list)) else v for k, v in r.items()} for r in rows)
    (out / ('completed-' + args.mode)).write_text(str(time.time()))


if __name__ == '__main__':
    main()
