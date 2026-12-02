#!/usr/bin/env python3
"""Stage 9C plans and binary snapshots using the guarded 9B native runner."""
import argparse
import collections
from contextlib import ExitStack
import fcntl
import json
import os
from pathlib import Path
import shutil
import subprocess
import tarfile
import time
import uuid

from optimization_9b import ROOT, SEEDS, require, run_native, sha, shell, tree_hash

HEAD = '4448f264344a21500ed6c4fe4f471e75d34a1b7f'
FAST = ('baseline', 'nfp_greedy')
EVOLUTIONARY = ('genetic', 'simulated_annealing', 'hybrid')
ALGORITHMS = FAST + EVOLUTIONARY
TARGETS = [(case, algorithm) for case in ('simple_control', 'concave10') for algorithm in EVOLUTIONARY]
GUARDS = [(case, algorithm) for case in ('simple_control', 'radial12') for algorithm in FAST]
DIFFERENTIAL = ('mixed_polygons', 'constrained_space', 'holes10', 'occupied2_24', 'zero',
                'full', 'radial32', 'touch_shifted', 'angles36')
TEST_FILES = [
    'backend/internal/nesting/performance_baseline_test.go',
    'backend/internal/nesting/performance_optimization_9c_test.go',
    'backend/internal/nesting/performance_9c_probe_test.go',
]
RING_PRODUCTION = {
    'backend/internal/geometry/simplefeatures/mapper.go',
    'backend/internal/geometry/nfp/converter.go',
}
OBSERVER = 'backend/internal/nesting/performance_9c_probe_test.go'
LIMITS = {'cpu': 2, 'memory': 1073741824, 'swap': 0, 'gomaxprocs': 2,
          'gomemlimit': '768MiB', 'gogc': 100, 'diagnostic_s': 40, 'watchdog_s': 65}
DOCKER_LIMITS = {'NanoCpus': 2000000000, 'Memory': 1073741824, 'MemorySwap': 1073741824,
                 'ReadonlyRootfs': True}
CRITERIA = {'wall': .90, 'minimum_direction_wins': 5, 'pairs': 6, 'alloc': .90,
            'cpu': .95, 'alternative_wall': 1.0, 'rss': 1.05, 'guard_wall': 1.05,
            'guard_cpu': 1.05, 'guard_rss': 1.10}

def write_json(path, value):
    with path.open('x') as out:
        json.dump(value, out, indent=2)
        out.write('\n')

def read_json(path):
    return json.loads(path.read_text())

def metadata(scope):
    require(shell(['git', 'rev-parse', 'HEAD'], cwd=ROOT).stdout.strip() == HEAD, 'unexpected HEAD')
    from optimization_9b_scope import owned
    require(owned(scope)['project'].startswith('nesting9c-'), '9C requires a new 9C Docker scope')
    result = shell(['docker', 'image', 'inspect', 'alpine:3.22'])
    require(result.returncode == 0, 'pinned local base image missing')
    return {
        'id': uuid.uuid4().hex, 'head': HEAD, 'stage': '9c', 'started': time.time(),
        'budget_s': 5400, 'artifact_cap_bytes': 512 << 20, 'profile_cap_bytes': 128 << 20,
        'image': json.loads(result.stdout)[0]['Id'], 'go_version': shell(['go', 'version']).stdout.strip(),
        'flags': ['-trimpath', 'CGO_ENABLED=0', 'GOTOOLCHAIN=local'],
        'limits': LIMITS, 'targets': TARGETS, 'guards': GUARDS, 'criterion': CRITERIA,
        'guard_protocol': {'single': 1, 'block': 128, 'factory_cache': 'fresh on every operation',
                           'timing': 'AB/BA and fixed 6 seeds; primary guard is block',
                           'confirmation': 'at most one predeclared six-pair repeat for individual ambiguous guard'},
        'pilot_protocol': 'separate observation binary measures repeat sequences and memo peak; not timing',
        'matrix_note': 'mixed/constrained and wider geometry are differential, not timing claims',
        'cpuset': None, 'affinity': sorted(os.sched_getaffinity(0)),
    }

