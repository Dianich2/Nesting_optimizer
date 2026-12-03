import { historyElapsed, historyNumber } from './history'
import type { HistoryRun } from './history'

function compareQuality(a: HistoryRun, b: HistoryRun) {
    return (a.requested_count - a.placed_count!) - (b.requested_count - b.placed_count!)
        || b.placed_area! - a.placed_area!
        || a.quality!.used_area - b.quality!.used_area
        || a.quality!.used_height - b.quality!.used_height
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
    const best = comparable ? [...runs].sort(compareQuality)[0] : null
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
                                <td>{quality ? `${historyNumber(quality.used_width)} × ${historyNumber(quality.used_height)}` : '—'}</td>
                                <td>{historyNumber(quality?.used_area)}{best && !compareQuality(run, best) && <strong> · Лучший результат по Fitness</strong>}</td>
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
