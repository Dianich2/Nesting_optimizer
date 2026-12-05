import { useCallback, useLayoutEffect, useRef, useState } from 'react'
import type { KeyboardEvent, PointerEvent } from 'react'

const storageKey = 'nesting.history-width.v1'
const minHistory = 316
const minCanvas = 256
const separatorWidth = 10
const keyboardStep = 24

interface WidthRange {
    min: number
    max: number
    initial: number
}

export function historyWidthRange(workspace: number, sidebar: number): WidthRange | null {
    const max = Math.floor(workspace) - Math.ceil(sidebar) - separatorWidth - minCanvas
    if (!Number.isFinite(max) || workspace <= 700 || sidebar < 0 || max < minHistory) return null
    return { min: minHistory, max, initial: Math.round(workspace * 0.48) }
}

export function clampHistoryWidth(width: number | null, range: WidthRange): number {
    const target = typeof width === 'number' && Number.isFinite(width) ? width : range.initial
    return Math.max(range.min, Math.min(range.max, target))
}

export function parseHistoryWidth(stored: string | null): number | null {
    if (!stored || !/^\d+$/.test(stored)) return null
    const value = Number(stored)
    return Number.isSafeInteger(value) && value >= minHistory ? value : null
}

interface Drag {
    element: HTMLElement
    pointer: number
    startX: number
    startWidth: number
    width: number
}

export function useHistoryPanel(active: boolean, expanded: boolean, ready: boolean) {
    const workspaceRef = useRef<HTMLDivElement>(null)
    const patternsRef = useRef<HTMLElement>(null)
    const [range, setRange] = useState<WidthRange | null>(null)
    const [preferred, setPreferred] = useState(() => {
        try { return parseHistoryWidth(localStorage.getItem(storageKey)) } catch { return null }
    })
    const drag = useRef<Drag | null>(null)
    const [draftWidth, setDraftWidth] = useState<number | null>(null)

    useLayoutEffect(() => {
        const workspace = workspaceRef.current
        const patterns = patternsRef.current
        if (!workspace || !patterns) return
        const observer = new ResizeObserver(() => {
            const next = historyWidthRange(workspace.clientWidth, patterns.getBoundingClientRect().width)
            setRange(next)
        })
        observer.observe(workspace)
        observer.observe(patterns)
        return () => observer.disconnect()
    }, [ready])

    const layout = !active ? undefined : !range ? 'compact' : expanded ? 'expanded' : 'split'
    const split = layout === 'split'
    const width = range ? clampHistoryWidth(draftWidth ?? preferred, range) : 0

    const releaseDrag = useCallback(() => {
        const current = drag.current
        if (!current) return
        drag.current = null
        setDraftWidth(null)
        if (current.element.hasPointerCapture(current.pointer))
            current.element.releasePointerCapture(current.pointer)
    }, [])

    // A changed workspace can clamp the displayed width without changing the saved preference.
    const maxWidth = range?.max
    useLayoutEffect(() => releaseDrag, [split, maxWidth, releaseDrag])

    function saveWidth(value: number) {
        setPreferred(value)
        try { localStorage.setItem(storageKey, String(value)) } catch { /* The in-memory width still applies. */ }
    }

    function start(event: PointerEvent<HTMLDivElement>) {
        if (!split || !event.isPrimary || event.button !== 0 || drag.current) return
        event.preventDefault()
        event.currentTarget.focus({ preventScroll: true })
        event.currentTarget.setPointerCapture(event.pointerId)
        drag.current = {
            element: event.currentTarget, pointer: event.pointerId,
            startX: event.clientX, startWidth: width, width,
        }
        setDraftWidth(width)
    }

    function move(event: PointerEvent<HTMLDivElement>) {
        const current = drag.current
        if (!current || current.pointer !== event.pointerId || !range) return
        current.width = clampHistoryWidth(Math.round(current.startWidth + current.startX - event.clientX), range)
        setDraftWidth(current.width)
    }

    function finish(event: PointerEvent<HTMLDivElement>) {
        const current = drag.current
        if (!current || current.pointer !== event.pointerId) return
        if (range) {
            const next = clampHistoryWidth(current.width, range)
            if (next !== current.startWidth) saveWidth(next)
        }
        releaseDrag()
    }

    function cancel(event: PointerEvent<HTMLDivElement>) {
        if (drag.current?.pointer === event.pointerId) releaseDrag()
    }

    function keyboard(event: KeyboardEvent<HTMLDivElement>) {
        if (!split || !range || drag.current) return
        let next: number
        switch (event.key) {
            case 'ArrowLeft': next = width + keyboardStep; break
            case 'ArrowRight': next = width - keyboardStep; break
            case 'Home': next = range.min; break
            case 'End': next = range.max; break
            default: return
        }
        event.preventDefault()
        const resized = clampHistoryWidth(next, range)
        if (resized !== width) saveWidth(resized)
    }

    return {
        layout, width, workspaceRef, patternsRef,
        separator: split && range ? {
            'aria-valuemin': range.min,
            'aria-valuemax': range.max,
            'aria-valuenow': width,
            'data-dragging': draftWidth !== null,
            onPointerDown: start,
            onPointerMove: move,
            onPointerUp: finish,
            onPointerCancel: cancel,
            onLostPointerCapture: cancel,
            onKeyDown: keyboard,
        } : null,
    }
}
