import { Link } from 'react-router'
import { ConfirmDialog } from '../../components/dialogs/ConfirmDialog'
import { CreateLibraryItemDialog } from '../library/CreateLibraryItemDialog'
import { LibraryPicker } from './LibraryPicker'
import { updateProjectResource, deleteProjectResource } from './api'
import { useCallback, useState } from 'react'

import { useAuth } from '../auth/useAuth'
import { useRemoteCollection } from '../../shared/collections/useRemoteCollection'
import { CollectionPager, CollectionSearch } from '../../shared/collections/CollectionControls'
import type { CollectionQuery } from '../../shared/collections/query'
import { GeometryPreview } from '../../shared/geometry/GeometryPreview'

import { listProjectPatterns, listProjectSurfaces } from './api'

import type { ProjectResource } from './types'

import './ProjectResources.css'

type ResourceKind = 'surfaces' | 'patterns'

interface ResourceListProps {
    projectId: number
    kind: ResourceKind
    title: string
    emptyMessage: string
}

function ResourceList({ projectId, kind, title, emptyMessage }: ResourceListProps) {
    const { authorizedRequest } = useAuth()

    const [picker, setPicker] = useState(false)
    const [editing, setEditing] = useState<ProjectResource | null>(null)
    const [deleting, setDeleting] = useState<ProjectResource | null>(null)
    const list = kind === 'surfaces' ? listProjectSurfaces : listProjectPatterns
    const load = useCallback(({ page, size, search }: CollectionQuery, signal: AbortSignal) =>
        list(authorizedRequest, projectId, page, size, search, signal), [authorizedRequest, list, projectId])
    const collection = useRemoteCollection<ProjectResource>(load)
    const { data, loading: isLoading, error } = collection

    return (
        <section className="project-resource-panel">
            <header className="project-resource-header">
                <h3>{title}</h3>
                <button type="button" className="projects-button" onClick={() => setPicker(true)}>
                    Добавить из библиотеки
                </button>

                {data && <span className="project-resource-count">{data.total}</span>}
            </header>
            <CollectionSearch label={`Поиск: ${title}`} value={collection.search} onChange={collection.setSearch} />


            {isLoading ? (
                <p className="project-resource-message" role="status">
                    Загружаем…
                </p>
            ) : error ? (
                <div className="project-resource-feedback" role="alert">
                    <p>{error}</p>

                    <button
                        type="button"
                        className="projects-button"
                        onClick={collection.refresh}
                    >
                        Повторить
                    </button>
                </div>
            ) : data && data.items.length === 0 ? (
                <p className="project-resource-message">{collection.search.trim() ? 'Ничего не найдено.' : emptyMessage}</p>
            ) : data ? (
                <>
                    <ul className="project-resource-list">
                        {data.items.map((item) => (
                            <li key={item.id} className="project-resource-item">
                                <div className="project-resource-details">
                                    <span className="project-resource-name">{item.name}</span>
                                    <span className="project-resource-id">
                                        Экземпляр № {item.id}
                                    </span>
                                </div>
                                <GeometryPreview item={item} kind={kind === 'surfaces' ? 'surface' : 'pattern'} />
                                <div className="project-resource-actions">
                                    {kind === 'surfaces' && (
                                        <Link
                                            className="project-resource-open"
                                            to={`/projects/${projectId}/surfaces/${item.id}/nesting`}
                                        >
                                            Открыть раскрой <span aria-hidden="true">→</span>
                                        </Link>
                                    )}
                                    <button
                                        type="button"
                                        className="projects-button"
                                        onClick={() => setEditing(item)}
                                    >
                                        Редактировать
                                    </button>
                                    <button
                                        type="button"
                                        className="projects-button"
                                        onClick={() => setDeleting(item)}
                                    >
                                        Удалить
                                    </button>
                                </div>
                            </li>
                        ))}
                    </ul>

                    <CollectionPager label={`Страницы: ${title}`} page={collection.page}
                        size={collection.size} total={data.total} onPage={collection.setPage}
                        onSize={collection.changeSize} />
                </>
            ) : null}
            {picker && (
                <LibraryPicker
                    projectId={projectId}
                    kind={kind}
                    onClose={() => setPicker(false)}
                    onAdded={collection.refresh}
                />
            )}
            {editing && (
                <CreateLibraryItemDialog
                    kind={kind}
                    initialItem={editing}
                    onClose={() => setEditing(null)}
                    onSave={async (data) => {
                        const geometryChanged =
                            JSON.stringify(data.geometry) !== JSON.stringify(editing.geometry)
                        await updateProjectResource(
                            authorizedRequest,
                            projectId,
                            kind,
                            editing.id,
                            {
                                name: data.name,
                                ...(geometryChanged ? { geometry: data.geometry } : {}),
                            },
                        )
                        collection.refresh()
                    }}
                />
            )}
            {deleting && (
                <ConfirmDialog
                    title="Удалить экземпляр из проекта?"
                    onClose={() => setDeleting(null)}
                    onConfirm={async () => {
                        await deleteProjectResource(authorizedRequest, projectId, kind, deleting.id)
                        collection.refresh()
                    }}
                >
                    <p>
                        Удалить «{deleting.name}», экземпляр № {deleting.id}?
                    </p>
                    <p>
                        Сначала удалите все размещения, использующие этот экземпляр. Библиотечный
                        оригинал и остальные экземпляры сохранятся.
                    </p>
                </ConfirmDialog>
            )}
        </section>
    )
}

interface ProjectResourcesProps {
    projectId: number
}

export function ProjectResources({ projectId }: ProjectResourcesProps) {
    return (
        <div className="project-resources">
            <ResourceList
                key={`surfaces-${projectId}`}
                projectId={projectId}
                kind="surfaces"
                title="Поверхности"
                emptyMessage="В этом проекте пока нет поверхностей."
            />

            <ResourceList
                key={`patterns-${projectId}`}
                projectId={projectId}
                kind="patterns"
                title="Лекала"
                emptyMessage="В этом проекте пока нет лекал."
            />
        </div>
    )
}
