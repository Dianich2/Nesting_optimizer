# Этап 9B: измеренная проверка повторной геометрической работы

Дата: 01–02.12.2026. HEAD `644651ec12c680c197af835dd9555e171dfe3134`, ветка `wip/geometry-editor-v2`. Начальное дерево чистое. Коммиты и push не выполнялись.

**Итог: эксперимент 9B.1 отклонён, его production-патч снят.** На `simple_control / genetic` получен воспроизводимый выигрыш: медиана парного B/A = 0,865, B быстрее в 6/6 парах. Однако короткий guard `radial12 / baseline` показал B/A = 1,095 в основной серии и 1,072 в единственном ограниченном повторе. В повторе B медленнее в 5/6 пар. CPU практически не изменился: 0,980 и 0,986 соответственно; различить влияние runtime/планировщика и изменение стоимости операции на занятом хосте уверенно нельзя. Безопасное отсутствие регрессии не доказано. Порог не ослаблялся ради положительного production diff.

`engine.go` в финальном дереве идентичен HEAD. Ни конфигурация алгоритмов, ни RNG production, precision/epsilon, validation, budgets, candidate order, таймаут 120s, workers=2/queue=4, cache policy, API, Frontend, worker, Docker defaults или миграции не менялись. В репозитории остаются тесты, воспроизводимая оснастка и этот отчёт. Следующие гипотезы 9B.2/9B.3 не исследовались; их статус — SKIP. Новый профиль/доказательство для них не создавались.

## Что проверялось

Исследованы production factory, GA/SA/Hybrid decoder, fitness, `placeOnePatternNFP`, `chooseBestCandidate`, feasibility и mapper. Mapper выделяет собственные координаты и кольца; Engine не хранит состояние. A выполняет validation с конверсией, затем повторную конверсию для Area/Bounds/входа Transform. B возвращал тот же проверенный simplefeatures polygon из приватного helper и использовал его только внутри одного вызова. Валидация результата floating-point Transform сохранялась. Арифметика center/sin/cos/координат, ошибки и порядок проверок не менялись. Между вызовами ничего не кешировалось; aliasing не вводился.

Перед патчем сняты два свежих CPU и heap/alloc_space профиля A. GA/simple: ValidatePolygon 60,93% cum CPU; GA/concave10: 62,33%. Конверсия polygon — 29,92% и 24,28% alloc_space. Доли cumulative перекрываются, их нельзя складывать. CPU sampling обычный, heap sampling 512KiB; огромный объём аллокаций даёт достаточно allocation samples. Профили включают последующую тестовую валидацию и не участвуют в оценке времени.

A и B собраны раздельно native Go1.26.2, CGO=0, `-trimpath`, одной версией тестовой оснастки. Сохранены точные исходники, SHA256 бинарников, fixture hashes, ID каждого run/pair и corpus row. Новый A обязателен и был измерен; цифры 9A не использовались как A. Сборка production образа финальной версии использует pinned Go1.25.7.

До timing зафиксированы критерии: не менее 10% улучшения медианы wall с направлением 5/6; альтернативно alloc ≤0,90, CPU ≤0,95, wall ≤1 и RSS ≤1,05. Guard ориентир — отсутствие устойчивого ухудшения свыше 5%. Одна дополнительная серия короткого guard назначена после обнаружения шума, её план записан до запуска, все её значения сохранены. Повторов до получения желаемого результата не было.

Основная серия: 60 пар / 120 запусков, шесть AB/BA пар на сочетание, seed 20261201/02/03 дважды, cold request cache. CPU2, RAM1GiB, swap disabled, GOMAXPROCS2, GOMEMLIMIT768MiB, GOGC100. Фактические cgroup limits сверены, cpu.stat/throttling и memory.peak сохранены. Loadavg1 хоста в timing: min33,17 / median34,65 / max35,66. Это общий хост с 32 логическими CPU, без выделенного cpuset; чужие процессы не останавливались. Между сравнимыми native timing не запускались тяжёлые проверки.

