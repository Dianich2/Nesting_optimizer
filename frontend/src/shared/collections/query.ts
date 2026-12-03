export interface CollectionQuery {
    page: number
    size: number
    search: string
    sort?: string
}

export function collectionParams(page: number, size: number, search = '', sort = '') {
    const params = new URLSearchParams({ page: String(page), page_size: String(size) })
    if (search) params.set('q', search)
    if (sort) params.set('sort', sort)
    return params
}

export function matchesCollectionItem(name: string, id: number, search: string) {
    const query = search.trim().toLocaleLowerCase('ru-RU')
    return !query || name.toLocaleLowerCase('ru-RU').includes(query)
        || String(id) === query.replace(/^#/, '')
}
