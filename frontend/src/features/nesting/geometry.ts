import type { PolygonGeometry } from '../project-resources/types'

/** Axis-aligned dimensions of the original, unplaced outer contour. */
export function polygonDimensions(polygon: PolygonGeometry) {
    const points = polygon.exterior.points
    if (points.length === 0) return { width: 0, height: 0 }
    const bounds = polygonBounds(polygon)
    return { width: bounds.maxX - bounds.minX, height: bounds.maxY - bounds.minY }
}

function polygonBounds(polygon: PolygonGeometry) {
    let minX = Infinity, maxX = -Infinity, minY = Infinity, maxY = -Infinity
    for (const point of polygon.exterior.points) {
        minX = Math.min(minX, point.x)
        maxX = Math.max(maxX, point.x)
        minY = Math.min(minY, point.y)
        maxY = Math.max(maxY, point.y)
    }
    return { minX, maxX, minY, maxY }
}

export function polygonPath(polygon: PolygonGeometry): string {
    return [polygon.exterior, ...polygon.holes]
        .filter((ring) => ring.points.length > 0)
        .map((ring) => `M ${ring.points.map((p) => `${p.x} ${p.y}`).join(' L ')} Z`)
        .join(' ')
}

export function polygonArea(polygon: PolygonGeometry): number {
    const areas = [polygon.exterior, ...polygon.holes].map(({ points }) => {
        if (points.length < 3) return 0
        const origin = points[0]
        let twiceArea = 0
        for (let index = 1; index < points.length - 1; index++) {
            const point = points[index]
            const next = points[index + 1]
            twiceArea +=
                (point.x - origin.x) * (next.y - origin.y) -
                (next.x - origin.x) * (point.y - origin.y)
        }
        return Math.abs(twiceArea) / 2
    })
    return Math.max(0, areas[0] - areas.slice(1).reduce((sum, area) => sum + area, 0))
}

export function layoutMetrics(
    surface: PolygonGeometry,
    placements: { geometry: PolygonGeometry; project_pattern_id: number }[],
) {
    const outerArea = polygonArea({ exterior: surface.exterior, holes: [] })
    const surfaceArea = polygonArea(surface)
    const placedArea = placements.reduce((sum, item) => sum + polygonArea(item.geometry), 0)
    const counts: Record<number, number> = {}
    for (const item of placements)
        counts[item.project_pattern_id] = (counts[item.project_pattern_id] ?? 0) + 1
    const bounds = polygonBounds(surface)
    let maxX = bounds.minX, maxY = bounds.minY
    for (const item of placements) {
        const placed = polygonBounds(item.geometry)
        maxX = Math.max(maxX, placed.maxX)
        maxY = Math.max(maxY, placed.maxY)
    }
    const used_width = placements.length ? maxX - bounds.minX : 0
    const used_height = placements.length ? maxY - bounds.minY : 0
    const used_area = used_width * used_height
    const packing_density = used_area > 0 ? placedArea / used_area : null
    const utilization = surfaceArea > 0 ? Math.min(1, Math.max(0, placedArea / surfaceArea)) : 0
    return {
        outerArea,
        holesArea: Math.max(0, outerArea - surfaceArea),
        surfaceArea,
        placedArea,
        freeArea: Math.max(0, surfaceArea - placedArea),
        utilization,
        counts,
        used_width, used_height, used_area, packing_density,
    }
}
