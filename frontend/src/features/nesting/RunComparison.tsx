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
            <div className="nesting-history-scroll" role="group" aria-label="Таблица сравнения запусков" tabIndex={0}>
                <table>
                    <thead><tr>
                        <th scope="col">Алгоритм</th>
                        <th scope="col">
                            <span className="nesting-history-value">Запрошено /</span>{' '}
                            <span className="nesting-history-value">размещено /</span>{' '}
                            <span className="nesting-history-value">не размещено</span>
                        </th>
                        <th scope="col">Площадь деталей</th>
                        <th scope="col">Использование</th>
                        <th scope="col"><span className="nesting-history-value">Ширина ×</span>{' '}высота</th>
                        <th scope="col">Габаритная площадь</th>
                        <th scope="col">Плотность</th>
                        <th scope="col">Вычисление</th>
                        <th scope="col">Полная длительность</th>
                        <th scope="col">Режим</th>
                        <th scope="col">Выбор</th>
                    </tr></thead>
                    <tbody>
                        {runs.map((run) => {
                            const quality = run.quality
                            return <tr key={run.id}>
                                <th scope="row" className="nesting-history-algorithm">
                                    <span className="nesting-history-value">№{run.id}</span> · {labels[run.algorithm] ?? run.algorithm}
                                </th>
                                <td className="nesting-history-value">{run.requested_count} / {historyNumber(run.placed_count)} / {run.placed_count === null ? '—' : run.requested_count - run.placed_count}</td>
                                <td className="nesting-history-value">{historyNumber(run.placed_area)}</td>
                                <td className="nesting-history-value">{historyNumber(run.utilization, 100, '%')}</td>
                                <td className="nesting-history-value">{historyDimensions(quality)}</td>
                                <td>
                                    <span className="nesting-history-value">{historyNumber(quality?.used_area)}</span>
                                    {best && compareRunFitness(fitness(run), best) === 0 &&
                                        <strong className="nesting-comparison-note">Лучший результат по Fitness</strong>}
                                </td>
                                <td className="nesting-history-value">{historyNumber(quality?.packing_density, 100, '%')}</td>
                                <td>
                                    <span className="nesting-history-value">{historyNumber(run.duration_ms, 0.001, ' с')}</span>
                                    {run.duration_ms === shortest && <strong className="nesting-comparison-note">Минимум</strong>}
                                </td>
                                <td className="nesting-history-value">{historyElapsed(run)}</td>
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
