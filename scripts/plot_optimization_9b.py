#!/usr/bin/env python3
"""Render standalone SVGs from the strict, derived 9B summary only."""
import argparse
import json
from pathlib import Path
from summarize_performance_baseline import line_svg
from optimization_9b import require

p=argparse.ArgumentParser(description=__doc__);p.add_argument('--dir',required=True,type=Path);a=p.parse_args();out=a.dir.resolve()
summary=json.loads((out/'analysis/summary.json').read_text());algs=['baseline','nfp_greedy','genetic','simulated_annealing','hybrid']
common={r['algorithm']:r for r in summary if r['case']=='simple_control'}
require(set(common)==set(algs),'all five common-fixture algorithms required')
charts=out/'charts';require(not charts.exists(),'do not overwrite charts');charts.mkdir()
label='1 Baseline; 2 NFP; 3 GA; 4 SA; 5 Hybrid'
for metric,title,y,scale,div in [('duration_ms','Native A/B Optimize time','milliseconds (log10)',True,1),('total_alloc_bytes','Native A/B total allocations','MiB per Optimize (log10); not RAM peak',True,2**20),('rss_peak_kib','Native A/B process MaxRSS','MiB; includes fixtures/runtime',False,1024)]:
    series=[(v,[(i+1,common[alg][metric][v+'_median']/div) for i,alg in enumerate(algs)]) for v in ['A','B']]
    line_svg(charts/(metric+'.svg'),title,label,y,series,scale,'simple_control; matched cold runs, six AB/BA pairs; full ranges in summary.csv; no tail quantiles')
series=[(v,[(i+1,common[alg]['quality'][0]['fitness']['UsedArea']) for i,alg in enumerate(algs)]) for v in ['A','B']]
line_svg(charts/'quality.svg','Native quality A/B (overlapping)',label,'used area, coordinate units squared',series,False,'All placed 6/6; all six full results equal per algorithm, including every coordinate/rotation/order and fitness')
print('Four SVG comparisons saved:',charts)
