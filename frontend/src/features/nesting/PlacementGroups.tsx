import { useMemo, useState } from 'react'
import { CollectionPager, CollectionSearch } from '../../shared/collections/CollectionControls'
import { matchesCollectionItem } from '../../shared/collections/query'
import { GeometryThumbnail } from '../../shared/geometry/GeometryPreview'
import type { Placement } from './api'
import type { ProjectPattern } from '../project-resources/types'

interface Group {
    id: number
    label: string
    pattern?: ProjectPattern
    placements: Placement[]
}

const PAGE_SIZE = 10
function pageOf(index: number) { return Math.floor(Math.max(index, 0) / PAGE_SIZE) + 1 }

function PlacementGroup({ group, selected, initialOpen, disabled, onSelect }: {
    group: Group
    selected: number | null
    initialOpen: boolean
    disabled: boolean
    onSelect: (id: number) => void
}) {
    const [open, setOpen] = useState(initialOpen)
    const [requestedPage, setPage] = useState(() => pageOf(group.placements.findIndex((item) => item.id === selected)))
    const page = Math.min(requestedPage, pageOf(group.placements.length - 1))
    return (
        <div className="nesting-placement-group">
            <button type="button" className="nesting-group-toggle" aria-expanded={open} onClick={() => setOpen(!open)}>
                {group.pattern && <GeometryThumbnail geometry={group.pattern.geometry} />}
                <span>{group.label} · №{group.id} · {group.placements.length} шт.</span>
            </button>
            {open && (
                <div className="nesting-group-items">
                    {group.placements.slice((page - 1) * PAGE_SIZE, page * PAGE_SIZE).map((item) => (
                        <button key={item.id} type="button" disabled={disabled}
                            aria-pressed={selected === item.id} onClick={() => onSelect(item.id)}>
                            №{item.id} · лекало №{group.id}
                        </button>
                    ))}
                    {group.placements.length > PAGE_SIZE && (
                        <CollectionPager label={`Размещения лекала №${group.id}`} page={page}
                            size={PAGE_SIZE} total={group.placements.length} onPage={setPage} />
                    )}
                </div>
            )}
        </div>
    )
}

export function PlacementGroups({ placements, patterns, selected, disabled, onSelect }: {
    placements: Placement[]
    patterns: ProjectPattern[]
    selected: number | null
    disabled: boolean
    onSelect: (id: number) => void
}) {
    const [search, setSearch] = useState('')
    const [navigation, setNavigation] = useState({ selected, page: 1, revision: 0 })
    const groups = useMemo(() => {
        const byPattern = new Map(patterns.map((pattern) => [pattern.id, pattern]))
        const result = new Map<number, Group>()
        for (const item of placements) {
            if (search.trim() && !matchesCollectionItem(byPattern.get(item.project_pattern_id)?.name ?? '', item.project_pattern_id, search)
                && String(item.id) !== search.trim().replace(/^#/, '')) continue
            const id = item.project_pattern_id
            const pattern = byPattern.get(id)
            const group = result.get(id) ?? { id, label: pattern?.name ?? 'Лекало', pattern, placements: [] }
            group.placements.push(item)
            result.set(id, group)
        }
        return [...result.values()]
    }, [placements, patterns, search])
    const selectedGroup = groups.findIndex((group) => group.placements.some((item) => item.id === selected))
    if (navigation.selected !== selected) {
        setNavigation({ selected, page: selectedGroup < 0 ? navigation.page : pageOf(selectedGroup), revision: navigation.revision + 1 })
    }
    function revealSelection() {
        setSearch('')
        setNavigation({ selected: null, page: 1, revision: navigation.revision + 1 })
    }
    const page = Math.min(navigation.page, pageOf(groups.length - 1))
    return (
        <>
            <h3>Размещения</h3>
            <CollectionSearch label="Поиск размещений" value={search}
                onChange={(value) => { setSearch(value); setNavigation({ selected, page: 1, revision: navigation.revision }) }} />
            {selectedGroup < 0 && selected !== null && selected > 0 && search.trim() && (
                <button type="button" onClick={revealSelection}>Показать выбранное</button>
            )}
            {groups.slice((page - 1) * PAGE_SIZE, page * PAGE_SIZE).map((group) => {
                const active = group.placements.some((item) => item.id === selected)
                return <PlacementGroup key={active ? `${group.id}:${navigation.revision}` : group.id}
                    group={group} selected={selected} initialOpen={active || groups.length === 1}
                    disabled={disabled} onSelect={onSelect} />
            })}
            {groups.length > PAGE_SIZE && <CollectionPager label="Группы размещений" page={page}
                size={PAGE_SIZE} total={groups.length}
                onPage={(value) => setNavigation({ ...navigation, page: value })} />}
            {search.trim() && !groups.length && <p>Размещения не найдены.</p>}
        </>
    )
}
