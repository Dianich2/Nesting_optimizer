import { useEffect, useState } from 'react'
import { getApiErrorMessage } from '../api/errorMessages'
import type { CollectionQuery } from './query'

interface Page<T> {
    items: T[]
    page: number
    page_size: number
    total: number
    total_pages: number
}

export function useRemoteCollection<T>(
    load: (query: CollectionQuery, signal: AbortSignal) => Promise<Page<T>>,
    revision = 0,
) {
    const [page, setPage] = useState(1)
    const [size, setSize] = useState(20)
    const [search, setSearch] = useState('')
    const [appliedSearch, setAppliedSearch] = useState('')
    const [sort, setSort] = useState('')
    const [reload, setReload] = useState(0)
    const [state, setState] = useState<{ key: string; load: typeof load; data?: Page<T>; error?: string }>()
    const key = JSON.stringify([page, size, appliedSearch, sort, reload, revision])
    const current = state?.key === key && state.load === load ? state : null

    useEffect(() => {
        const timer = window.setTimeout(() => {
            if (search.trim() === appliedSearch) return
            setPage(1)
            setAppliedSearch(search.trim())
        }, 250)
        return () => window.clearTimeout(timer)
    }, [search, appliedSearch])

    useEffect(() => {
        const controller = new AbortController()
        void load({ page, size, search: appliedSearch, sort }, controller.signal).then(
            (result) => {
                if (controller.signal.aborted) return
                const lastPage = Math.max(1, result.total_pages)
                if (page > lastPage) {
                    setPage(lastPage)
                    return
                }
                setState({ key, load, data: result })
            },
            (caught: unknown) => {
                if (controller.signal.aborted) return
                setState({ key, load, error: getApiErrorMessage(caught) })
            },
        )
        return () => controller.abort()
    }, [load, page, size, appliedSearch, sort, key])

    return {
        data: current?.data, search, setSearch,
        loading: !current || search.trim() !== appliedSearch, error: current?.error,
        page, setPage, size, sort,
        changeSize(value: number) { setSize(value); setPage(1) },
        changeSort(value: string) { setSort(value); setPage(1) },
        refresh() { setReload((value) => value + 1) },
    }
}