Диагностический предел native 40s одинаков в каждой паре, production deadline 120s не менялся. TIMEOUT не превращается в ускорение; OOM, INVALID, INFRA_ERROR, watchdog, отмена, complexity и настоящая ошибка алгоритма различаются. Все фактические native samples завершились успешно. TotalAlloc — суммарные выделения, не RAM peak; MaxRSS — максимум процесса до снимка после Optimize, включая fixture/runtime; cgroup memory.peak — весь срок жизни контейнера, включая тестовую проверку. HeapAlloc/GC live heap не являются пиком RAM.

## Корректность и пределы выводов

Все 60 основных пар, 40 дополнительных differential пар и 6 confirmation пар сохранили полный детерминированный результат: ID, координаты, углы и порядок placements, unplaced, метрики, fitness, ошибки/статус. В основной серии также равны candidate counts и NFP/cache counters. Сравнение чисел не расширяет допуск. Каждой из 219 completed run соответствует ровно одна corpus row с уникальным RunID.

Расширенная матрица включает все пять алгоритмов на mixed, constrained, holes, 24 obstacles, zero/full, narrow contact при offset100000 и 36 allowed angles. Для этих дополнительных сочетаний только по одной паре: это доказательство проверенного deterministic differential, не статистический speedup. Timing mixed/constrained/occupied/hole пропущен осознанно: выбран минимальный эксперимент двух классов, по шесть полных пар на выбранные сочетания. Исторический дорогой Cartesian product не повторялся.

Новый PostGIS oracle строит геометрию независимо от Go Transform: из исходного WKB, bbox center `(min+max)*0.5`, ST_Rotate/ST_Translate. Проверяются точный ST_Equals с Go formed, validity и coverage; существующий oracle сохраняет coverage/interior-intersection проверки с препятствиями. Корректный fixture, намеренно сдвинутый formed и внешняя поверхность проверяют отрицательные исходы. Оба oracle проверили новый corpus (219 rows, 1172 placements) и старый 9A (518 rows, 6105 placements), без расширения epsilon.

Frozen-reference тест сравнивает ошибки, area bits, Bounds и Transform на open/closed/reverse rings, holes, invalid/NaN/Inf/self-intersection, signed zero, offset, больших/малых координатах, неверных преобразованиях и мутации возвращаемых slices. Финальный тест дополнительно проверяет биты координат signed zero. Параллельные независимые Engine покрыты race. Existing strict/rational oracle, NFP/cache/budget, cancellation/deadline и server validateResult не удалялись.

Первичная механическая версия патча не собралась из-за области видимости локальной переменной: ошибка исправлена до freeze B и измерений. Отдельный первоначальный вызов Go из корня вместо backend также исправлен. Это сохранено как промежуточные исправленные ошибки, не выдано за PASS измерительной серии.

Production A/B и дополнительные производительные эксперименты после принятия — SKIP, поскольку патч отклонён. Из native времени нельзя вычитать HTTP время; tail percentiles при n=6 не вычисляются. Контрольные картинки и таблицы описывают эксперимент A/B, а не поставленное в эксплуатацию ускорение. 5000-save growth, 5-minute soak, весь 522-run 9A, перезапуск PostgreSQL и полная UI acceptance не повторялись: production подсистемы не менялись, объём ограничен текущим этапом.

## Численные результаты эксперимента (патч не принят)

B/A ниже 1 означает улучшение. Шесть пар на каждую строку; показывается медиана парных отношений, которая отличается от отношения двух медиан. Полные min/max, allocs, GC и live heap — в JSON, cgroup peak/throttling — в resource CSV.

