import { useEffect, useState } from 'react'
import type { RefObject } from 'react'
import { screenToWorld } from './viewport'
import './canvas-interaction.css'

const coordinateFormat = new Intl.NumberFormat('ru-RU', {
    minimumFractionDigits: 2,
    maximumFractionDigits: 2,
    useGrouping: false,
})

function formatCoordinate(value: number) {
    return coordinateFormat.format(value > -0.005 && value < 0.005 ? 0 : value)
}

export function CanvasCoordinates({ canvas }: { canvas: RefObject<SVGSVGElement | null> }) {
    const [coordinates, setCoordinates] = useState<string | null>(null)

    useEffect(() => {
        const svg = canvas.current
        if (!svg) return

        let pointer: { x: number; y: number } | null = null
        let frame = 0
        function update() {
            if (frame) return
            frame = requestAnimationFrame(() => {
                frame = 0
                if (!svg || !pointer) {
                    setCoordinates(null)
                    return
                }
                const bounds = svg.getBoundingClientRect()
                const { x, y } = pointer
                const inside = x >= bounds.left && x < bounds.right && y >= bounds.top && y < bounds.bottom
                const point = inside ? screenToWorld(svg, x, y) : null
                setCoordinates(point ? `X: ${formatCoordinate(point.x)} · Y: ${formatCoordinate(point.y)}` : null)
            })
        }
        function move(event: PointerEvent) {
            if (!event.isPrimary) return
            pointer = { x: event.clientX, y: event.clientY }
            update()
        }
        function leave() {
            pointer = null
            update()
        }
        function end(event: PointerEvent) {
            if (event.pointerType !== 'mouse') leave()
        }

        const resize = new ResizeObserver(update)
        const viewport = new MutationObserver(update)
        resize.observe(svg)
        viewport.observe(svg, { attributes: true, attributeFilter: ['viewBox'] })
        svg.addEventListener('pointerenter', move)
        svg.addEventListener('pointermove', move)
        svg.addEventListener('pointerleave', leave)
        svg.addEventListener('pointercancel', leave)
        svg.addEventListener('pointerup', end)
        window.addEventListener('scroll', update, true)
        return () => {
            resize.disconnect()
            viewport.disconnect()
            cancelAnimationFrame(frame)
            svg.removeEventListener('pointerenter', move)
            svg.removeEventListener('pointermove', move)
            svg.removeEventListener('pointerleave', leave)
            svg.removeEventListener('pointercancel', leave)
            svg.removeEventListener('pointerup', end)
            window.removeEventListener('scroll', update, true)
        }
    }, [canvas])

    return (
        <output className="canvas-coordinates" aria-label="Координаты курсора" aria-live="off">
            {coordinates ?? 'X: — · Y: —'}
        </output>
    )
}
