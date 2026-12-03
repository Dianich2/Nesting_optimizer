export interface PlacementPose {
    project_pattern_id: number
    x: number
    y: number
    rotation: number
}

export interface PlacementChange {
    id: number
    before: PlacementPose | null
    after: PlacementPose | null
    bulk?: {
        items: (PlacementPose & { id: number; pattern_version: string })[]
        emptyVersion: string
        selected: number | null
    }
}

export interface PlacementHistory {
    undo: PlacementChange[]
    redo: PlacementChange[]
}

export function recordPlacement(
    history: PlacementHistory,
    change: PlacementChange,
): PlacementHistory {
    return { undo: [...history.undo, change], redo: [] }
}

export function confirmReplay(
    history: PlacementHistory,
    direction: 'undo' | 'redo',
    newID: number,
): PlacementHistory {
    const reversed = direction === 'undo' ? 'redo' : 'undo'
    const change = history[direction].at(-1)
    if (!change) return history
    const next = {
        ...history,
        [direction]: history[direction].slice(0, -1),
        [reversed]: [...history[reversed], change],
    }
    if (newID === change.id) return next
    return remapPlacementHistory(next, new Map([[change.id, newID]]))
}

export function remapPlacementHistory(history: PlacementHistory, ids: Map<number, number>): PlacementHistory {
    function remap(change: PlacementChange): PlacementChange {
        if (!change.bulk) return { ...change, id: ids.get(change.id) ?? change.id }
        const { bulk } = change
        return { ...change, bulk: {
            ...bulk,
            selected: bulk.selected === null ? null : ids.get(bulk.selected) ?? bulk.selected,
            items: bulk.items.map((item) => ({ ...item, id: ids.get(item.id) ?? item.id })),
        } }
    }
    return { undo: history.undo.map(remap), redo: history.redo.map(remap) }
}
