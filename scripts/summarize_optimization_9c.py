#!/usr/bin/env python3
"""Verify frozen 9C pairs and report wall, CPU, allocations, heap and work."""
import collections
import csv
from pathlib import Path
import re
import statistics

from optimization_9b import require, sha
from optimization_9c import DOCKER_LIMITS, HEAD, load_rows, prove_pair, read_json, write_json

METRICS = (
    'duration_ms', 'optimize_total_ms', 'setup_ms', 'cpu_ms', 'total_alloc_bytes',
    'allocs', 'gc_count', 'gc_pause_ns', 'rss_peak_kib', 'gc_heap_live_bytes', 'cgroup_peak_bytes',
    'throttled_usec', 'candidates', 'nfp_calls', 'cache_hits', 'cache_misses',
)

def numeric(row):
    values = {key: row[key] for key in METRICS if key not in ('cgroup_peak_bytes', 'throttled_usec')}
    cgroup = row['cgroup_data']
    matches = {
        'cgroup_peak_bytes': re.search(r'^MEMORY_PEAK\n(\d+)$', cgroup, re.MULTILINE),
        'throttled_usec': re.search(r'^throttled_usec (\d+)$', cgroup, re.MULTILINE),
    }
    for key, match in matches.items():
        require(match is not None, f'missing cgroup measurement: {key}')
        values[key] = int(match.group(1))
    return values

def stats(pairs, metric):
    av = [a[metric] for a, _ in pairs]
    bv = [b[metric] for _, b in pairs]
    ratios = [b/a for a, b in zip(av, bv) if a > 0]
    return {
        'A_median': statistics.median(av), 'A_min': min(av), 'A_max': max(av),
        'B_median': statistics.median(bv), 'B_min': min(bv), 'B_max': max(bv),
        'paired_ratio': statistics.median(ratios) if ratios else None,
        'B_wins': sum(b<a for a,b in zip(av,bv)), 'ratios': ratios,
    }

def verify_planned_phase(out, rows, phase):
    planfile = out/(phase+'-plan.json')
    if not planfile.exists():
        return []
    plan = read_json(planfile)
    groups = collections.defaultdict(list)
    for row in rows:
        if row['phase'] == phase:
            if phase == 'pilot' and not row['pair_id'].startswith('paired-'):
                continue
            groups[row['pair_id']].append(row)
    require(set(groups) == {job['pair_id'] for job in plan}, f'missing/unplanned {phase} pairs')
    pairs = []
    for job in plan:
        pair = groups[job['pair_id']]
        require(all(r['status']=='COMPLETED' for r in pair), f'failed/timeout sample in {job["pair_id"]}')
        prove_pair(pair, job)
        a,b = sorted(pair, key=lambda row: row['variant'])
        pairs.append((a,b))
    return pairs

