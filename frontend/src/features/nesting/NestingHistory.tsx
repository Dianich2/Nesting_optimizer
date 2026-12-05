import { useEffect, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { getApiErrorMessage } from '../../shared/api/errorMessages'
import type { Request } from './api'

import {
    historyQueue,
    pollHistory,
    historyNumber,
    historyDimensions,
    historyDate,
    historyElapsed,
    historyFailure,
    historyStatuses,
} from './history'
import type { HistoryPage, HistoryRun } from './history'
import { CollectionPager } from '../../shared/collections/CollectionControls'
import { RunComparison } from './RunComparison'
import './NestingHistory.css'

const PAGE_SIZE = 10

export function NestingHistory({
    request,
    base,
    revision,
    labels,
    headingAction,
    active = true,
}: {
    request: Request
    base: string
    revision: number
    active?: boolean
    labels: Record<string, string>
    headingAction?: ReactNode
}) {
    const [page, setPage] = useState(1)
    const [compared, setCompared] = useState<HistoryRun[]>([])
    function toggle(run: HistoryRun) {
        setCompared((previous) => previous.some((item) => item.id === run.id)
            ? previous.filter((item) => item.id !== run.id)
            : [...previous, run])
    }
    const [retry, setRetry] = useState(0)
    const scope = `${base}:${page}`
    const queue = useRef(historyQueue())
    const [state, setState] = useState<{ scope: string; data?: HistoryPage; error?: string }>()
    useEffect(
        () =>
            active
                ? pollHistory(
                      (signal) =>
                          request<HistoryPage>(
                              `${base}/nesting/history?page=${page}&page_size=${PAGE_SIZE}`,
                              { signal },
                          ),
                      (data) => setState({ scope, data }),
                      (error) =>
                          setState((previous) => ({
                              scope,
                              data: previous?.scope === scope ? previous.data : undefined,
                              error: getApiErrorMessage(error),
                          })),
                      queue.current,
                  )
                : undefined,
        [base, page, scope, revision, retry, request, active],
    )
    const current = state?.scope === scope ? state : undefined
    return (
        <section aria-label="История запусков" className="nesting-history">
            <div className="nesting-history-heading">
                <h2>История запусков раскроя</h2>
                {headingAction}
            </div>
            {!current && <p role="status">Загружаем историю…</p>}
            {current?.error && (
                <p role="alert">
                    {current.error}{' '}
                    <button type="button" onClick={() => setRetry((value) => value + 1)}>Повторить</button>
                </p>
            )}
            {current?.data && (
                <>
                    {current.data.items.length === 0 ? (
                        <p>На этой странице нет запусков.</p>
                    ) : (
                        <>
                            <p>
                                Сравнивайте показатели запусков с одинаковой геометрией поверхности,
                                набором лекал, поворотами и исходной раскладкой.
                            </p>
                            <div className="nesting-history-scroll" role="group" aria-label="Таблица истории запусков" tabIndex={0}>
                                <table>
                                    <thead>
                                        <tr>
                                            <th scope="col">Сравнение</th>
                                            <th scope="col">Запуск</th>
                                            <th scope="col">Дата</th>
                                            <th scope="col">Алгоритм</th>
                                            <th scope="col">Статус</th>
                                            <th scope="col"><span className="nesting-history-value">Размещено /</span>{' '}запрошено</th>
                                            <th scope="col">Использование</th>
                                            <th scope="col">Габариты</th>
                                            <th scope="col">Площадь габарита</th>
                                            <th scope="col">Плотность</th>
                                            <th scope="col">Время вычисления</th>
                                            <th scope="col">Полная длительность</th>
                                            <th scope="col">Режим</th>
                                        </tr>
                                    </thead>
                                    <tbody>
                                        {current.data.items.map((run) => (
                                            <tr key={run.id}>
                                                <td>{run.status === 'completed' && <input type="checkbox"
                                                    aria-label={`Сравнить запуск №${run.id}`}
                                                    checked={compared.some((item) => item.id === run.id)}
                                                    onChange={() => toggle(run)} />}</td>
                                                <td className="nesting-history-value">№{run.id}</td>
                                                <td>{historyDate(run.created_at)}</td>
                                                <td className="nesting-history-algorithm">{labels[run.algorithm] ?? run.algorithm}</td>
                                                <td>
                                                    <span
                                                        className={`nesting-run-status nesting-run-${run.status}`}
                                                    >
                                                        {historyStatuses[run.status] ?? '—'}
                                                    </span>
                                                    {historyFailure(run) && (
                                                        <details className="nesting-run-reason">
                                                            <summary>Причина</summary>
                                                            <p>{historyFailure(run)}</p>
                                                        </details>
                                                    )}
                                                </td>
                                                <td className="nesting-history-value">
                                                    {historyNumber(run.placed_count)} /{' '}
                                                    {historyNumber(run.requested_count)}
                                                </td>
                                                <td className="nesting-history-value">{historyNumber(run.utilization, 100, '%')}</td>
                                                <td className="nesting-history-value">{historyDimensions(run.quality)}</td>
                                                <td className="nesting-history-value">{historyNumber(run.quality?.used_area)}</td>
                                                <td className="nesting-history-value">{historyNumber(run.quality?.packing_density, 100, '%')}</td>
                                                <td className="nesting-history-value">
                                                    {historyNumber(run.duration_ms, 0.001, ' с')}
                                                </td>
                                                <td className="nesting-history-value">{historyElapsed(run)}</td>
                                                <td>
                                                    {run.keep_existing ? 'Сохранение' : 'Замена'}
                                                </td>
                                            </tr>
                                        ))}
                                    </tbody>
                                </table>
                            </div>
                        </>
                    )}
                    <CollectionPager label="Страницы истории" page={page} size={PAGE_SIZE}
                        total={null} hasNext={current.data.has_next} onPage={setPage} />
                </>
            )}
            <RunComparison runs={compared} labels={labels}
                onRemove={(id) => setCompared((items) => items.filter((run) => run.id !== id))} />
        </section>
    )
}