|Case / algorithm|A ms median [min,max]|B ms median [min,max]|Wall B/A|B быстрее|CPU B/A|TotalAlloc B/A|MaxRSS B/A|
|---|---|---|---:|---:|---:|---:|---:|
|simple_control / genetic|2000.770 [1880.509,2099.306]|1749.282 [1676.955,1881.675]|0.865|6/6|0.929|0.913|0.899|
|simple_control / simulated_annealing|1387.822 [1300.081,1478.804]|1260.222 [1182.104,1375.945]|0.918|5/6|0.929|0.915|0.855|
|simple_control / hybrid|3311.411 [3061.661,3392.454]|3062.796 [2989.361,3210.819]|0.939|6/6|0.950|0.913|0.930|
|concave10 / genetic|13067.437 [12492.441,14147.123]|12100.807 [11490.769,13229.613]|0.930|6/6|0.942|0.933|0.964|
|concave10 / simulated_annealing|9096.493 [8849.714,9344.224]|8495.340 [8129.296,8742.203]|0.935|6/6|0.960|0.933|0.958|
|concave10 / hybrid|22420.247 [20972.716,23892.073]|20762.686 [19706.102,22540.498]|0.942|6/6|0.936|0.932|0.998|
|simple_control / baseline|4.812 [4.577,6.443]|4.060 [3.857,7.173]|0.882|4/6|0.821|0.919|0.944|
|simple_control / nfp_greedy|4.636 [4.403,4.955]|4.478 [4.389,4.808]|0.976|4/6|0.977|0.953|0.994|
|radial12 / baseline|6.950 [6.662,7.293]|7.528 [6.414,9.791]|1.095|2/6|0.980|0.922|0.978|
|radial12 / nfp_greedy|25.550 [21.702,29.739]|22.349 [18.536,25.001]|0.822|4/6|0.982|0.978|1.000|

Все пять алгоритмов на common fixture `simple_control`, n=6 каждой версии:

|Algorithm|Placed A/B|UsedArea A/B|Полный результат по seed|
|---|---|---|---|
|baseline|6/6 / 6/6|4000 / 4000|6/6 exact equal|
|nfp_greedy|6/6 / 6/6|4000 / 4000|6/6 exact equal|
|genetic|6/6 / 6/6|3000 / 3000|6/6 exact equal|
|simulated_annealing|6/6 / 6/6|3000 / 3000|6/6 exact equal|
|hybrid|6/6 / 6/6|3000 / 3000|6/6 exact equal|

![Время A/B](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/optimization-9b-644651e/charts/duration_ms.svg)

![Аллокации A/B](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/optimization-9b-644651e/charts/total_alloc_bytes.svg)

![RSS A/B](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/optimization-9b-644651e/charts/rss_peak_kib.svg)

![Качество A/B](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/optimization-9b-644651e/charts/quality.svg)

## Финальные проверки

PASS означает exit=0; SKIP считается отдельно. Число «всего» включает корневые тесты и подтесты, их не следует складывать повторно. Unit и полный race намеренно без DSN, SQL выполняется отдельной suite. Свежий unit выполнен с `-count=1`; полный race также с `-count=1`.

|Проверка|Результат|Корневые PASS / всего PASS / SKIP|
|---|---|---|
|unit|PASS|213 / 839 / 101|
|race|PASS|213 / 839 / 101|
|integration|PASS|42 / 99 / 20|
|integration-race|PASS|17 / 43 / 8|
|lifecycle|PASS|5 / 12 / 0|
|oracle-race|PASS|2 / 2 / 0|
|legacy-oracles|PASS|4 / 4 / 0|
|legacy-oracles-race|PASS|4 / 4 / 0|
|build|PASS|0 / 0 / 0|
|vet|PASS|0 / 0 / 0|
|lint|PASS|0 / 0 / 0|

Оба baseline/independent oracle выполнены отдельно на каждом из двух corpus, в том числе под race финальной версии. В строке oracle-race таблицы указан последний из двух запусков; все логи и команды перечислены в validation-summary.json.

Старые специализированные корпуса проверены обычным и race-прогоном: invariant 563 cases / 1016 actual polygons / 698 interior pairs; coverage154; strict matrix22; transition44 changed pairs / 9 placements / 36 disjoint pairs. Старые JSON только читались и копировались, SHA256 копий сохранены.

