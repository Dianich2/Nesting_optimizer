import { collectionParams } from '../../shared/collections/query'
import type { AuthContextValue } from '../auth/AuthContext'
import type { LibraryListResponse } from './types'
import type { CreateLibraryItemRequest, LibraryItem } from './types'

type AuthorizedRequest = AuthContextValue['authorizedRequest']

export type LibraryKind = 'surfaces' | 'patterns'

export function listLibraryItems(
    request: AuthorizedRequest,
    kind: LibraryKind,
    page = 1,
    pageSize = 20,
    search = '',
    signal?: AbortSignal,
): Promise<LibraryListResponse> {
    const params = collectionParams(page, pageSize, search)

    return request<LibraryListResponse>(`/${kind}?${params.toString()}`, { signal })
}

export function createLibraryItem(
    request: AuthorizedRequest,
    kind: LibraryKind,
    data: CreateLibraryItemRequest,
): Promise<LibraryItem> {
    return request<LibraryItem>(`/${kind}`, {
        method: 'POST',
        body: JSON.stringify(data),
    })
}

/** Both resources use the same PATCH payload: name and/or geometry. */
export function updateLibraryItem(
    request: AuthorizedRequest,
    kind: LibraryKind,
    id: number,
    data: CreateLibraryItemRequest,
): Promise<LibraryItem> {
    return request<LibraryItem>(`/${kind}/${id}`, {
        method: 'PATCH',
        body: JSON.stringify(data),
    })
}

export function deleteLibraryItem(
    request: AuthorizedRequest,
    kind: LibraryKind,
    id: number,
): Promise<void> {
    return request<void>(`/${kind}/${id}`, { method: 'DELETE' })
}
