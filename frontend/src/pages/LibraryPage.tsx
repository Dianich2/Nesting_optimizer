import { ConfirmDialog } from '../components/dialogs/ConfirmDialog'
import { useCallback, useState } from 'react'

import { useAuth } from '../features/auth/useAuth'
import type { LibraryKind } from '../features/library/api'
import type { LibraryItem } from '../features/library/types'
import { useRemoteCollection } from '../shared/collections/useRemoteCollection'
import { CollectionPager, CollectionSearch } from '../shared/collections/CollectionControls'
import type { CollectionQuery } from '../shared/collections/query'
import { GeometryPreview } from '../shared/geometry/GeometryPreview'
import {
    createLibraryItem,
    deleteLibraryItem,
    listLibraryItems,
    updateLibraryItem,
} from '../features/library/api'
import { CreateLibraryItemDialog } from '../features/library/CreateLibraryItemDialog'
import type { CreateLibraryItemRequest } from '../features/library/types'

import './LibraryPage.css'

type DialogSelection = { kind: LibraryKind; item?: LibraryItem }

interface LibrarySectionProps {
    kind: LibraryKind
    title: string
    emptyMessage: string
    onAdd: () => void
    onEdit: (kind: LibraryKind, item: LibraryItem) => void
    onDelete: (kind: LibraryKind, item: LibraryItem) => Promise<void>
    deletingKey: string | null
    revision: number
}

function LibrarySection({
    kind,
    title,
    emptyMessage,
    onAdd,
    onEdit,
    onDelete,
    deletingKey,
    revision,
}: LibrarySectionProps) {
    const { authorizedRequest } = useAuth()

    const load = useCallback(({ page, size, search }: CollectionQuery, signal: AbortSignal) =>
        listLibraryItems(authorizedRequest, kind, page, size, search, signal), [authorizedRequest, kind])
    const collection = useRemoteCollection(load, revision)
    const { data, loading, error } = collection

    return (
        <section className="library-panel">
            <header className="library-panel-heading">
                <h2>{title}</h2>
                <div className="library-panel-actions">
                    {data && <span className="library-count">{data.total}</span>}
                    <button type="button" className="library-create-primary" onClick={onAdd}>
                        + Добавить
                    </button>
                </div>
            </header>
            <CollectionSearch label={`Поиск: ${title}`} value={collection.search} onChange={collection.setSearch} />


            {loading ? (
                <p className="library-message" role="status">
                    Загружаем…
                </p>
            ) : error ? (
                <div className="library-feedback" role="alert">
                    <p>{error}</p>
                    <button
                        type="button"
                        className="library-button"
                        onClick={collection.refresh}
                    >
                        Повторить
                    </button>
                </div>
            ) : data && data.items.length === 0 ? (
                <p className="library-message">{collection.search.trim() ? 'Ничего не найдено.' : emptyMessage}</p>
            ) : data ? (
                <>
                    <ul className="library-items">
                        {data.items.map((item) => {
                            const isDeleting = deletingKey === `${kind}:${item.id}`
                            return (
                                <li key={item.id} className="library-item">
                                    <div className="library-item-content">
                                        <strong>{item.name}</strong>
                                        <span className="library-item-details">
                                            Вершин контура: {item.geometry.exterior.points.length}
                                            {item.geometry.holes.length > 0 &&
                                                ` · Отверстий: ${item.geometry.holes.length}`}
                                        </span>
                                    </div>
                                    <GeometryPreview item={item} kind={kind === 'surfaces' ? 'surface' : 'pattern'} />
                                    <div className="library-item-actions">
                                        <span className="library-item-id">№ {item.id}</span>
                                        <button
                                            type="button"
                                            className="library-button"
                                            onClick={() => onEdit(kind, item)}
                                            disabled={deletingKey !== null}
                                        >
                                            Редактировать
                                        </button>
                                        <button
                                            type="button"
                                            className="library-button library-button-danger"
                                            onClick={() => void onDelete(kind, item)}
                                            disabled={deletingKey !== null}
                                        >
                                            {isDeleting ? 'Удаляем…' : 'Удалить'}
                                        </button>
                                    </div>
                                </li>
                            )
                        })}
                    </ul>
                    <CollectionPager label={`Страницы: ${title}`} page={collection.page}
                        size={collection.size} total={data.total} onPage={collection.setPage}
                        onSize={collection.changeSize} />
                </>
            ) : null}
        </section>
    )
}

export function LibraryPage() {
    const { authorizedRequest } = useAuth()
    const [dialogSelection, setDialogSelection] = useState<DialogSelection | null>(null)
    const [deletingKey, setDeletingKey] = useState<string | null>(null)
    const [deleteSelection, setDeleteSelection] = useState<{ kind: LibraryKind; item: LibraryItem } | null>(null)
    const [reloadKey, setReloadKey] = useState(0)

    async function handleSave(data: CreateLibraryItemRequest): Promise<void> {
        if (!dialogSelection) return
        if (dialogSelection.item) {
            await updateLibraryItem(
                authorizedRequest,
                dialogSelection.kind,
                dialogSelection.item.id,
                data,
            )
        } else {
            await createLibraryItem(authorizedRequest, dialogSelection.kind, data)
        }
        setReloadKey((current) => current + 1)
    }

    async function handleDelete(kind: LibraryKind, item: LibraryItem): Promise<void> {
        setDeletingKey(`${kind}:${item.id}`)
        try {
            await deleteLibraryItem(authorizedRequest, kind, item.id)
            setReloadKey((current) => current + 1)
        } finally {
            setDeletingKey(null)
        }
    }

    return (
        <section className="library-page">
            <header className="library-heading">
                <h1>Библиотека</h1>
                <p>
                    Здесь хранятся ваши поверхности и лекала, которые можно использовать в проектах.
                </p>
            </header>

            <div className="library-grid">
                <LibrarySection
                    revision={reloadKey}
                    kind="surfaces"
                    title="Поверхности"
                    emptyMessage="В библиотеке пока нет поверхностей."
                    onAdd={() => setDialogSelection({ kind: 'surfaces' })}
                    onEdit={(kind, item) => setDialogSelection({ kind, item })}
                    onDelete={async (kind, item) => setDeleteSelection({ kind, item })}
                    deletingKey={deletingKey}
                />
                <LibrarySection
                    revision={reloadKey}
                    kind="patterns"
                    title="Лекала"
                    emptyMessage="В библиотеке пока нет лекал."
                    onAdd={() => setDialogSelection({ kind: 'patterns' })}
                    onEdit={(kind, item) => setDialogSelection({ kind, item })}
                    onDelete={async (kind, item) => setDeleteSelection({ kind, item })}
                    deletingKey={deletingKey}
                />
            </div>

            {deleteSelection && (
                <ConfirmDialog title="Удалить элемент библиотеки?"
                    onClose={() => setDeleteSelection(null)}
                    onConfirm={() => handleDelete(deleteSelection.kind, deleteSelection.item)}>
                    <p>Удалить «{deleteSelection.item.name}» из библиотеки?</p>
                    <p>Созданные проектные копии сохранятся.</p>
                </ConfirmDialog>
            )}

            {dialogSelection && (
                <CreateLibraryItemDialog
                    key={`${dialogSelection.kind}:${dialogSelection.item?.id ?? 'new'}`}
                    kind={dialogSelection.kind}
                    initialItem={dialogSelection.item}
                    onClose={() => setDialogSelection(null)}
                    onSave={handleSave}
                />
            )}
        </section>
    )
}