Unit/full race покрыли strict/rational predicates, NFP/cache/equivalence/budget, native cancellation/deadline и server result validation. PostGIS suite покрыла project resources, физические связи, transactional rollback, durable idempotency/restart, lease, concurrent commits, cancel во время write/SQL lock, schema guard, maintenance/compaction/410 и production process lifecycle. Дополнительный lifecycle прогон включил pending identity, transport faults, independent owners и heterogeneous occupied.

Семь Python gate tests прошли обычным Python и с `-O`; также прошёл py_compile. Отрицательные проверки отвергают пропущенные/дублированные пары, разные input/seed/limits/toolchain/instrumentation/result/status, чужой scope, изменённый protected snapshot, неверные labels/mounts/адрес и сравнение сокращённых Docker IDs. Финальный gofmt и git diff --check без замечаний.

В стандартной PostGIS suite 20 SKIP: часть специальных corpus/opt-in сценариев затем выполнена отдельно (oracle, legacy-oracles, lifecycle), helper-тесты запускаются дочерними процессами/production браузером. Полный список исходных пропусков — integration-skips.json. Остались SKIP: старые growth/soak/profiling/retained-schema experiments, отдельная PG-restart recovery координация, большая Stage20 real matrix и полная UI acceptance. Их повтор не требуется для отклонённого локального geometry эксперимента; ничего из этого не обозначено PASS. Обычная и race suites завершились без неустранённых FAIL.

## Production-image smoke финальной версии

После отклонения B проверен A, соответствующий неизменённому production HEAD: pinned Go1.25.7, CGO=0, trimpath; CPU2/RAM1GiB, штатные deadline/worker/queue/maintenance settings. Отдельная БД nesting9b_a внутри собственного PostGIS-контейнера, synthetic users/JWT. Goose check/up/status/повторный up и API readiness прошли. Backend/.env и рабочий PostgreSQL не использовались.

20 прямых HTTP cases: все пять алгоритмов × common/mixed/occupied/zero. Сохранение placements, чтение history/status, fingerprint replay/conflict, manual placement/delete, cancel409, concurrent stale409, retained-result410 и PostGIS reconstruction прошли. 410 подготовлен контролируемым маркером в собственной тестовой БД; настоящий maintenance worker отдельно проверен lifecycle/integration тестами. Это проверка конечных состояний, не замена проверки самого worker.

Закрытая ограниченная серия: по четыре последовательных SA-запроса на клиента, think50ms, отдельные surfaces, одинаковый workload. Guard/setup overhead входит в throughput, но не в измеренную HTTP latency. Это smoke, не оценка предельной производительности и не системное A/B.

|Clients|n|200|503|Elapsed s|
|---:|---:|---:|---:|---:|
|1|4|4|0|4.016|
|2|8|8|0|5.131|
|4|16|16|0|6.268|
|8|32|29|3|10.232|

HTTP журнал: 174 responses, статусы {400: 1, 201: 3, 200: 141, 409: 22, 410: 2, 204: 2, 503: 3}. Единственный непредусмотренный 400 — исходная невалидная synthetic first_name=9B; сервер корректно отказал, фикстура исправлена на Bench, исходная строка не удалена.

Два Playwright production smoke PASS: 1440/light и 390/dark, настоящие API/native algorithms, без route mocks. Проверены библиотека/экземпляры/ручное размещение/автораскрой/история, replay/conflict, refresh/logout cookies, CSRF, SVG/JSON export. Скриншоты просмотрены; полная визуальная/cross-browser acceptance не заявляется.

Post-drain SQL audit после браузера: operations95 / history95 / placements80 / purged marker1, running0, invalid links0, invalid geometry0. CPU/cgroup peak, DB activity и status distribution сохранены. Production B, системное A/B, pool/queue профилирование и новый длительный soak — SKIP: production-патч отклонён до этого условного этапа.

