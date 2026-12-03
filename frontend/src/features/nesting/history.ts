import { ApiError } from '../../shared/api/http.ts'
import { getApiErrorMessage } from '../../shared/api/errorMessages.ts'

import type { LayoutQuality } from './api'

export interface HistoryRun {
    quality?: LayoutQuality | null
    placed_area?: number | null
    id: number
    algorithm: string
    keep_existing: boolean
    requested_count: number
    placed_count: number | null
    utilization: number | null
    duration_ms: number | null
    created_at: string
    operation_key: string | null
    status: 'queued' | 'running' | 'completed' | 'cancelled' | 'timeout' | 'failed'
    started_at: string | null
    finished_at: string | null
    error_code: string | null
    error_message: string | null
}
export interface HistoryPage {
    items: HistoryRun[]
    has_next: boolean
}
export const historyStatuses: Record<HistoryRun['status'], string> = {
    queued: 'В очереди',
    running: 'Выполняется',
    completed: 'Успешно',
    cancelled: 'Отменено',
    timeout: 'Таймаут',
    failed: 'Ошибка',
}
export function historyNumber(value: number | null | undefined, scale = 1, suffix = '') {
    return typeof value === 'number' && Number.isFinite(value)
        ? (value * scale).toLocaleString('ru-RU', { maximumFractionDigits: 3 }) + suffix
        : '—'
}
export function historyDimensions(quality: HistoryRun['quality']) {
    if (!quality || !Number.isFinite(quality.used_width) || !Number.isFinite(quality.used_height)) return '—'
    return `${historyNumber(quality.used_width)} × ${historyNumber(quality.used_height)}`
}

interface RunFitness {
    unplacedCount: number
    placedArea: number
    usedArea: number
    usedHeight: number
}

function compareMetric(a: number, b: number) {
    // Matches floatsEqual and config.Epsilon in the optimizer.
    return Math.abs(a - b) <= 1e-9 * Math.max(1, Math.abs(a), Math.abs(b)) ? 0 : a - b
}

export function compareRunFitness(a: RunFitness, b: RunFitness) {
    return a.unplacedCount - b.unplacedCount
        || compareMetric(b.placedArea, a.placedArea)
        || compareMetric(a.usedArea, b.usedArea)
        || compareMetric(a.usedHeight, b.usedHeight)
}

export function historyDate(value: string | null | undefined) {
    return value && Number.isFinite(Date.parse(value))
        ? new Date(value).toLocaleString('ru-RU')
        : '—'
}
export function historyElapsed(run: Pick<HistoryRun, 'started_at' | 'finished_at'>) {
    if (!run.started_at || !run.finished_at) return '—'
    const elapsed = Date.parse(run.finished_at) - Date.parse(run.started_at)
    return Number.isFinite(elapsed) && elapsed >= 0 ? historyNumber(elapsed, 0.001, ' с') : '—'
}
export function historyFailure(run: Pick<HistoryRun, 'status' | 'error_code'>) {
    if (run.status === 'queued' || run.status === 'running' || run.status === 'completed') return ''
    // Only local messages are shown. Persisted text may come from an older API.
    const known = [
        'nesting_cancelled',
        'nesting_timeout',
        'nesting_overloaded',
        'nesting_stale',
        'nesting_interrupted',
    ]
    if (run.error_code && known.includes(run.error_code))
        return getApiErrorMessage(new ApiError(500, run.error_code))
    return 'Не удалось завершить расчёт. Сохранённая раскладка доступна в проекте.'
}

// One queue survives effect replacement (page/surface/revision changes). Stopped
// jobs never start a request and in-flight replies cannot update another scope.
export function historyQueue() {
    let tail = Promise.resolve()
    return (job: () => Promise<void>) => {
        tail = tail.then(job, job)
        return tail
    }
}
export function pollHistory(
    load: (signal: AbortSignal) => Promise<HistoryPage>,
    publish: (page: HistoryPage) => void,
    fail: (error: unknown) => void,
    enqueue: ReturnType<typeof historyQueue>,
    schedule: typeof setTimeout = setTimeout,
    unschedule: typeof clearTimeout = clearTimeout,
) {
    let active = true
    let running = false
    let failures = 0
    let timer: ReturnType<typeof setTimeout> | undefined
    const controller = new AbortController()
    const refresh = () => {
        void enqueue(async () => {
            if (!active) return
            try {
                const page = await load(controller.signal)
                if (!active) return
                failures = 0
                running = page.items.some((run) => run.status === 'running' || run.status === 'queued')
                publish(page)
            } catch (error) {
                if (!active) return
                failures++
                fail(error)
            }
            if (active && running)
                timer = schedule(refresh, Math.min(10000, 2000 * Math.max(1, failures)))
        })
    }
    refresh()
    return () => {
        active = false
        controller.abort()
        if (timer !== undefined) unschedule(timer)
    }
}
