#!/usr/bin/env python3
"""Strict provenance/pair gate and separate derived results. Never rewrites raw rows."""
import argparse
import collections
import csv
import json
from pathlib import Path
import statistics as stats
from optimization_9b import paired_gate, require, sha


def main():
    p=argparse.ArgumentParser(description=__doc__);p.add_argument('--dir',required=True,type=Path);a=p.parse_args();out=a.dir.resolve()
    plan=json.loads((out/'pairs.json').read_text());rows=[json.loads(l) for l in (out/'runs.jsonl').read_text().splitlines()]
    result=paired_gate(rows,[x['pair_id'] for x in plan]);byid={x['pair_id']:x for x in plan};groups=collections.defaultdict(list)
    versions={v:json.loads((out/(v+'.json')).read_text()) for v in ['A','B']}
    for r in rows:
        if r['phase']!='timing':continue
        job=byid[r['pair_id']]
        for field in ['seed','case','algorithm']:require(r[field]==job[field],'planned input changed')
        for field in ['source_hash','binary_sha','harness_hash','go_version','flags']:require(r[field]==versions[r['variant']][field],'unbound provenance')
        require(r['status']=='COMPLETED','noncompleted pair is not timing evidence')
        require(not r['oom_killed'],'OOM is not valid timing')
        require(r['actual_limits']=={'NanoCpus':2000000000,'Memory':1073741824,'MemorySwap':1073741824,'ReadonlyRootfs':True},'actual cgroup changed')
        require(r['cgroup_data'] is not None,'missing cgroup counters')
        groups[(r['case'],r['algorithm'])].append(r)
    metrics=['duration_ms','cpu_ms','total_alloc_bytes','allocs','gc_count','gc_pause_ns','rss_peak_kib','gc_heap_live_bytes']
    summary=[]
    for (case,algorithm),group in groups.items():
        require(len(group)==12,'at least six complete pairs per combination required')
        ar={r['pair_id']:r for r in group if r['variant']=='A'};br={r['pair_id']:r for r in group if r['variant']=='B'}
        require(len(ar)==len(br)==6,'exactly six pairs required')
        for pair in ar:
            for field in ['candidates','nfp_calls','cache_hits','cache_misses']:require(ar[pair][field]==br[pair][field],'algorithmic work/cache semantics changed')
        entry={'case':case,'algorithm':algorithm,'pairs':6}
        for metric in metrics:
            av=[r[metric] for r in ar.values()];bv=[r[metric] for r in br.values()]
            ratios=[br[k][metric]/ar[k][metric] for k in ar if ar[k][metric]!=0]
            entry[metric]={'A_median':stats.median(av),'A_min':min(av),'A_max':max(av),'B_median':stats.median(bv),'B_min':min(bv),'B_max':max(bv),'paired_ratio_median':stats.median(ratios) if ratios else None,'B_wins':sum(br[k][metric]<ar[k][metric] for k in ar)}
        entry['quality']=[{'seed':ar[k]['seed'],'metrics':ar[k]['quality']['metrics'],'fitness':ar[k]['quality']['fitness'],'exact_equal':True} for k in ar]
        summary.append(entry)
    meta=json.loads((out/'experiment.json').read_text());c=meta['criterion']
    target=[];guards=[]
    for s in summary:
        ratio=lambda key:s[key]['paired_ratio_median']
        rss_ok=ratio('rss_peak_kib')<=c['rss_max_ratio']
        wall=ratio('duration_ms')<=c['wall_median_max_ratio'] and s['duration_ms']['B_wins']>=c['direction_wins']
        alternative=ratio('total_alloc_bytes')<=c['alternative_alloc_ratio'] and ratio('cpu_ms')<=c['alternative_cpu_ratio'] and ratio('duration_ms')<=c['alternative_wall_max_ratio'] and s['cpu_ms']['B_wins']>=c['direction_wins']
        s['criterion_pass']=bool((wall or alternative) and rss_ok)
        if [s['case'],s['algorithm']] in meta['targets']:target.append(s)
        else:guards.append(s)
    sustained=[]
    for s in summary:
        matches=[r for r in result if (r['case'],r['algorithm'])==(s['case'],s['algorithm'])]
        if s['duration_ms']['paired_ratio_median']>1.05 and sum(r['wall_ratio']>1.05 for r in matches)>=5:sustained.append([s['case'],s['algorithm']])
    decision={'performance_criterion_pass':any(s['criterion_pass'] for s in target) and not sustained,'sustained_guard_or_target_regressions':sustained,'note':'Performance gate only. Acceptance additionally requires full differential, independent SQL, race, lifecycle, production A/B and final smoke.'}
    derived=out/'analysis';require(not derived.exists(),'do not overwrite derived analysis');derived.mkdir()
    (derived/'summary.json').write_text(json.dumps(summary,indent=2));(derived/'decision.json').write_text(json.dumps(decision,indent=2));(derived/'pairs.json').write_text(json.dumps(result,indent=2))
    with (derived/'summary.csv').open('w') as f:
        w=csv.writer(f);w.writerow(['case','algorithm','pairs','wall_A_ms','wall_B_ms','wall_paired_ratio','wins','cpu_ratio','alloc_ratio','rss_ratio','criterion_pass'])
        for s in summary:w.writerow([s['case'],s['algorithm'],6,s['duration_ms']['A_median'],s['duration_ms']['B_median'],s['duration_ms']['paired_ratio_median'],s['duration_ms']['B_wins'],s['cpu_ms']['paired_ratio_median'],s['total_alloc_bytes']['paired_ratio_median'],s['rss_peak_kib']['paired_ratio_median'],s['criterion_pass']])
    print(json.dumps(decision,indent=2));print((derived/'summary.csv').read_text())

if __name__=='__main__':main()