В оснастке дополнительно исправлены две обнаруженные проблемы: ownership guard сначала сравнивал short/full Docker IDs и безопасно отказал до build/writes; затем synthetic first_name содержало цифру и правильно не прошло backend validation. Добавлен тест полного Docker ID; серверные правила не менялись. Все промежуточные события сохранены в manual-observations.jsonl.

## Изоляция, артефакты и воспроизведение

Собственный проект `nesting9b-bce27b88`, отдельные labels/volume/network, DB127.0.0.1:15441, API18083/UI18081. Роль nesting_lab; БД nesting_test для Go suites и отдельная nesting9b_a для image smoke. DB CPU1/512MiB/no swap. DSN проверялся до команд с записью, фактические current_database/current_user/schema/PostGIS — на собственном PostgreSQL. Непроверенные Makefile migration команды не запускались.

Перед stop/cleanup проверены сохранённые полные IDs, labels, mounts и неизменность protected snapshot. Перед удалением каждого ресурса повторены проверки; Global down/reset/prune/kill не использовались. Native containers удалялись через rm -f только по своему проверенному immutable ID; PostgreSQL/API/UI — без force. Собственные API/UI, PostgreSQL, volume и network удалены. 90 ранее существовавших контейнеров сохранили зафиксированные IDs/image/started/status/mounts/networks, рабочий .env сохранил SHA256. Это проверка записанных metadata/hash, не побайтовый аудит всех чужих томов. Шесть исходно записанных ключевых хешей 9A неизменны; каталог 9A использовался только для чтения. Три собственных production image tags оставлены для воспроизведения; общие базовые образы не удалялись.

Перерыв между пользовательскими сообщениями не смешивался с timing. После явного запроса продолжить создано отдельное ограниченное окно resume-window.json; первоначальный manifest и завершённые timing не перезаписывались. Дополнительные измерения имеют отдельные phase/pair IDs.

Native A: binary SHA256 `6ef86d181c18bc0fe989d52a03e4ec7534a7179628f9b354f11167ae80a8a3f1`, source SHA256 `2412e3367d3d6971e3bcfed3fc5170cf0dce41f50f7761e1820bf4ff1a7dacad`.

Native B: binary SHA256 `576809e3ebf09ad82add19275e0125462a6891afdb2610c28e863331c9bbc919`, source SHA256 `d852b46319fa35720e6c7ff82b4b65b45e0dd9294235de949d609ddbdfbd2f04`.

Production A SHA256 `9c293f3c156a079a89bcd6c2e312df001ad6f7efb48cedf282ae6fc2d3cbf4c0`; buildinfo подтверждает Go1.25.7.

Локальные пути ниже доступны на этой машине, это не публичные URL. Фактические credentials/DSN/JWT стенда в отчёт, patch и argv не включены. Unit guard tests содержат явно фиктивные placeholder DSN; runtime credentials генерируются отдельно. Synthetic credential files имеют mode0600, находятся вне Git и здесь не публикуются. CPU/heap profiles и их top-срезы — файлы `<run_id>.cpu/heap.pprof` и `*.top` в том же каталоге.

