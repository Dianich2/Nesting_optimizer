import { useCallback, useEffect, useRef } from 'react'
import { CollectionPager, CollectionSearch } from '../../shared/collections/CollectionControls'
import { useRemoteCollection } from '../../shared/collections/useRemoteCollection'
import type { CollectionQuery } from '../../shared/collections/query'
import { listProjectSurfaces } from '../project-resources/api'
import type { Request } from './api'
import { GeometryPreview } from '../../shared/geometry/GeometryPreview'

export function SurfacePicker({ request, projectId, selected, onSelect, onClose }: {
    request: Request
    projectId: number
    selected: number
    onSelect: (id: number) => void
    onClose: () => void
}) {
    const ref = useRef<HTMLDialogElement>(null)
    const load = useCallback(({ page, size, search }: CollectionQuery, signal: AbortSignal) =>
        listProjectSurfaces(request, projectId, page, size, search, signal), [request, projectId])
    const list = useRemoteCollection(load)
    const data = list.loading ? undefined : list.data
    useEffect(() => {
        if (ref.current && !ref.current.open) ref.current.showModal()
    }, [])

    return (
        <dialog ref={ref} className="project-dialog" aria-label="Выбор поверхности" onClose={onClose}>
            <div className="project-delete-content">
                <h2>Выбор поверхности</h2>
                <CollectionSearch label="Поиск поверхности" value={list.search} onChange={list.setSearch} />
                {list.loading && <p role="status">Загружаем поверхности…</p>}
                {list.error && <p role="alert">{list.error}{' '}
                    <button type="button" onClick={list.refresh}>Повторить</button>
                </p>}
                <ul className="project-resource-list">
                    {data?.items.map((item) => (
                        <li key={item.id} className="project-resource-item">
                            <span>{item.name} · №{item.id}</span>
                            <GeometryPreview item={item} kind="surface" />
                            <button type="button" className="collection-button" disabled={selected === item.id}
                                aria-label={`Открыть поверхность №${item.id}`}
                                onClick={() => { ref.current?.close(); onSelect(item.id) }}>
                                {selected === item.id ? 'Текущая' : 'Открыть'}
                            </button>
                        </li>
                    ))}
                </ul>
                {data?.total === 0 && <p>Поверхности не найдены.</p>}
                {data && <CollectionPager label="Страницы поверхностей" page={list.page} size={list.size}
                    total={data.total} onPage={list.setPage} onSize={list.changeSize} />}
                <button type="button" className="projects-button" onClick={() => ref.current?.close()}>
                    Закрыть
                </button>
            </div>
        </dialog>
    )
}
