# Performance baseline 66ad3d2 — этап 9A

Дата измерений: 01.12.2026. Production-реализации не оптимизировались. HEAD `66ad3d2b5a97ddc69411e0d7133a6d1ae0aca0a0`, ветка `wip/geometry-editor-v2`; локальный upstream `origin/wip/geometry-editor-v2` указывал на тот же HEAD. В начале запроса дерево было чистым. Архив исходного HEAD сохранён вне Git. Commit/push/reset/clean не выполнялись.

## Стенд и область выводов

AMD Ryzen 9 9950X, 16 cores / 32 threads; Linux x86_64, 59 GiB RAM. Точная OS/kernel, lscpu, память, диск, версии и SHA бинарников — в [environment.json](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/environment.json). На общем хосте loadavg был около 34–35 при 32 logical CPU; CPU не выделены эксклюзивно. Это воспроизводимый профиль на занятом хосте, не оценка SLA или универсальной мощности оборудования.

Native: статический test binary, Go 1.26.2, CGO=0; отдельный процесс/контейнер без сети на каждый запуск, CPU quota=2, GOMAXPROCS=2, memory=1 GiB, memory+swap=1 GiB (дополнительный swap=0), GOMEMLIMIT=768MiB, GOGC=100. DB — собственный PostGIS PostgreSQL16.4/PostGIS3.4, CPU1/512MiB без дополнительного swap. Production API собран штатным Dockerfile на Go1.25.7 и работает с CPU2/1GiB, GOMAXPROCS2, GOMEMLIMIT768MiB, GOGC100, workers2/queue4, pool25/idle10. Разница Go-компилятора отмечена: абсолютное время native и HTTP не вычитается для оценки стадий.

Новый project `nesting-perf-66ad3d2`, новый volume/network, DB `nesting_test`, роль `nesting_lab`, внешний адрес 127.0.0.1:15440; API 18082, nginx 18080. До fixture-записей проверялись identity, PostGIS, собственные labels/mounts и адрес. Рабочие 5435, общий тестовый5436 и прежние audit-схемы не использовались. DB имеет собственный pg_stat_statements preload/extension; это диагностический override отдельного стенда, без изменения Compose defaults. Глобальные статистики не сбрасывались.

## Методика native

Переиспользованы четыре `benchmarkProblems`, RNG и test-only trace из существующей оснастки. Новый opt-in harness повторяет production factory: DefaultGeneticConfig (population30/generations50/elite2/tournament3/mutation0.2), DefaultAnnealingConfig (1/0.001/0.995/1000), DefaultCompactionConfig (4/0.1/0.0001), request-local NFP cache2048 entries/8MiB. Hybrid делит один cache между GA/SA, как production. RNG production не изменён: только test RNG seed20261201/20261202/20261203, SA=seed+1, Hybrid GA=seed и SA=seed+1.

Старый BenchmarkOptimizers создаёт optimizer до b.N и использует uncached builder; BenchmarkProductionNFPCacheHybrid вызывает helper с comparison-конфигами. Они изучены, их результаты не смешивались с новой production-config серией. BenchmarkOptimizersComparison и исторические preview-отчёты не являются baseline этого HEAD. Старый Bounds-патч не применялся.

Все 50 основных комбинаций (5 алгоритмов × 4 стандартных + 6 репрезентативных наборов) имеют pilot и **6 независимых cold измерений после pilot**. Для каждого из трёх seed выполнено по два замера: 150 пар, quality/fitness совпали. Были выполнены дополнительные повторы медленных случаев сохранённым исходным timing binary. Новые optimizer/cache и процесс на каждый замер; OS cache и инфраструктура после pilot прогреты. Это cold request cache, не обещание холодного CPU/диска.