def summarize(out):
    manifest = read_json(out/'experiment.json')
    require(manifest['head'] == HEAD and manifest['stage'] == '9c', 'unexpected experiment')
    rows = load_rows(out)
    ids = {r['run_id'] for r in rows}
    require(len(ids)==len(rows),'duplicated run id')
    versions = {arm: read_json(out/(arm+'.json')) for arm in ['A','B']}
    for arm, proof in versions.items():
        require(sha(out/(arm+'.test')) == proof['binary_sha'], f'{arm} binary changed')
    groups = collections.defaultdict(list)
    raw = []
    timing = verify_planned_phase(out, rows, 'timing')
    require(bool(timing), 'timing not complete')
    for a,b in timing:
        for r in (a,b):
            proof = versions[r['variant']]
            require(r['head']==HEAD and r['actual_limits']==DOCKER_LIMITS and not r['oom_killed'],
                    f'invalid measurement resources: {r["run_id"]}')
            for field in ('source_hash','binary_sha','harness_hash','go_version','flags','overlay_sha','mode'):
                require(r[field] == proof[field], f'run provenance mismatch: {field}')
            require(r['mode']=='timing' and len(r['latencies_ms'])==r['operations'],
                    'instrumentation or operation count changed')
            raw.append({k:r[k] for k in ('run_id','pair_id','variant','case','algorithm','seed','operations',
                                        'status','input_hash','source_hash','binary_sha','host_loadavg')} | numeric(r))
        groups[(a['case'],a['algorithm'],a['operations'])].append((a,b))
    entries = []
    guard_warnings = []
    targets = manifest['targets']
    criteria = manifest['criterion']
    for (case, algorithm, count), pairs in groups.items():
        require(len(pairs) == criteria['pairs'], f'expected six pairs: {case}/{algorithm}/{count}')
        resources = [tuple(numeric(r) for r in pair) for pair in pairs]
        values = {metric: stats(resources, metric) for metric in METRICS}
        wall,cpu,allocation,rss = (values[key] for key in ('duration_ms','cpu_ms','total_alloc_bytes','rss_peak_kib'))
        target = [case,algorithm] in targets
        criterion_pass = target and rss['paired_ratio'] <= criteria['rss'] and (
            wall['paired_ratio'] <= criteria['wall'] and wall['B_wins'] >= criteria['minimum_direction_wins']
            or allocation['paired_ratio'] <= criteria['alloc'] and cpu['paired_ratio'] <= criteria['cpu']
            and cpu['B_wins'] >= criteria['minimum_direction_wins'] and wall['paired_ratio'] <= criteria['alternative_wall']
        )
        guard = count > 1 or target
        warnings = []
        for metric, threshold in ((wall,criteria['guard_wall']),(cpu,criteria['guard_cpu']),(rss,criteria['guard_rss'])):
            ratio = metric['paired_ratio']
            if ratio is not None and ratio > threshold:
                worse = sum(x>1.0 for x in metric['ratios'])
                if guard or worse >= criteria['minimum_direction_wins']:
                    warnings.append({'ratio':ratio,'threshold':threshold,'pairs_worse':worse,
                                     'metric': next(key for key, value in values.items() if value is metric)})
        if warnings:
            guard_warnings.append({'case':case,'algorithm':algorithm,'operations':count,'warnings':warnings})
        entries.append({'case':case,'algorithm':algorithm,'operations':count,'pairs':len(pairs),
                        'criterion_pass':criterion_pass,'metrics':values,'quality':[
                            {'seed':a['seed'],'metrics':a['quality']['metrics'],
                             'fitness':a['quality']['fitness'],'exact_equal':True} for a,b in pairs
                        ]})
    differential = verify_planned_phase(out, rows, 'differential')
    pilot = verify_planned_phase(out, rows, 'pilot')
    pilot_report = [
        {'case':a['case'],'algorithm':a['algorithm'],'seed':a['seed'],
         'A':a['decode_observation'],'B':b['decode_observation']} for a,b in pilot
    ]
    decision = {
        'performance_pass': any(entry['criterion_pass'] for entry in entries) and not guard_warnings,
        'all_target_algorithms_measured': len({e['algorithm'] for e in entries if [e['case'],e['algorithm']] in targets})==3,
        'guard_warnings':guard_warnings,'timing_pairs':len(timing),'differential_pairs':len(differential),
        'pilot_pairs':len(pilot),'note':'Production acceptance also requires deterministic matrix, SQL oracle and final verification.',
    }
    dest = out/'analysis'
    if dest.exists() and differential:
        dest = out/'analysis-final'
    dest.mkdir()
    write_json(dest/'summary.json', entries)
    write_json(dest/'decision.json', decision)
    write_json(dest/'pilot-decode.json', pilot_report)
    with (dest/'timing-raw.csv').open('x') as table:
        writer=csv.DictWriter(table, fieldnames=list(raw[0]))
        writer.writeheader()
        writer.writerows(raw)
    with (dest/'summary.csv').open('x') as table:
        writer=csv.writer(table)
        columns=('duration_ms','cpu_ms','total_alloc_bytes','allocs','gc_count','rss_peak_kib','cgroup_peak_bytes',
                 'candidates','nfp_calls','cache_hits','cache_misses')
        writer.writerow(['case','algorithm','block_operations','pairs','target_pass','wall_wins', *[
            prefix+'_'+metric for metric in columns for prefix in ('A_median','B_median','paired_ratio')
        ]])
        for e in entries:
            writer.writerow([e['case'],e['algorithm'],e['operations'],e['pairs'],e['criterion_pass'],
                             e['metrics']['duration_ms']['B_wins'], *[
                 e['metrics'][m][p] for m in columns for p in ('A_median','B_median','paired_ratio')
            ]])
    print(decision)


def summarize_confirmation(out):
    initial = read_json(out/'analysis/decision.json')
    manifest = read_json(out/'experiment.json')
    plan = read_json(out/'guard-confirmation-plan.json')
    pairs = verify_planned_phase(out, load_rows(out), 'guard-confirmation')
    require(len(pairs) == 6 and len({(a['case'],a['algorithm']) for a,b in pairs}) == 1,
            'exactly one six-pair short guard confirmation permitted')
    summary = {k:stats([tuple(numeric(r) for r in pair) for pair in pairs], k) for k in METRICS}
    thresholds = {'duration_ms':manifest['criterion']['guard_wall'],
                  'cpu_ms':manifest['criterion']['guard_cpu'],
                  'rss_peak_kib':manifest['criterion']['guard_rss']}
    warnings = {k:summary[k]['paired_ratio'] for k,limit in thresholds.items()
                if summary[k]['paired_ratio'] > limit}
    initial_blocks = [
        item for item in initial['guard_warnings']
        if (item['case'],item['algorithm'],item['operations']) ==
           (plan[0]['case'],plan[0]['algorithm'],128)
    ]
    sustained = any(w['pairs_worse'] >= 5 for item in initial_blocks for w in item['warnings'])
    decision = {'case':plan[0]['case'],'algorithm':plan[0]['algorithm'],'operations':128,'pairs':6,
                'warnings':warnings, 'initial_sustained_warning':sustained,
                'resolved':not warnings and not sustained,
                'metrics':summary}
    write_json(out/'guard-confirmation-analysis.json', decision)
    print({k:v for k,v in decision.items() if k != 'metrics'})