def import_baseline(out, origin, meta):
    require(out != origin and origin.is_dir(), 'use a fresh directory for ring-copy')
    previous = read_json(origin/'experiment.json')
    require(previous['stage'] == '9c' and previous['head'] == HEAD
            and previous.get('hypothesis', 'decode-memo') == 'decode-memo',
            'ring-copy requires the frozen decode experiment baseline')
    initial = read_json(origin/'analysis/decision.json')
    require(not initial['performance_pass'] and initial['timing_pairs'] == 84,
            'finish and reject the first independent experiment before ring-copy')
    for key in ('image', 'go_version', 'flags', 'limits', 'criterion', 'targets', 'guards'):
        require(previous[key] == json.loads(json.dumps(meta[key])), f'baseline configuration differs: {key}')
    window = read_json(origin/'resume-window.json')
    require(window['head'] == HEAD and window['origin_id'] == previous['id']
            and time.time() < window['deadline'], 'finite user continuation window expired')
    original = origin/'source-A'
    proof = read_json(origin/'A.json')
    require(proof['variant'] == 'A' and proof['mode'] == 'timing', 'invalid baseline proof')
    for key in ('go_version', 'flags'):
        require(proof[key] == meta[key], f'baseline compiler provenance differs: {key}')
    require(tree_hash(original/'backend') == proof['source_hash'], 'saved A source changed')
    require(sha(origin/'A.test') == proof['binary_sha'], 'saved A timing binary changed')
    archive = (origin/'head.tar').read_bytes()
    require(archive == subprocess.check_output(['git', 'archive', HEAD], cwd=ROOT), 'baseline archive is not exact HEAD')
    archive_path = out/'head.tar'
    if archive_path.exists():
        require(archive_path.read_bytes() == archive, 'new artifact archive differs from frozen HEAD')
    else:
        with archive_path.open('xb') as f:
            f.write(archive)
    shutil.copytree(original, out/'source-A')
    shutil.copy2(origin/'A.test', out/'A.test')
    write_json(out/'A.json', proof)
    meta.update({
        'hypothesis': 'ring-copy', 'deadline': window['deadline'], 'baseline_dir': str(origin),
        'baseline_archive_sha': sha(origin/'head.tar'), 'baseline_proof_sha': sha(origin/'A.json'),
        'pilot_protocol': 'A/B from clean timing binaries; physical geometry-work counters only',
    })

def permit_measurements(out, meta, action):
    now = time.time()
    resume = out/'resume-window.json'
    if resume.is_file():
        window = read_json(resume)
        require(window['origin_id'] == meta['id'] and window['head'] == HEAD,
                'resume window does not belong to this experiment')
        require(action in window['allowed_actions'], 'the resumed origin only permits missing profiles')
        return now < window['deadline']
    return now < meta.get('deadline', meta['started'] + meta['budget_s'])

def open_runner_lock(stack, directory):
    lock = stack.enter_context((directory/'runner.lock').open('a'))
    fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)

def changed_go_production():
    output = subprocess.check_output(['git', 'ls-files', '-z', '-m', '-o', '--exclude-standard'], cwd=ROOT)
    paths = sorted(set(os.fsdecode(path) for path in output.split(b'\0') if path))
    return [
        name for name in paths
        if name.startswith('backend/') and name.endswith('.go') and not name.endswith('_test.go')
    ]