Всего **522 native/диагностических запуска: 518 COMPLETED, 4 TIMEOUT**, включая 31 отдельный профильный запуск. Основная timing-таблица исключает pilot и профилирование; тяжёлые pilot-only случаи явно n=1. Вся матрица: 28 точных fixtures × 5 алгоритмов, 89 выполненных сочетаний, 51 SKIP по заранее ограниченной выборке тяжёлых уровней. Это не полный Cartesian product. [Manifest](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/workload_manifest.json), [точные входы/координаты/rotations/holes/hash](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/fixtures_manifest.json), [native_runs.csv](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/native_runs.csv), [полная таблица](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/native_table.md).

Время fixture/setup и валидации измеряется отдельно от Optimize. Контекст40s создаётся до GC/setup счётчиков, внешний watchdog65s; stress500 имеет отдельный предел3s. Production deadline120s (очередь/compute/final save) сохранён. Каждый timing — N=1, ns/op/B/op/allocs/op выведены из wall/TotalAlloc/Mallocs; нет автоматической калибровки b.N. Test-only NFP/candidate observers включены одинаково; их небольшой overhead отдельно не калибровался. Race и профилирование не использовались в timing.

TotalAlloc — сумма аллокаций, не пиковая RAM. MaxRSS — Linux getrusage KiB, снимок сразу после Optimize, максимум процесса с учётом fixture/runtime до этой точки. HeapAlloc включает неубранный мусор; ранняя метка heap_live_bytes нормализована в heap_alloc_bytes, исходные raw logs сохранены. gc_heap_live_bytes там, где снят, отражает live heap последнего GC. Heap peak не измерялся; отсутствующие метрики пустые/null. Профиль inuse после GC описывает свою точку удержания, не peak. Quality отсутствует у TIMEOUT. Native n=6 не используется для p95/p99 или доверительных интервалов.

## Результаты всех пяти алгоритмов

|Набор / алгоритм|n|Optimize, ms: median [min,max]|placed / requested|UsedArea median|TotalAlloc MiB median|
|---|---:|---|---|---:|---:|
|simple_control / baseline|6|5.422 [4.398,11.433]|6/6|4000.00|3.65|
|simple_control / nfp_greedy|6|4.650 [4.497,5.658]|6/6|4000.00|3.19|
|simple_control / genetic|6|1899.206 [1695.176,2120.116]|6/6|3000.00|1358.46|
|simple_control / simulated_annealing|6|1428.350 [1237.229,1470.137]|6/6|3000.00|950.64|
|simple_control / hybrid|6|3312.977 [3100.582,3440.131]|6/6|3000.00|2292.07|
|mixed_polygons / baseline|6|31.666 [28.895,33.313]|9/9|7700.00|20.97|
|mixed_polygons / nfp_greedy|6|42.566 [35.016,50.445]|9/9|6325.00|22.35|
|mixed_polygons / genetic|6|10070.657 [9423.144,15103.137]|9/9|5000.00|5422.00|
|mixed_polygons / simulated_annealing|6|14208.963 [13337.713,14987.816]|9/9|5000.00|6497.56|
|mixed_polygons / hybrid|6|26858.206 [25224.077,31696.573]|9/9|4875.00|12096.51|
|with_obstacle / baseline|6|20.968 [18.916,24.426]|6/6|4900.00|15.88|
|with_obstacle / nfp_greedy|6|34.111 [28.049,36.151]|6/6|5600.00|17.10|
|with_obstacle / genetic|6|4271.325 [4075.416,4391.079]|6/6|4800.00|2902.43|
|with_obstacle / simulated_annealing|6|3191.749 [3088.737,3356.643]|6/6|4800.00|2088.52|
|with_obstacle / hybrid|6|7253.628 [6923.161,7557.124]|6/6|4800.00|4922.70|
|constrained_space / baseline|6|33.294 [27.600,33.901]|8/11|4800.00|23.61|
|constrained_space / nfp_greedy|6|40.477 [36.716,45.396]|8/11|4800.00|22.88|
|constrained_space / genetic|6|10116.957 [9126.761,18269.451]|9/11|4800.00|5402.36|
|constrained_space / simulated_annealing|6|10056.148 [6389.502,10906.136]|8–9/11|4800.00|5082.04|
|constrained_space / hybrid|6|21214.570 [19519.695,32162.071]|9/11|4800.00|10840.72|

