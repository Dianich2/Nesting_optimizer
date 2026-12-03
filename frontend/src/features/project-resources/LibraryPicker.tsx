import { useCallback, useEffect, useRef, useState } from 'react'
import { useAuth } from '../auth/useAuth'
import { listLibraryItems } from '../library/api'
import type { LibraryKind } from '../library/api'
import { useRemoteCollection } from '../../shared/collections/useRemoteCollection'
import { CollectionPager, CollectionSearch } from '../../shared/collections/CollectionControls'
import type { CollectionQuery } from '../../shared/collections/query'
import { GeometryPreview } from '../../shared/geometry/GeometryPreview'
import { getApiErrorMessage } from '../../shared/api/errorMessages'
import { createProjectResource } from './api'
import '../projects/ProjectDialog.css'

interface Props {
    projectId: number
    kind: LibraryKind
    onClose: () => void
    onAdded: () => void
}

export function LibraryPicker({ projectId, kind, onClose, onAdded }: Props) {
    const { authorizedRequest } = useAuth()
    const dialog = useRef<HTMLDialogElement>(null)
    const pending = useRef(false)
    const mounted = useRef(false)
    const load = useCallback(({ page, size, search }: CollectionQuery, signal: AbortSignal) =>
        listLibraryItems(authorizedRequest, kind, page, size, search, signal), [authorizedRequest, kind])
    const collection = useRemoteCollection(load)
    const { data, loading, error: loadError } = collection
    const [error, setError] = useState<string | null>(null)
    const [busy, setBusy] = useState(false)
    const [scale, setScale] = useState('1')
    const [message, setMessage] = useState('')
    useEffect(() => {
        mounted.current = true
        if (dialog.current && !dialog.current.open) dialog.current.showModal()
        return () => {
            mounted.current = false
        }
    }, [])
    async function add(id: number, name: string) {
        if (pending.current) return
        const value = Number(scale)
        if (!scale.trim() || !Number.isFinite(value) || value <= 0) {
            setError('Укажите положительный масштаб геометрии.')
            return
        }
        pending.current = true
        setBusy(true)
        setMessage('')
        setError(null)
        try {
            const item = await createProjectResource(authorizedRequest, projectId, kind, id, value)
            if (!mounted.current) return
            setMessage(`Добавлен экземпляр «${name}» №${item.id}. Можно добавить ещё один.`)
            onAdded()
        } catch (caught) {
            if (!mounted.current) return
            setError(getApiErrorMessage(caught))
        } finally {
            pending.current = false
            if (mounted.current) setBusy(false)
        }
    }
    return (
        <dialog
            ref={dialog}
            className="project-dialog"
            aria-labelledby="library-picker-title"
            onClose={onClose}
            onCancel={(event) => {
                if (pending.current) event.preventDefault()
            }}
        >
            <div className="project-delete-content">
                <h2 id="library-picker-title">
                    {kind === 'surfaces' ? 'Поверхности библиотеки' : 'Лекала библиотеки'}
                </h2>
                <p>Каждое добавление создаёт независимый экземпляр в проекте.</p>
                <label>
                    Масштаб геометрии{' '}
                    <input
                        type="number"
                        step="any"
                        min="0"
                        value={scale}
                        disabled={busy}
                        onChange={(event) => setScale(event.target.value)}
                    />
                </label>
                <CollectionSearch label="Поиск в библиотеке" value={collection.search}
                    onChange={collection.setSearch} disabled={busy} />
                {error && <p role="alert">{error}</p>}
                {loadError && !loading && (
                    <div role="alert">
                        <p>{loadError}</p>
                        <button type="button" disabled={busy} onClick={collection.refresh}>
                            Повторить загрузку
                        </button>
                    </div>
                )}
                {message && <p role="status">{message}</p>}
                {loading && <p role="status">Загружаем библиотеку…</p>}
                {data && !loading && !loadError && (
                    <>
                        {data.items.length === 0 && <p>{collection.search.trim() ? 'Ничего не найдено.' : 'Библиотека пуста.'}</p>}
                        <ul className="project-resource-list">
                            {data.items.map((item) => (
                                <li key={item.id} className="project-resource-item">
                                    <span>
                                        {item.name} · № {item.id}
                                    </span>
                                    <GeometryPreview item={item} kind={kind === 'surfaces' ? 'surface' : 'pattern'} />
                                    <button
                                        type="button"
                                        className="projects-button"
                                        disabled={busy}
                                        onClick={() => void add(item.id, item.name)}
                                    >
                                        Добавить
                                    </button>
                                </li>
                            ))}
                        </ul>
                        <CollectionPager label="Страницы библиотеки" page={collection.page}
                        size={collection.size} total={data.total} onPage={collection.setPage}
                        onSize={collection.changeSize} disabled={busy} />
                    </>
                )}
                <button
                    type="button"
                    className="projects-button"
                    disabled={busy}
                    onClick={() => dialog.current?.close()}
                >
                    Закрыть
                </button>
            </div>
        </dialog>
    )
}