def snapshot(out, variant, meta):
    dest = out / ('source-' + variant)
    require(not dest.exists(), f'snapshot {variant} already frozen')
    archive = (out/'head.tar').read_bytes()
    require(archive == subprocess.check_output(['git', 'archive', HEAD], cwd=ROOT), 'head.tar is not exact HEAD')
    with tarfile.open(out/'head.tar') as tar:
        tar.extractall(dest, filter='data')
    # B contains one worktree production delta; A always has HEAD production,
    # even when the candidate patch is already present in the checkout.
    files = list(TEST_FILES)
    if variant == 'B':
        production = changed_go_production()
        require(bool(production), 'B has no production changes')
        if meta.get('hypothesis') == 'ring-copy':
            require(set(production) <= RING_PRODUCTION, 'B must contain only the ring-copy production delta')
        files.extend(production)
        write_json(out/'experiment-production-files.json', production)
    for name in files:
        baseline = out/'source-A' if variant == 'B' and meta.get('hypothesis') == 'ring-copy' else ROOT
        source = (baseline if name in TEST_FILES else ROOT)/name
        target = dest/name
        require(source.is_file(), f'unsupported deleted candidate file: {name}')
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(source, target)
    if variant == 'B':
        for name in files:
            if name.endswith('_test.go'):
                require((out/'source-A'/name).is_file() and sha(dest/name) == sha(out/'source-A'/name),
                        f'test-only instrumentation differs: {name}')
    return dest

def build_binary(out, variant, mode, meta):
    source = out/('source-'+variant)
    backend = source/'backend'
    stem = variant + ('.probe' if mode == 'probe' else '')
    build = out/('overlay-'+stem)
    build.mkdir()
    replacements = {}
    def overlay(relative, transform):
        original = backend/relative
        replacement = build/original.name
        replacement.write_text(transform(original.read_text()))
        replacements[str(original)] = str(replacement)
    # NFP statistics already maintained by production, so timing incurs no
    # additional work inside the cache and still uses the concrete builder.
    overlay('internal/geometry/nfp/cache.go', lambda s: s + '''
func (c *CachedBuilder) Baseline9CCounters() (uint64, uint64) { return c.hits, c.misses }
''')
    if mode == 'probe':
        require((source/OBSERVER).is_file(), 'decode observation helper missing from source snapshot')
        def inject_decoder(contents):
            anchor = '\n) (DecodedChromosome, error) {\n'
            require(contents.count(anchor) == 1, 'decode observation anchor changed')
            return contents.replace(anchor, anchor+'\trecordBenchmarkDecode(ctx, chromosome)\n')
        overlay('internal/nesting/genetic_decoder.go', inject_decoder)
        if variant == 'B' and (backend/'internal/nesting/chromosome_decoder.go').is_file():
            def inject_memo(contents):
                hooks = (
                    ('\t\treturn decoded, nil\n', '\t\trecordBenchmarkMemoHit(ctx)\n', True),
                    ('\t\td.memo.store(entry, chromosome.Genes, decoded)\n',
                     '\t\trecordBenchmarkMemoBytes(ctx, d.memo.retainedBytes)\n', False),
                )
                for anchor, hook, before in hooks:
                    require(contents.count(anchor) == 1, 'memo observation anchor changed')
                    contents = contents.replace(anchor, hook+anchor if before else anchor+hook)
                return contents
            overlay('internal/nesting/chromosome_decoder.go', inject_memo)
    spec = build/'overlay.json'
    write_json(spec, {'Replace': replacements})
    binary = out/(stem+'.test')
    env = os.environ.copy()
    env.update(CGO_ENABLED='0', GOTOOLCHAIN='local', GOFLAGS='')
    args = ['go', 'test', '-trimpath', '-overlay', str(spec), '-c', '-o', str(binary), './internal/nesting']
    result = shell(args, cwd=backend, env=env)
    (build/'build.log').write_text(result.stdout+result.stderr)
    require(result.returncode == 0, f'{stem} compile failed: {build/"build.log"}')
    proof = {
        'variant': variant, 'source_hash': tree_hash(backend), 'binary_sha': sha(binary),
        'harness_hash': ''.join(sha(source/name) for name in TEST_FILES),
        'overlay_sha': {Path(k).name: sha(v) for k,v in replacements.items()},
        'go_version': meta['go_version'], 'flags': meta['flags'], 'build_argv': args, 'mode': mode,
    }
    write_json(out/(stem+'.json'), proof)
    print('Frozen', stem, proof['binary_sha'], flush=True)