На `simple_control` все разместили6/6; GA/SA/Hybrid уменьшили UsedArea с4000 до3000 ценой секунд и гигабайтов суммарных аллокаций. На `constrained_space` requested=11: Baseline/NFP разместили8, GA/Hybrid9; SA зависит от seed. Нельзя объявить быстрый алгоритм универсально лучшим. UsedArea/UsedHeight — текущий objective в координатных единицах, utilization=новая placed_area / площадь поверхности за вычетом holes, без вычитания obstacles из знаменателя. В occupied результатах сохраняется это штатное определение.

![Native time](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/native-time.svg)
![Quality](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/native-quality.svg)

Расширенные входы: rectangles6/20/50/100, concave10/20, holes10/20, radial12/32/64 vertices, occupied2+24/100 и occupied50/100 новых, full/zero, narrow gap1e-5 с offset100000, angles2/4/12/36, stress500. Для высоких уровней Baseline/NFP измерены оба, GA/SA/Hybrid дополнительно на rect50. На rect100 Baseline median≈1.45s, NFP≈0.244s; на radial64 Baseline≈0.765s, NFP≈1.010s. Это разные классы работы и качества; speedup по TIMEOUT не вычислялся.

|Набор|Алгоритм|Предел s|Реальный Optimize ms|Статус|
|---|---|---:|---:|---|
|stress500|baseline|3|2997.930|TIMEOUT; quality=NULL|
|stress500|nfp_greedy|3|2996.035|TIMEOUT; quality=NULL|
|rect50|genetic|40|39996.993|TIMEOUT; quality=NULL|
|rect50|hybrid|40|39997.390|TIMEOUT; quality=NULL|

![Quantity scaling](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/scaling-count.svg)
![Contour scaling](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/scaling-vertices.svg)
![Rotation scaling](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/scaling-rotations.svg)
![Allocations](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/native-allocations.svg)
![CPU](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/native-cpu.svg)
![RSS](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/native-rss.svg)

## Профили и подтверждённые направления 9B

31 CPU + 31 heap профиль, CPU flat/cum, alloc_space/objects и inuse_space/objects top20; DOT callgraphs и Optimize-focused CPU срезы лежат в [profiles](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/profiles). Полные sample counts и источники сохранены. Детальный memory sampling4KiB заметно добавляет runtime.mProf_Malloc; поэтому CPU снят повторно отдельно с обычным sampling512KiB. Скорость по профилированным прогонам не оценивается. CPU — выборочные сэмплы, не точное время каждого вызова; cumulative доли перекрываются и не складываются. Для Baseline/NFP в коротких профилях100 cold Optimize; GA/SA/Hybrid по одному. Extra-профили включают fixture/validator; Optimize-focused срез отделяет их по стеку.

