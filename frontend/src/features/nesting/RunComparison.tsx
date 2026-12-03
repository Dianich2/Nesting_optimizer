import { compareRunFitness, historyDimensions, historyElapsed, historyNumber } from './history'
import type { HistoryRun } from './history'

function fitness(run: HistoryRun) {
    return {
        unplacedCount: run.requested_count - run.placed_count!,
        placedArea: run.placed_area!,
        usedArea: run.quality!.used_area,
        usedHeight: run.quality!.used_height,
    }
}

export function RunComparison({ runs, labels, onRemove }: {
    runs: HistoryRun[]
    labels: Record<string, string>
    onRemove: (id: number) => void
}) {
    if (!runs.length) return null
    const incomplete = runs.some((run) => !run.quality?.comparison_fingerprint ||
        run.placed_count == null || run.placed_area == null)
    const comparable = runs.length > 1 && !incomplete &&
        runs.every((run) => run.quality?.comparison_fingerprint === runs[0].quality?.comparison_fingerprint)
    // Relative tolerances do not define a strict ordering for sorting.
    const best = comparable ? runs.map(fitness).reduce((best, candidate) =>
        compareRunFitness(candidate, best) < 0 ? candidate : best) : null
    const shortest = comparable ? Math.min(...runs.flatMap(({ duration_ms }) => duration_ms === null ? [] : [duration_ms])) : Infinity
    return (
        <section aria-label="Сравнение запусков">
            <h3>Сравнение запусков</h3>
            {incomplete && <p>Сопоставимость не подтверждена: для некоторых запусков отсутствуют исходные условия.</p>}
            {runs.length > 1 && !incomplete && !comparable && <p>Разные исходные условия. Результаты нельзя ранжировать вместе.</p>}
            <div className="nesting-history-scroll">
                <table>
                    <thead><tr>
                        <th>Алгоритм</th><th>Запрошено / размещено / не размещено</th>
                        <th>Площадь деталей</th><th>Использование</th><th>Ширина × высота</th>
                        <th>Габаритная площадь</th><th>Плотность</th><th>Вычисление</th>
                        <th>Полная длительность</th><th>Режим</th><th>Выбор</th>
                    </tr></thead>
                    <tbody>
                        {runs.map((run) => {
                            const quality = run.quality
                            return <tr key={run.id}>
                                <th scope="row">№{run.id} · {labels[run.algorithm] ?? run.algorithm}</th>
                                <td>{run.requested_count} / {historyNumber(run.placed_count)} / {run.placed_count === null ? '—' : run.requested_count - run.placed_count}</td>
                                <td>{historyNumber(run.placed_area)}</td>
                                <td>{historyNumber(run.utilization, 100, '%')}</td>
                                <td>{historyDimensions(quality)}</td>
                                <td>{historyNumber(quality?.used_area)}{best && compareRunFitness(fitness(run), best) === 0 && <strong> · Лучший результат по Fitness</strong>}</td>
                                <td>{historyNumber(quality?.packing_density, 100, '%')}</td>
                                <td>{historyNumber(run.duration_ms, 0.001, ' с')}{run.duration_ms === shortest && <strong> · Минимум</strong>}</td>
                                <td>{historyElapsed(run)}</td>
                                <td>{run.keep_existing ? 'Сохранение' : 'Замена'}</td>
                                <td><button type="button" onClick={() => onRemove(run.id)} aria-label={`Исключить запуск №${run.id}`}>Убрать</button></td>
                            </tr>
                        })}
                    </tbody>
                </table>
            </div>
        </section>
    )
}