def jobs(action, variant, confirm=None):
    if action == 'pilot':
        stages = [('simple_control', a) for a in ALGORITHMS] + [('concave10', 'genetic')]
        repetitions = [SEEDS[0]]
    elif action == 'timing':
        stages = TARGETS+GUARDS
        repetitions = SEEDS
    elif action == 'guard-confirmation':
        require(confirm is not None and tuple(confirm) in GUARDS, 'confirmation requires one planned short guard')
        stages = [tuple(confirm)]
        repetitions = SEEDS
    elif action == 'differential':
        stages = [(c, a) for c in DIFFERENTIAL for a in ALGORITHMS]
        repetitions = [SEEDS[1]]
    else:  # CPU and alloc_space profiles on the selected GA workload.
        require(variant is not None, 'profiles require --variant')
        stages = [('simple_control', 'genetic'), ('concave10', 'genetic')]
        repetitions = [SEEDS[0]]
    for repeat, seed in enumerate(repetitions):
        order = [variant] if variant else (['A', 'B'] if repeat%2 == 0 else ['B', 'A'])
        for case, algo in stages:
            blocks = (1,)
            if action == 'guard-confirmation':
                blocks = (128,)
            elif action == 'timing' and (case, algo) in GUARDS:
                blocks = (1, 128)
            for count in blocks:
                suffix = '-block' if count > 1 else ''
                yield {'pair_id': f'{action}-{case}-{algo}-{repeat}{suffix}',
                       'case': case, 'algorithm': algo, 'seed': seed, 'order': order,
                       'operations': count}

def load_rows(out):
    path = out/'runs.jsonl'
    return [json.loads(line) for line in path.read_text().splitlines()] if path.exists() else []

def prove_pair(pair, plan):
    require(len(pair) == 2 and [run['variant'] for run in pair] == plan['order'],
            'missing/duplicated/out-of-order pair')
    a, b = pair
    for field in ['phase', 'pair_id', 'input_hash', 'head', 'case', 'algorithm', 'seed', 'limits', 'image',
                  'flags', 'go_version', 'harness_hash', 'runner_hash', 'runner_common_hash',
                  'operations', 'actual_limits']:
        require(a[field] == b[field], f'pair mismatch: {plan["pair_id"]}/{field}')
    for field in ['pair_id', 'case', 'algorithm', 'seed', 'operations']:
        require(a[field] == plan[field], f'unplanned data: {plan["pair_id"]}/{field}')
    require(a['actual_limits'] == DOCKER_LIMITS, 'actual CPU/memory/swap limits differ')
    require(a['full_deterministic'] == b['full_deterministic'], f'full result changed: {plan["pair_id"]}')

def run_plan(out, meta, action, variant, confirm=None):
    scope = Path(meta.get('scope_dir', out))
    planfile = out/(action+('-'+variant if variant else '')+'-plan.json')
    plan = list(jobs(action, variant, confirm))
    if action == 'pilot' and not variant:
        plan = [dict(job, pair_id='paired-'+job['pair_id']) for job in plan]
    if planfile.exists():
        require(plan == read_json(planfile), 'existing plan changed')
    else:
        write_json(planfile, plan)
    runs = collections.defaultdict(list)
    for row in load_rows(out):
        # A-only and B-only profiles historically shared IDs. Treat each
        # variant's existing plan and rows as its independent checkpoint.
        if action == 'profiles' and row['variant'] != variant:
            continue
        runs[row['pair_id']].append(row)
    for job in plan:
        previous = runs[job['pair_id']]
        require([r['variant'] for r in previous] == job['order'][:len(previous)], 'checkpoint order changed')
        phase = 'profile' if action == 'profiles' else action
        for arm in job['order'][len(previous):]:
            require(permit_measurements(out, meta, action), 'measurement budget exhausted')
            artifact_roots = [out]
            if meta.get('baseline_dir'):
                artifact_roots.append(Path(meta['baseline_dir']))
            size = sum(p.stat().st_size for root in artifact_roots for p in root.rglob('*') if p.is_file())
            require(size < meta['artifact_cap_bytes'], 'artifact cap reached')
            profiles = out/'profiles'
            if profiles.is_dir():
                require(sum(p.stat().st_size for p in profiles.iterdir()) < meta['profile_cap_bytes'],
                        'profile cap reached')
            probe = action == 'pilot' and meta.get('hypothesis') != 'ring-copy'
            raw = run_native(out, meta, job['case'], job['algorithm'], job['seed'], arm, phase, job['pair_id'],
                             binary_stem=arm+'.probe' if probe else arm, mode9c=True, operations=job['operations'],
                             track_sequences=probe, runner=Path(__file__), scope_dir=scope)
            previous.append(raw)
        for row in previous:
            require(row['status'] == 'COMPLETED', f"failed/timeout sample {row['run_id']}: {row['status']}")
        if len(job['order']) == 2:
            prove_pair(previous, job)

