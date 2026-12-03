import { memo, useEffect, useId, useRef, useState } from 'react'
import type { PolygonGeometry } from '../../features/project-resources/types'
import { fitDrawingView } from '../../features/library/geometryDraft'
import { polygonArea, polygonDimensions, polygonPath } from '../../features/nesting/geometry'
import '../../features/projects/ProjectDialog.css'
import './geometry-preview.css'

const format = (value: number) => value.toLocaleString('ru-RU', { maximumFractionDigits: 2 })

function GeometryShape({ geometry, large = false, label }: {
    geometry: PolygonGeometry
    large?: boolean
    label?: string
}) {
    const aspect = large ? 16 / 9 : 1
    const view = fitDrawingView(geometry, aspect)
    const viewBox = `${view.x} ${view.y} ${view.width} ${view.height}`
    return (
        <svg
            className={large ? 'nesting-pattern-large-svg' : 'nesting-pattern-thumbnail'}
            viewBox={viewBox}
            role={large ? 'img' : undefined}
            aria-label={large ? label : undefined}
            aria-hidden={large ? undefined : true}
            focusable="false"
        >
            <path
                d={polygonPath(geometry)}
                fill="#60a5fa"
                fillOpacity="0.35"
                stroke="#3b82f6"
                strokeWidth={large ? 2.5 : 1.6}
                vectorEffect="non-scaling-stroke"
                fillRule="evenodd"
            />
        </svg>
    )
}

export const GeometryThumbnail = memo(function GeometryThumbnail({ geometry }: { geometry: PolygonGeometry }) {
    return <GeometryShape geometry={geometry} />
})

type PreviewItem = { id: number; name: string; geometry: PolygonGeometry }

export function GeometryPreviewDialog({ item, kind, onClose }: {
    item: PreviewItem
    kind: 'surface' | 'pattern'
    onClose: () => void
}) {
    const dialog = useRef<HTMLDialogElement>(null)
    const titleId = useId()
    const { width, height } = polygonDimensions(item.geometry)
    const area = polygonArea(item.geometry)
    const vertices = item.geometry.exterior.points.length
    const holeVertices = item.geometry.holes.reduce((sum, ring) => sum + ring.points.length, 0)

    useEffect(() => {
        const node = dialog.current
        // StrictMode replays effects in development. Closing here would emit
        // a close event and discard the preview on the second setup.
        // React removes the dialog on unmount; explicit close and Esc remain native.
        if (node && !node.open) node.showModal()
    }, [])

    return (
        <dialog
            ref={dialog}
            className="project-dialog nesting-pattern-dialog"
            aria-labelledby={titleId}
            onClose={(event) => { event.stopPropagation(); onClose() }}
        >
            <div className="project-delete-content">
                <header className="project-dialog-header">
                    <h2 id={titleId}>{item.name}</h2>
                    <p>{kind === 'surface' ? 'Поверхность' : 'Лекало'} №{item.id}</p>
                </header>
                <GeometryShape
                    geometry={item.geometry}
                    large
                    label={`Контур «${item.name}»`}
                />
                <dl className="nesting-pattern-preview-stats">
                    <div><dt>Ширина</dt><dd>{format(width)} ед.</dd></div>
                    <div><dt>Высота</dt><dd>{format(height)} ед.</dd></div>
                    <div><dt>Площадь</dt><dd>{format(area)} кв. ед.</dd></div>
                    <div><dt>Вершин внешнего контура</dt><dd>{vertices}</dd></div>
                    <div><dt>Отверстий</dt><dd>{item.geometry.holes.length}</dd></div>
                    <div><dt>Вершин отверстий</dt><dd>{holeVertices}</dd></div>
                </dl>
                <footer className="project-dialog-actions">
                    <button
                        type="button"
                        className="projects-button"
                        onClick={() => dialog.current?.close()}
                    >
                        Закрыть
                    </button>
                </footer>
            </div>
        </dialog>
    )
}

export function GeometryPreview({ item, kind }: { item: PreviewItem; kind: 'surface' | 'pattern' }) {
    const [open, setOpen] = useState(false)
    return (
        <div className="geometry-preview-inline">
            <GeometryThumbnail geometry={item.geometry} />
            <button type="button" className="collection-button"
                aria-label={`Предпросмотр ${kind === 'surface' ? 'поверхности' : 'лекала'} «${item.name}»`}
                onClick={() => setOpen(true)}>
                Предпросмотр
            </button>
            {open && <GeometryPreviewDialog item={item} kind={kind} onClose={() => setOpen(false)} />}
        </div>
    )
}
