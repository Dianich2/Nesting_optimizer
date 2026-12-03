import { useMemo, useState } from 'react'
import { matchesCollectionItem } from './query'

export function useLocalCollection<T extends { id: number; name: string }>(items: T[], initialSize = 10) {
    const [search, setSearch] = useState('')
    const [requestedPage, setPage] = useState(1)
    const [size, setSize] = useState(initialSize)
    const filtered = useMemo(() => items.filter((item) =>
        matchesCollectionItem(item.name, item.id, search)), [items, search])
    const page = Math.min(requestedPage, Math.max(1, Math.ceil(filtered.length / size)))
    return {
        search, page, size, total: filtered.length,
        items: filtered.slice((page - 1) * size, page * size),
        setPage,
        changeSearch(value: string) { setSearch(value); setPage(1) },
        changeSize(value: number) { setSize(value); setPage(1) },
    }
}