|Алгоритм|CPU-only профиль|CPU samples|
|---|---|---|
|baseline|[0509-cpu-profile-simple_control-baseline-20261201.cpu.pprof.cpu.cum.txt](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/profiles/0509-cpu-profile-simple_control-baseline-20261201.cpu.pprof.cpu.cum.txt)|Duration: 471.52ms, Total samples = 530ms (112.40%)|
|nfp_greedy|[0510-cpu-profile-simple_control-nfp_greedy-20261201.cpu.pprof.cpu.cum.txt](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/profiles/0510-cpu-profile-simple_control-nfp_greedy-20261201.cpu.pprof.cpu.cum.txt)|Duration: 505.98ms, Total samples = 550ms (108.70%)|
|genetic|[0511-cpu-profile-simple_control-genetic-20261201.cpu.pprof.cpu.cum.txt](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/profiles/0511-cpu-profile-simple_control-genetic-20261201.cpu.pprof.cpu.cum.txt)|Duration: 2.29s, Total samples = 2.27s (99.03%)|
|simulated_annealing|[0512-cpu-profile-simple_control-simulated_annealing-20261201.cpu.pprof.cpu.cum.txt](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/profiles/0512-cpu-profile-simple_control-simulated_annealing-20261201.cpu.pprof.cpu.cum.txt)|Duration: 1.36s, Total samples = 1.53s (112.45%)|
|hybrid|[0513-cpu-profile-simple_control-hybrid-20261201.cpu.pprof.cpu.cum.txt](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/profiles/0513-cpu-profile-simple_control-hybrid-20261201.cpu.pprof.cpu.cum.txt)|Duration: 3.74s, Total samples = 3.63s (97.17%)|