def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--dir', type=Path, required=True)
    parser.add_argument('action', choices=['init','freeze','pilot','timing','differential','profiles','gate','guard-confirmation','resume'])
    parser.add_argument('--variant', choices=['A','B'])
    parser.add_argument('--guard', nargs=2, metavar=('CASE','ALGORITHM'))
    parser.add_argument('--hypothesis', choices=['decode-memo','ring-copy'], default='decode-memo')
    parser.add_argument('--baseline', type=Path)
    parser.add_argument('--scope-dir', type=Path)
    parser.add_argument('--active-before', type=int, help='conservative elapsed active seconds in the prior session')

    args = parser.parse_args()
    out = args.dir.resolve()
    with ExitStack() as stack:
        scope = args.scope_dir.resolve() if args.scope_dir else out
        open_runner_lock(stack, out)
        dest = out/'experiment.json'
        if args.action == 'init':
            require(not dest.exists(), 'do not reuse 9B or existing 9C experiment directory')
            if scope != out:
                open_runner_lock(stack, scope)
            meta = metadata(scope)
            meta.update(hypothesis=args.hypothesis, scope_dir=str(scope))
            if args.hypothesis == 'ring-copy':
                require(args.baseline is not None, 'ring-copy requires --baseline FIRST')
                import_baseline(out, args.baseline.resolve(), meta)
            write_json(dest, meta)
            return
        meta = read_json(dest)
        require(meta['head'] == HEAD and meta['stage'] == '9c', 'refuse non-9C artifact directory')
        scope = Path(meta.get('scope_dir',out))
        if scope != out:
            open_runner_lock(stack, scope)
        if args.action == 'resume':
            require(meta.get('hypothesis','decode-memo') == 'decode-memo'
                    and args.active_before is not None and 0 <= args.active_before < 5400,
                    'resume needs known prior active time on the original experiment')
            now = time.time()
            seconds = min(2700, 5400-args.active_before)
            write_json(out/'resume-window.json', {
                'head':HEAD,'origin_id':meta['id'],'started':now,'deadline':now+seconds,
                'active_before_s':args.active_before,'remaining_s':seconds,
                'allowed_actions':['profiles'],'reason':'explicit user continuation of stage 9C',
            })
            print(f'Finite 9C continuation window: {seconds} seconds', flush=True)
            return
        if args.action == 'freeze':
            require(args.variant is not None, 'freeze requires --variant')
            snapshot(out, args.variant, meta)
            build_binary(out, args.variant, 'timing', meta)
            if meta.get('hypothesis') != 'ring-copy':
                build_binary(out, args.variant, 'probe', meta)
        elif args.action == 'guard-confirmation':
            require(args.guard and not args.variant, 'confirmation takes --guard CASE ALGORITHM')
            initial = read_json(out/'analysis/decision.json')
            require(any((item['case'], item['algorithm']) == tuple(args.guard)
                        and item['operations'] == 128
                        for item in initial['guard_warnings']),
                    'confirmation requires an ambiguous initial block guard')
            run_plan(out, meta, args.action, None, args.guard)
            from summarize_optimization_9c import summarize_confirmation
            summarize_confirmation(out)
        elif args.action == 'gate':
            from summarize_optimization_9c import summarize
            summarize(out)
        else:
            require(args.action in ['pilot', 'profiles'] or args.variant is None, 'A/B phase requires both variants')
            run_plan(out, meta, args.action, args.variant)

if __name__ == '__main__':
    main()