- [Весь новый каталог](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/optimization-9b-644651e)
- [Точный HEAD archive](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/optimization-9b-644651e/head.tar)
- [Начальный harness-only diff](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/optimization-9b-644651e/harness-only.patch)
- [Финальный harness-only diff](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/optimization-9b-644651e/harness-final.patch)
- [Отклонённый production experiment](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/optimization-9b-644651e/production-experiment.patch)
- [Полный финальный patch](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/optimization-9b-644651e/full-644651e.patch)
- [Проверка применения patch](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/optimization-9b-644651e/patch-verification.json)
- [Полный diff stat](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/optimization-9b-644651e/full-diff-stat.txt)
- [Git status](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/optimization-9b-644651e/git-status.txt)
- [Manifest/критерии](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/optimization-9b-644651e/experiment.json)
- [Все native raw runs](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/optimization-9b-644651e/runs.jsonl)
- [Run-bound geometry corpus](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/optimization-9b-644651e/corpus.jsonl)
- [Основные пары](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/optimization-9b-644651e/pairs.json)
- [Численные сводки JSON](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/optimization-9b-644651e/analysis/summary.json)
- [Таблица CSV](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/optimization-9b-644651e/analysis/summary.csv)
- [Cgroup/GC CSV](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/optimization-9b-644651e/analysis/resource-summary.csv)
- [Guard confirmation](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/optimization-9b-644651e/guard-confirmation-result.json)
- [Окончательное решение](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/optimization-9b-644651e/final-decision.json)
- [Все команды/результаты проверок](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/optimization-9b-644651e/validation-summary.json)
- [HTTP raw](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/optimization-9b-644651e/production-http.jsonl)
- [Closed-loop raw](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/optimization-9b-644651e/production-concurrency.jsonl)
- [Очистка](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/optimization-9b-644651e/cleanup.json)
- [Финальная изоляция](/home/dianich/.codex/visualizations/2026/11/15/01a1dd80-a84e-78d1-8432-4588e1dbf5e8/optimization-9b-644651e/isolation-final.json)

Воспроизведение на отдельной чистой копии точного HEAD: применить harness-final.patch; создать новый каталог с новым head.tar; prepare scope → start → init → freeze A → pilot/profiles; применить только production-experiment.patch → freeze B → timing → strict summary → differential/oracles. Не переиспользовать сохранённый каталог, project/volume или исходные JSONL. Перед writes использовать только проверенную собственную конфигурацию. Отклонить эксперимент и снять только его patch, если обязательные ворота не прошли. Подробные argv находятся в commands.jsonl, checks.jsonl, production-commands.jsonl; действующие entrypoints — новые scripts/optimization_9b*.py, старые fixed-scope scripts не запускались.

## Файлы для ревью и ручная проверка

- [backend/internal/nesting/performance_baseline_test.go](/home/dianich/projects/nesting_optimizer/backend/internal/nesting/performance_baseline_test.go) — run/input provenance и классификация ошибок.
- [backend/internal/geometry/simplefeatures/optimization_9b_test.go](/home/dianich/projects/nesting_optimizer/backend/internal/geometry/simplefeatures/optimization_9b_test.go) — frozen-reference equivalence, mutation и signed-zero bits.
- [backend/internal/integration/optimization_9b_test.go](/home/dianich/projects/nesting_optimizer/backend/internal/integration/optimization_9b_test.go) — независимое SQL восстановление и negative controls.
- [scripts/optimization_9b.py](/home/dianich/projects/nesting_optimizer/scripts/optimization_9b.py) — native bounded paired runner.
- [scripts/optimization_9b_scope.py](/home/dianich/projects/nesting_optimizer/scripts/optimization_9b_scope.py) — isolated ownership/DSN gates, проверки и cleanup.
- [scripts/optimization_9b_production.py](/home/dianich/projects/nesting_optimizer/scripts/optimization_9b_production.py) — owned production image/HTTP/browser/audit smoke.
- [scripts/summarize_optimization_9b.py](/home/dianich/projects/nesting_optimizer/scripts/summarize_optimization_9b.py) — strict provenance/paired analysis.
- [scripts/plot_optimization_9b.py](/home/dianich/projects/nesting_optimizer/scripts/plot_optimization_9b.py) — standalone A/B SVGs.
- [scripts/test_optimization_9b.py](/home/dianich/projects/nesting_optimizer/scripts/test_optimization_9b.py) — negative safety gates, включая Python -O.
- [docs/performance_optimization_9b.md](/home/dianich/projects/nesting_optimizer/docs/performance_optimization_9b.md) — этот отчёт.

Для ручного ревью: сопоставить raw pair IDs с исходными fixtures и критериями; проверить обоснование отклонения guard и просмотр графиков/CSV; просмотреть полный patch. Никаких действий с рабочей БД или установки обновления для этого этапа не требуется. Полная UI acceptance и дальнейшие оптимизации согласуются отдельно. Этап 9B остановлен на измеренном отклонении гипотезы.