1. **Повторная строгая валидация/преобразования и аллокации**: [engine.go:21](../backend/internal/geometry/simplefeatures/engine.go#L21), [Transform:211](../backend/internal/geometry/simplefeatures/engine.go#L211), [choose_best_candidate.go:39](../backend/internal/nesting/choose_best_candidate.go#L39). CPU-only GA/simple: ValidatePolygon56.39% cum, Transform25.99%, mallocgc33.48% (перекрывающиеся); allocation profile: ValidatePolygon80.40% cum, rtree.bulkInsert39.39% flat. Повторяется на concave/occupied. Гипотеза — request-local подготовка неизменяемой геометрии/точных предикатов и сокращение повторной работы. Риск: потеря строгих проверок после transform, aliasing/races и память. Differential: те же seed/input, exact topology/PostGIS oracle, quantity/area/fitness, mutation/cancellation и cache limits. Принимать только воспроизводимый paired выигрыш без ухудшения инвариантов; откатить при любой геометрической/timeout/race регрессии. Отдельный Bounds-only рефакторинг данными не обоснован.
2. **Холодное построение NFP и union сложных контуров**: [union.go:18](../backend/internal/geometry/nfp/union.go#L18), [triangulator.go:71](../backend/internal/geometry/nfp/triangulator.go#L71). CPU-only radial64/NFP: BuildExternal65.42% cum, UnionMany64.49% от1.07s CPU samples; подтверждается масштабированием12→32→64 vertices. Гипотеза — уменьшить точную промежуточную работу/decomposition/union в пределах запроса. Риск: holes, orientation, precision и complexity/cancellation budgets. Differential: внешняя область NFP/контакты/holes/degenerate corpus, строгий oracle, те же исходы и пределы памяти. Не менять cache policy или точность ради цифры. Сложность части работы закономерна, это не доказанный дефект библиотеки.
3. **Полный эволюционный поиск при доказанно невозможном размещении**: [genetic_optimizer.go:149](../backend/internal/nesting/genetic_optimizer.go#L149), [genetic_decoder.go:16](../backend/internal/nesting/genetic_decoder.go#L16). На zero GA median≈2.25s/1657MiB TotalAlloc против <1ms Baseline/NFP, везде placed0. CPU-only zero/GA: evaluatePopulation/decode82.04% cum, chooseBestCandidate77.55%, 2.45s samples. Гипотеза — безопасный достаточный сертификат невозможности для ограниченных классов входов; не эвристический отказ по приблизительному bbox. Риск: ложный zero при других rotations/holes/order, изменение RNG/cancellation/complexity семантики. Differential: близкие feasible/infeasible случаи, все углы, requested=placed+unplaced, тот же fitness и сохранение завершённых/отменённых исходов. Общий shortcut без доказательства не принимать.

Это предложения, production-патчей нет. Протокол9B: сохранить этот HEAD+архив/бинарники, зафиксировать один минимальный патч и ту же Go-версию на каждой сравнимой серии; pilot, затем минимум6 независимых чередующихся пар AB/BA на тех же fixtures/seed/квотах/cache state. Сравнить median/диапазон, CPU/alloc/RSS и качество каждого seed; отдельно cancellation, 409/503, idempotency, SQL/worker и race. Процент ускорения заранее не обещается; снижение requested/placed или ухудшение fitness требует отдельного решения. Rollback — обратный минимальный patch, не reset рабочего дерева.

## Production HTTP и нагрузка

Штатные Go1.25.7 API + nginx, настоящие JWT/session/ownership, native registry, реальные транзакции. 45 direct cases: пять алгоритмов × simple/concave-hole × empty/occupied × keepfalse/true + пять zero. Ещё10 matched inputs через nginx. Каждый результат сверялся с SQL placements/history/operations, replay и независимым PostGIS покрытием/пересечениями. Два владельца, manual placement/delete, status/history во время native работы, cancel, одинаковый UUID (одна история), stale409 проверены. Счётчик ровно одного Optimize подтверждён также штатными process/idempotency тестами; production API диагностического счётчика не публикует.

Всего **9665 production-stack HTTP requests**, включая setup и сохранённый ошибочный pilot; auxiliary worker HTTP ниже отдельный. По итогам основного workload: operations1611/history1611, completed1599, failed12 (10 overload + cancel + stale), running0, placements314. Неуспешная история не имеет фиктивных success metrics; связи и геометрия после drain проверены.

|Серия|Клиенты|Предложено|200 / 503|Время s|Completed/s|
|---|---:|---:|---|---:|---:|
|native-c1|1|2|2 / 0|2.931|0.68|
|native-c2|2|4|4 / 0|4.973|0.80|
|native-c4|4|8|8 / 0|9.472|0.84|
|native-c8|8|16|6 / 10|8.118|0.74|
|read-c16|16|600|600 / 0|1.380|434.87|
|read-c32|32|600|600 / 0|1.811|331.39|
|read-c64|64|600|600 / 0|1.401|428.13|
|soak|4|7587|7587 / 0|300.138|25.28|

Native точки — один короткий closed-loop burst по две задачи на клиент, SA/6 parts. Read-heavy — равные доли history/status/replay,600 запросов на точку, не длинная capacity-серия; GET истории относится к короткой странице. p99 этих burst-точек не оценивается. Warm-up — setup/одиночная матрица до нагрузки. Стандартные настройки workers2/queue4 не увеличивались. 503 при8 клиентах ожидаемы; за ними не скрыты network/500 errors. Два активных production API — SKIP: ограниченный бюджет; stage18 smoke отдельно стартует два test-процесса, активен один.

Steady-state: 4 clients,150ms think time, **7587 запросов за300.138s**,25.28req/s, все200. Каждая группа имеет≥1516 образцов; nearest-rank p95/p99 допустимы только как описательные значения этого опыта. CPU/RSS и pg_stat_activity/WAL сняты отдельными контрольными точками. Сэмплирование не доказывает отсутствие очень коротких ожиданий/пиков.

|HTTP класс, steady-state|n|p50 ms|p95 ms|p99 ms|
|---|---:|---:|---:|---:|
|POST native|1519|16.452|40.968|59.080|
|GET placements|1516|3.295|10.109|11.716|
|GET history|1518|3.723|12.738|14.559|
|GET status|1516|3.643|12.568|14.438|
|POST replay|1518|4.260|13.610|16.571|

![HTTP latency](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/http-latency.svg)
![Native load](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/load-native.svg)
![Read load](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/load-read.svg)

HTTP включает connection/server/response/client decode, но не fixture SQL. Compute duration_ms в истории — только интервал Optimize из run.go:281–311, до result validation и final transaction. Snapshot/limiter/validation/final save/serialization не инструментировались раздельно в production; их отдельные стоимости не выведены из разности несопоставимых таймеров. Pool/heap/goroutines доступны в явно подписанном test API stage18/worker, не через новые production endpoints. Proxy серия n=1 на вход, production RNG не подменялся — это функциональная/диагностическая пара, не точная оценка proxy overhead.

## История, SQL и worker

OperationalGrowth — отдельная **gated Baseline fixture**, не скорость production native optimizer:5000 commits +100 искусственно просроченных lease за≈69s; checkpoints100/1000/5000. На5000 операций response logical JSON2547973bytes, stored JSON3796212bytes, relation6086656bytes, indexes917504bytes; pool wait0, oldest/newest replay сохранены, running0, goroutines3→5 (тестовый предел утечек соблюдён). Поле legacy log actual_native_optimize_calls=5000 относится к gate/delegate и не выдаётся за registry-native benchmark. [growth.csv](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/growth.csv).

![Growth](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/growth.svg)

Worker-инфраструктура: по200 terminal results +20 просроченных lease на вариант, синтетическое compressible payload64KiB, искусственно finished_at31days. Off: expired0/purged0; on: expired20/purged200, expiry batch9.13ms, compaction100 rows12.96ms +100 rows5.18ms. Logical JSON13213674→11240bytes, stored254375→12080bytes, **relation712704→712704bytes**. История/placements побайтно не изменились; UUID защищены,410/409 и отсутствие recompute проверены; disabled backlog после измерения завершён expiry. Пара1000 SQL reads — отдельные значения в maintenance.csv; n=1 опыт на режим, без вывода об универсальном проценте выигрыша.

![Compaction](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/compaction.svg)

Дополнительно штатный worker on/off проверен на реальном **native HTTP в test executable**, четыре клиента, по500 gated подготовленных старых receipts,1000 измеренных запросов на режим (100 native POST +900 GET). Старт worker синхронизирован только test-only loopback control. Defaults worker сохранены; child pool8/GOMEM384MiB и aggregate parent+child CPU2/1GiB отличаются от production pool25/768MiB. Все запросы200; старый UUID даёт410 при включённом worker, fingerprint conflict409; history/operation links, placements и drain проверены. Это отдельная серия, её абсолютные latency с production таблицей не смешиваются; один опыт на вариант, возможны шум и краткий эффект initial backlog.

|Worker|HTTP класс|n|p50 ms|p95 ms|max ms|
|---|---|---:|---:|---:|---:|
|False|POST native|100|29.049|67.568|88.043|
|False|GET status|300|2.766|7.222|47.048|
|False|GET placements|300|1.718|4.537|8.375|
|False|GET history|300|3.439|9.834|21.879|
|True|POST native|100|25.953|73.526|133.160|
|True|GET status|300|2.496|10.158|50.350|
|True|GET placements|300|1.825|6.025|47.389|
|True|GET history|300|3.253|9.316|48.805|

![Worker HTTP](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/worker-http.svg)

SQL: [cold plans](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/plans), [warm plans](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/plans_warm), [sql_metrics.csv](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/sql_metrics.csv), [sql_metrics_warm.csv](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201/sql_metrics_warm.csv). Для каждого запроса — новый backend; warm вариант исполняет warm-up в том же backend с rollback-to-savepoint. Cold ST_AsBinary snapshot≈6.6ms, warm≈0.05ms: это эффект инициализации backend, не доказательство необходимости нового индекса. EXPLAIN execution исключает connect/pool/network/COMMIT. Root aggregate rows=1 у expire/compact — счётчик результата, CTE ActualRows=100 видны в полных JSON. Expiry планы используют100 новых UUID/history внутри rollback transaction; compaction backlog —200 известных eligible receipts в собственной disabled-схеме. Никаких terminal UUID не переиспользовано/удалено. Даже rollback EXPLAIN может расходовать sequence значения и оставлять физические MVCC следы, поэтому он выполнялся только на disposable данных.

|Warm SQL / EXPLAIN ANALYZE|Execution ms|Rows корневого узла|Buffers hit/read|
|---|---:|---:|---|
|surface_snapshot|0.046|1|5/0|
|patterns_source|0.044|1|4/0|
|placements_collision|0.078|2|16/0|
|uuid_lookup|0.011|1|3/0|
|history_offset0|0.051|1|8/0|
|history_offset1000|0.056|0|8/0|
|expiry_scoped|4.788|1|1243/0|
|expiry_global|4.665|1|1247/0|
|compaction|0.501|1|315/0|
|placement_insert|0.206|1|13/0|
|growth_history_offset0|0.098|20|8/0|
|growth_history_offset1000|0.9|20|69/0|
|growth_history_offset4980|5.544|20|281/0|
|worker_backlog_compaction|1.021|1|1042/1|

History offset0/1000/4980 на5100 строках возвращает20 записей; наблюдается рост server execution0.098→5.544ms. Это n=1 план на точку, не HTTP p99. Index/seq scan, buffers и actual rows сохранены; seq scan маленьких fixtures сам по себе не дефект. WAL — собственный кластер с известными workloads, не per-request. pg_stat_statements и relation sizes включают подписанные этапы, не сбрасывались. VACUUM FULL/новые индексы/SQL правки не выполнялись.

## Качество, проверки и промежуточные ошибки

Go validator: rotations, quantities, original geometry hash, valid coverage/interiors, source/transformed area, metrics и fitness. **Независимый PostGIS oracle:518 результатов, включая нулевые, и контрольные outside/identical/touch случаи**; все прошли. До добавления последнего zero-профиля oracle проверил517 результатов/6105 polygons; итоговый проход охватил весь финальный corpus. Для production HTTP — выборочный oracle55 cases и полный persisted-layout oracle после нагрузки. Fixture/oracle время не включалось в чистый Optimize.

- Полный `go test -json -count=1 -timeout=8m ./...`: **245 root tests +671 subtests PASS**,32 gated/helper SKIP. PostGIS стандартная регрессия реально выполнена: **42 tests +57 subtests PASS**, не исторические цифры.
- Целевой `-race` nesting/integration: **18 root +38 subtests PASS**, включая новую оснастку и worker HTTP. Race отдельно от timing.
- Build/vet/golangci-lint PASS,0 issues; gofmt, Python py_compile, git diff --check PASS.
- Stage18 extended smoke native test API PASS,10.13s; pool/limiter/heap/goroutines diagnostics в stage18.log. Архивные retained-schema audits, рестарт PG и большие soak не запускались.
- Full browser E2E SKIP: UI не изменялся; никакие исторические74/27/2 теста не выдаются за новый результат.
- **Сохранённые промежуточные FAIL новой оснастки**: неправильный DELETE URL ручного placement (404; исправлен project-scoped маршрут, матрица55 cases не повторялась, system-серия продолжена); ссылка fixture на несуществующий nesting_operations.created_at (исправлена подготовка дат по существующим колонкам, без миграции). Raw попытки и checks_manifest сохранены; прикладной production defect из них не выводится. Две ранние команды сборки были вызваны из корня без Go module и исправлены на backend cwd; измерений/БД они не запускали.
- TIMEOUT4 — отдельные ограниченные native прогоны из таблицы; OOM/INVALID/INFRA_ERROR native0. Недоступные поля остаются null. 51 тяжёлая комбинация SKIP; дополнительные два-active-API/длинный soak/mutex/block/trace SKIP в рамках бюджета. Для следующего сравнения нужны тот же retained binary/Go, manifest, quotas и отдельный проект, а не работа с рабочей БД.

## Воспроизведение и файлы

Определите новый абсолютный PERF_ARTIFACTS **вне Git**, создайте каталог и соберите статические binaries из backend (`CGO_ENABLED=0 go test -c -o ... ./internal/nesting` и `./internal/integration`). Затем из корня (для нового воспроизведения все четыре native-имени могут быть копиями одного свежего binary; для точного повтора сохранённых timing используйте его исходный hash):

```sh
# После сборки nesting-repeat.test и integration.test в новом каталоге:
cp "$PERF_ARTIFACTS/nesting-repeat.test" "$PERF_ARTIFACTS/nesting.test"
cp "$PERF_ARTIFACTS/nesting-repeat.test" "$PERF_ARTIFACTS/nesting-final.test"
cp "$PERF_ARTIFACTS/nesting-repeat.test" "$PERF_ARTIFACTS/nesting-cpu.test"
python3 scripts/performance_stack.py --artifacts "$PERF_ARTIFACTS" prepare
python3 scripts/performance_stack.py --artifacts "$PERF_ARTIFACTS" build
python3 scripts/performance_stack.py --artifacts "$PERF_ARTIFACTS" start
python3 scripts/performance_baseline.py --artifacts "$PERF_ARTIFACTS" --binary "$PERF_ARTIFACTS/nesting-repeat.test" --mode manifest
# pilot, repeat, repeat-slow, heavy — отдельные последовательные bounded фазы
# profiles / profiles-cpu — отдельные фазы с финальным native binary
python3 scripts/performance_stack.py --artifacts "$PERF_ARTIFACTS" api
python3 scripts/performance_checks.py --artifacts "$PERF_ARTIFACTS" http
# operational, maintenance, maintenance-http, oracle, stage18, regression, race, static
python3 scripts/performance_sql.py --artifacts "$PERF_ARTIFACTS" --warm
python3 scripts/summarize_performance_baseline.py "$PERF_ARTIFACTS"
python3 scripts/performance_stack.py --artifacts "$PERF_ARTIFACTS" cleanup
```

Точные argv каждого измерения, flags/seed, pinned image ID и watchdog — commands.jsonl/checks_manifest.jsonl. Для pprof: `go tool pprof -top -cum -nodecount=20 -sample_index=cpu BINARY PROFILE`; memory sample_index=alloc_space/alloc_objects/inuse_space/inuse_objects; `-dot` и `-focus='Optimizer\)\.Optimize'` с тем же binary. Скрипт profile_performance_baseline.py выполняет эти команды. Для исходного timing используйте сохранённый nesting-repeat.test; SHA и различия test harness versions записаны в environment.json. Стандартный миграционный CLI применяется явно только собственной Compose-конфигурацией.

Изменены только test/benchmark harness, скрипты и этот отчёт:

- backend/internal/nesting/performance_baseline_test.go;
- backend/internal/integration/performance_baseline_test.go;
- backend/internal/integration/maintenance_process_test.go — адрес API берётся из уже проверенного DSN вместо5436;
- backend/internal/integration/real_process_test.go — opt-in worker control только в test executable;
- scripts/performance_baseline.py, performance_stack.py, performance_http.py, performance_checks.py, performance_sql.py, profile_performance_baseline.py, summarize_performance_baseline.py;
- docs/performance_baseline_66ad3d2.md.

Production algorithms/geometry/fitness/RNG/precision/limits, worker, SQL/migrations, HTTP contracts, dependencies/lockfiles и Docker defaults не менялись. Полный patch, исходный HEAD archive, binaries, CSV/JSONL, plots, profiles/top/DOT, SQL plans и сохранённые FAIL находятся в **/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/performance-66ad3d2-20261201**. Env/DSN файлы приватные0600; секреты не входят в отчёт/patch.

Финальная проверка изоляции и patch: см. isolation.json и delivery-verification.json в каталоге артефактов. После её успешного завершения собственный временный Docker project/volume/network удалены; собственные build images и Docker build cache оставлены; защищённые контейнеры и hash рабочего env сохранены. Следующий шаг — ревью данных и отдельное ТЗ9B; оптимизация/деплой не выполнялись.
