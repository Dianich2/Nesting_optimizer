import { parseQuantityDrafts } from '../features/nesting/quantityDraft'
import { draftKeyAction, parseDraftRotation } from '../features/nesting/placementDraft'
import { placementIssue, transformPattern } from '../features/nesting/manualPlacement'
import { ManualDraftDialog } from '../features/nesting/ManualDraftDialog'
import { isPendingSaveScope } from '../features/nesting/saveRecovery'
import type { SaveOutcome } from '../features/nesting/saveRecovery'
import {
    parseNestingAngles,
    validateNestingRequest,
} from '../features/nesting/nestingValidation'
import { confirmReplay, recordPlacement, remapPlacementHistory } from '../features/nesting/placementHistory'
import type { PlacementChange, PlacementHistory, PlacementPose } from '../features/nesting/placementHistory'
import { NestingHistory } from '../features/nesting/NestingHistory'
import { useHistoryPanel } from '../features/nesting/useHistoryPanel'
import { downloadLayout, exportLayoutSVG } from '../features/nesting/exportLayout'
import {
    readPendingNesting,
    runNesting,
    reconcileSavedNesting,
} from '../features/nesting/runNesting'
import type { PendingNesting, PendingSave } from '../features/nesting/runNesting'
import { useEffect, useEffectEvent, useMemo, useRef, useState } from 'react'
import type { CSSProperties } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { useAuth } from '../features/auth/useAuth'
import { getApiErrorMessage } from '../shared/api/errorMessages'
import type { ProjectSurface, ProjectPattern } from '../features/project-resources/types'
import { listProjectSurfaces } from '../features/project-resources/api'
import { allProjectPatterns } from '../features/nesting/api'
import type { Placement, PlacementCollection, NestingOperationStatus, NestingRequest, NestingResult } from '../features/nesting/api'
import { NestingCanvas } from '../features/nesting/NestingCanvas'
import { PlacementProperties } from '../features/nesting/PlacementProperties'
import { GeometryPreviewDialog, GeometryThumbnail } from '../shared/geometry/GeometryPreview'
import { CollectionPager, CollectionSearch } from '../shared/collections/CollectionControls'
import { useLocalCollection } from '../shared/collections/useLocalCollection'
import { PlacementGroups } from '../features/nesting/PlacementGroups'
import { SurfacePicker } from '../features/nesting/SurfacePicker'

import { layoutMetrics } from '../features/nesting/geometry'
import { ConfirmDialog } from '../components/dialogs/ConfirmDialog'
import './NestingPage.css'

const format = (value: number) => value.toLocaleString('ru-RU', { maximumFractionDigits: 2 })
const algorithms = {
    baseline: 'Базовый',
    nfp_greedy: 'Жадный NFP',
    genetic: 'Генетический',
    simulated_annealing: 'Имитация отжига',
    hybrid: 'Гибридный',
}

function elapsed(from: number, to: number) {
    const seconds = Math.max(0, Math.floor((to - from) / 1000))
    const units = [Math.floor(seconds / 3600), Math.floor(seconds / 60) % 60, seconds % 60]
    return units.map((value) => String(value).padStart(2, '0')).join(':')
}

function ExecutionProgress({ request, job }: { request?: NestingRequest; job?: NestingOperationStatus }) {
    const [opened] = useState(() => Date.now())
    const [now, setNow] = useState(opened)
    useEffect(() => {
        const timer = setInterval(() => setNow(Date.now()), 1000)
        return () => clearInterval(timer)
    }, [])
    const algorithm = job?.algorithm ?? request?.algorithm
    const asked = job?.requested_count ?? request?.patterns.reduce((n, p) => n + p.quantity, 0)
    const accepted = job?.accepted_at ? Date.parse(job.accepted_at) : opened
    const started = job?.computation_started_at ? Date.parse(job.computation_started_at) : null
    return (
        <span>
            {algorithm ? `${algorithms[algorithm as keyof typeof algorithms] ?? algorithm} · ` : ''}
            {asked !== undefined ? `запрошено ${asked} · ` : ''}
            {job?.status === 'queued'
                ? `Ожидание ${elapsed(accepted, now)}`
                : started === null
                  ? `Прошло ${elapsed(accepted, now)}`
                  : `Ожидание ${elapsed(accepted, started)} · Работа ${elapsed(started, now)}`}
        </span>
    )
}

export function NestingPage() {
    const { user } = useAuth()
    const { projectId = '', surfaceId = '' } = useParams()
    if (!user) return <p role="status">Проверяем сеанс…</p>
    if (
        ![projectId, surfaceId].every(
            (value) => /^[1-9]\d*$/.test(value) && Number.isSafeInteger(Number(value)),
        )
    ) {
        return <p role="alert">Некорректный адрес раскроя.</p>
    }
    return (
        <Workspace
            key={`${user.id}:${projectId}:${surfaceId}`}
            userId={user.id}
            projectId={Number(projectId)}
            surfaceId={Number(surfaceId)}
        />
    )
}

type ManualDraft = {
    id: number // -1 denotes a new, not-yet-created placement
    kind: 'new' | 'existing'
    pose: PlacementPose
    notice?: string
}

type WorkspaceActivity =
    | { kind: 'idle' | 'loading' | 'manual' | 'syncing' | 'recovering' }
    | {
          kind: 'calculating_saved'
          key: string
          cancelling: boolean
      }

function Workspace({
    projectId,
    surfaceId,
    userId,
}: {
    projectId: number
    surfaceId: number
    userId: number
}) {
    const { authorizedRequest } = useAuth()
    const navigate = useNavigate()
    const base = `/projects/${projectId}/surfaces/${surfaceId}`
    const storageKey = `nesting.pending:${userId}:${base}`
    const [operation, setOperation] = useState(() =>
        readPendingNesting(storageKey, userId, projectId, surfaceId),
    )
    const [statusOnlyUnknown, setStatusOnlyUnknown] = useState(false)
    const [dismissPending, setDismissPending] = useState(false)
    const [surfacePicker, setSurfacePicker] = useState(false)
    const [onlyChosen, setOnlyChosen] = useState(false)
    const [surfaceCount, setSurfaceCount] = useState(0)
    const [projectName, setProjectName] = useState('')
    const [surface, setSurface] = useState<ProjectSurface | null>(null)
    const [patterns, setPatterns] = useState<ProjectPattern[]>([])
    const [patternPreview, setPatternPreview] = useState<ProjectPattern | null>(null)
    const [history, setHistory] = useState<PlacementHistory>({ undo: [], redo: [] })
    const [placements, setPlacements] = useState<Placement[]>([])
    const [error, setError] = useState<string | null>(null)
    const [syncError, setSyncError] = useState<string | null>(null)
    const [refreshRequired, setRefreshRequired] = useState(false)
    const [reload, setReload] = useState(0)
    const [activity, setActivity] = useState<WorkspaceActivity>({ kind: 'loading' })
    const [backgroundEnabled, setBackgroundEnabled] = useState(false)
    const [job, setJob] = useState<{ key: string; details: NestingOperationStatus; cancelling: boolean } | null>(null)
    const jobKey = job?.key
    const loadingWorkspace = activity.kind === 'loading'
    const busy = activity.kind !== 'idle' || !!job
    const execution = job ?? ('key' in activity ? activity : null)
    const cancelling = execution?.cancelling ?? false
    const [patternsOpen, setPatternsOpen] = useState(() => window.innerWidth > 700)
    const [inspectorOpen, setInspectorOpen] = useState(() => window.innerWidth > 700)
    const [panel, setPanel] = useState<'properties' | 'automatic' | 'history'>('properties')
    const [historyExpanded, setHistoryExpanded] = useState(false)
    const panelToggle = useRef<HTMLButtonElement>(null)
    const historyPanel = useHistoryPanel(inspectorOpen && panel === 'history', historyExpanded, surface !== null)
    const closeCompactPanels = useEffectEvent(() => {
        if (inspectorOpen && panel === 'history') return
        setPatternsOpen(false)
        setInspectorOpen(false)
    })
    useEffect(() => {
        const compact = window.matchMedia('(max-width: 700px)')
        const closePanels = () => {
            if (compact.matches) closeCompactPanels()
        }
        compact.addEventListener('change', closePanels)
        return () => compact.removeEventListener('change', closePanels)
    }, [])
    function selectPanel(section: typeof panel) {
        if (section !== 'history') setHistoryExpanded(false)
        setPanel(section)
    }
    function closeInspector() {
        setHistoryExpanded(false)
        setInspectorOpen(false)
    }
    function openInspector(section: 'properties' | 'automatic' | 'history') {
        if (window.matchMedia('(max-width: 700px)').matches) setPatternsOpen(false)
        setInspectorOpen(true)
        selectPanel(section)
    }

    const pending = useRef(false)
    const [selected, setSelected] = useState<number | null>(null)
    const [manualDraft, setManualDraft] = useState<ManualDraft | null>(null)
    const [manualFormRevision, setManualFormRevision] = useState(0)
    const [showDraftDecision, setShowDraftDecision] = useState(false)
    const deferredManualAction = useRef<(() => void) | null>(null)
    function requestManualTransition(action: () => void) {
        if (!manualDraft) { action(); return }
        deferredManualAction.current = action
        setShowDraftDecision(true)
    }
    function finishManualTransition() {
        const action = deferredManualAction.current
        deferredManualAction.current = null
        setManualDraft(null)
        setShowDraftDecision(false)
        setSelected(null)
        action?.()
    }
    useEffect(() => {
        if (!manualDraft) return
        const warn = (event: BeforeUnloadEvent) => { event.preventDefault(); event.returnValue = '' }
        window.addEventListener('beforeunload', warn)
        return () => window.removeEventListener('beforeunload', warn)
    }, [manualDraft])
    const [patternId, setPatternId] = useState<number | null>(null)
    const [adding, setAdding] = useState(false)
    const [draftRotation, setDraftRotation] = useState(0)
    const [draftRotationText, setDraftRotationText] = useState('0')
    function changeDraftRotation(raw: string) {
        setDraftRotationText(raw)
        const angle = parseDraftRotation(raw)
        if (angle !== null) setDraftRotation(angle)
    }
    const [deleting, setDeleting] = useState(false)
    const [clearConfirmation, setClearConfirmation] = useState<Placement[] | null>(null)
    const [algorithm, setAlgorithm] = useState('baseline')
    const [quantities, setQuantities] = useState<Record<number, string>>({})
    const [rotations, setRotations] = useState('0, 90, 180, 270')
    const [keepExisting, setKeepExisting] = useState(true)
    const [replacement, setReplacement] = useState<NestingRequest | null>(null)
    const [historyRevision, setHistoryRevision] = useState(0)
    const [result, setResult] = useState<NestingResult | null>(null)
    const [resultAlgorithm, setResultAlgorithm] = useState('')
    const [responseSeconds, setResponseSeconds] = useState<number | null>(null)
    function adoptJob(details: NestingOperationStatus, key: string, current?: PendingNesting) {
        const record = current?.key === key ? current : {
            key, userId, projectId, surfaceId, statusOnly: true as const, algorithm: details.algorithm,
        }
        sessionStorage.setItem(storageKey, JSON.stringify(record))
        setOperation(record)
        setJob((previous) => ({
            key, details, cancelling: previous?.key === key && previous.cancelling,
        }))
        setSyncError(null)
    }

    const discoverJob = useEffectEvent((details: NestingOperationStatus) => {
        setBackgroundEnabled(!!details.background_enabled)
        if (!details.operation_key || (details.status !== 'queued' && details.status !== 'running')) return false
        adoptJob(details, details.operation_key, operation ?? undefined)
        return true
    })

    const checkedInitialStatus = useRef(false)
    const checkInitialStatus = useEffectEvent(() => {
        if ((operation?.statusOnly || operation?.resultExpired) && !checkedInitialStatus.current) {
            checkedInitialStatus.current = true
            void checkOperation(operation)
        }
    })
    useEffect(() => {
        let active = true
        const controller = new AbortController()
        async function load() {
            pending.current = true
            setActivity({ kind: 'loading' })
            setError(null)
            let discovered = false
            try {
                const activeJob = await authorizedRequest<NestingOperationStatus>(`${base}/nesting/operations/active`, { signal: AbortSignal.any([controller.signal, AbortSignal.timeout(10_000)]) })
                if (!active) return
                discovered = discoverJob(activeJob)
                const [loadedSurface, loadedPatterns, loadedPlacements, loadedSurfaces, project] =
                    await Promise.all([
                        authorizedRequest<ProjectSurface>(base),
                        allProjectPatterns(authorizedRequest, projectId),
                        authorizedRequest<{ items: Placement[] }>(`${base}/placements`).then(
                            (value) => ({ ok: true as const, items: value.items }),
                            (error: unknown) => ({ ok: false as const, error }),
                        ),
                        listProjectSurfaces(authorizedRequest, projectId, 1, 1),
                        authorizedRequest<{ name: string }>(`/projects/${projectId}`),
                    ])
                if (active) {
                    setSurface(loadedSurface)
                    setSurfaceCount(loadedSurfaces.total)
                    setProjectName(project.name)
                    setPatterns(loadedPatterns)
                    setHistory({ undo: [], redo: [] })
                    // A failed layout read must not discard successfully loaded
                    // surface/pattern context. Keep writes blocked until recovery.
                    if (!loadedPlacements.ok) {
                        setPlacements([])
                        setRefreshRequired(true)
                        throw loadedPlacements.error
                    }
                    setPlacements(loadedPlacements.items)
                    setSyncError(null)
                    setRefreshRequired(false)
                }
            } catch (caught) {
                if (active) {
                    setRefreshRequired(true)
                    setError(getApiErrorMessage(caught))
                }
            } finally {
                if (active) {
                    pending.current = false
                    setActivity({ kind: 'idle' })
                    if (!discovered) checkInitialStatus()
                }
            }
        }
        void load()
        return () => {
            active = false
            controller.abort()
        }
    }, [authorizedRequest, base, projectId, reload])

    async function mutate(
        action: () => Promise<void>,
        rethrow = false,
        phase: WorkspaceActivity = { kind: 'manual' },
    ) {
        if (pending.current) return
        pending.current = true
        setActivity(phase)
        setError(null)
        try {
            await action()
        } catch (caught) {
            setError(getApiErrorMessage(caught))
            if (rethrow) throw caught
        } finally {
            pending.current = false
            setActivity({ kind: 'idle' })
        }
    }
    function requestCreate(pose: PlacementPose) {
        return authorizedRequest<Placement>(`${base}/placements`, {
            method: 'POST',
            body: JSON.stringify(pose),
        })
    }
    function requestPatch(item: Placement, { x, y, rotation }: PlacementPose) {
        return authorizedRequest<Placement>(`/projects/${projectId}/placements/${item.id}`, {
            method: 'PATCH',
            headers: { 'X-Placement-Version': item.updated_at },
            body: JSON.stringify({ x, y, rotation }),
        })
    }
    function requestDelete(item: Placement) {
        return authorizedRequest<void>(`/projects/${projectId}/placements/${item.id}`, {
            method: 'DELETE',
            headers: { 'X-Placement-Version': item.updated_at },
        })
    }
    function poseOf(item: Placement): PlacementPose {
        const { project_pattern_id, x, y, rotation } = item
        return { project_pattern_id, x, y, rotation }
    }
    function issueForPose(id: number, pose: PlacementPose) {
        if (!surface) return 'Поверхность ещё не загружена.'
        const pattern = patterns.find((item) => item.id === pose.project_pattern_id)
        if (!pattern) return 'Лекало проекта недоступно.'
        const shape = transformPattern(pattern.geometry, pose)
        return placementIssue(surface.geometry, shape,
            placements.filter((item) => item.id !== id).map((item) => item.geometry))
    }
    async function commitManualDraft(next: ManualDraft, forceServer = false) {
        if (pending.current) return
        const problem = issueForPose(next.id, next.pose)
        setManualDraft({ ...next, notice: undefined })
        setSelected(next.id)
        setAdding(false)
        openInspector('properties')
        if (problem && !forceServer) return
        await mutate(async () => {
            try {
                if (next.kind === 'new') {
                    const item = await requestCreate(next.pose)
                    setPlacements((items) => [...items, item])
                    setHistory((value) => recordPlacement(value, {
                        id: item.id, before: null, after: poseOf(item),
                    }))
                    setSelected(item.id)
                } else {
                    const previous = placements.find((item) => item.id === next.id)
                    if (!previous) throw new Error('placement disappeared')
                    const item = await requestPatch(previous, next.pose)
                    setPlacements((items) => items.map((current) =>
                        current.id === next.id ? item : current))
                    setHistory((value) => recordPlacement(value, {
                        id: next.id, before: poseOf(previous), after: poseOf(item),
                    }))
                }
                setManualDraft(null)
            } catch (caught) {
                // The server remains authoritative: failed validation, stale data
                // and network errors must never discard the local draft.
                setManualDraft({ ...next, notice: getApiErrorMessage(caught) })
            }
        })
    }
    function editManualDraft(id: number, x: number, y: number, rotation: number) {
        const previous = manualDraft?.id === id
            ? manualDraft.pose
            : placements.find((item) => item.id === id)
        if (!previous) return null
        const next: ManualDraft = {
            id, kind: id === -1 ? 'new' : 'existing',
            pose: { project_pattern_id: previous.project_pattern_id, x, y,
                rotation: parseDraftRotation(String(rotation)) ?? rotation },
        }
        setManualDraft(next)
        return next
    }
    async function add(x: number, y: number, rotation: number) {
        if (!patternId || !adding || editingDisabled || pending.current) return
        if (parseDraftRotation(draftRotationText) === null) {
            setError('Укажите конечный угол поворота.')
            return
        }
        await commitManualDraft({ id: -1, kind: 'new',
            pose: { project_pattern_id: patternId, x, y, rotation } })
    }
    async function update(id: number, x: number, y: number, rotation?: number) {
        const previous = manualDraft?.id === id
            ? manualDraft.pose : placements.find((item) => item.id === id)
        if (!previous) return
        const nextRotation = rotation ?? previous.rotation
        if (x === previous.x && y === previous.y && nextRotation === previous.rotation) return
        const next = editManualDraft(id, x, y, nextRotation)
        if (next) {
            setManualFormRevision((value) => value + 1)
            await commitManualDraft(next)
        }
    }
    async function replay(direction: 'undo' | 'redo') {
        const change = history[direction].at(-1)
        if (!change) return
        if (change.bulk) {
            const bulk = change.bulk
            await mutate(async () => {
                if (direction === 'undo') {
                    if (placements.length) throw new Error('Восстановление возможно только на пустой поверхности.')
                    const restored = await changeLayout('restore', bulk.emptyVersion, bulk.items)
                    const ids = new Map(bulk.items.map((item, index) => [item.id, restored.items[index].id]))
                    setPlacements(restored.items)
                    setSelected(bulk.selected === null ? null : ids.get(bulk.selected) ?? null)
                    setManualFormRevision((value) => value + 1)
                    setHistory((value) => remapPlacementHistory(confirmReplay(value, direction, 0), ids))
                    return
                }
                const byID = new Map(placements.map((item) => [item.id, item]))
                if (bulk.items.length !== placements.length || bulk.items.some((pose) => {
                    const item = byID.get(pose.id)
                    return !item || item.project_pattern_id !== pose.project_pattern_id ||
                        item.x !== pose.x || item.y !== pose.y || item.rotation !== pose.rotation
                })) throw new Error('Раскладка изменилась. Обновите размещения перед продолжением.')
                const emptied = await changeLayout('clear', await confirmedVersion(placements))
                setPlacements([])
                setSelected(null)
                setHistory((value) => {
                    const next = confirmReplay(value, direction, 0)
                    return { ...next, undo: [...next.undo.slice(0, -1), {
                        ...change, bulk: { ...bulk, emptyVersion: emptied.layout_version },
                    }] }
                })
            })
            return
        }
        await mutate(async () => {
            const previous = direction === 'undo' ? change.after : change.before
            const target = direction === 'undo' ? change.before : change.after
            const item = placements.find((placement) => placement.id === change.id)
            if (
                previous &&
                (!item ||
                    previous.x !== item.x ||
                    previous.y !== item.y ||
                    previous.rotation !== item.rotation)
            ) {
                setError('Раскладка изменилась. Обновите размещения перед продолжением.')
                return
            }
            if (item && !target) {
                await requestDelete(item)
                setPlacements((items) => items.filter((placement) => placement.id !== item.id))
                setSelected(null)
                setHistory((value) => confirmReplay(value, direction, item.id))
            } else if (target) {
                const saved = item ? await requestPatch(item, target) : await requestCreate(target)
                setPlacements((items) =>
                    item
                        ? items.map((placement) => (placement.id === item.id ? saved : placement))
                        : [...items, saved],
                )
                // Undo/Redo can update the same selected ID: remount its numeric form.
                setManualFormRevision((value) => value + 1)
                setSelected(saved.id)
                setHistory((value) => confirmReplay(value, direction, saved.id))
            }
        })
    }
    async function confirmedVersion(expected: Placement[]) {
        const current = await authorizedRequest<PlacementCollection>(`${base}/placements`)
        const versions = new Map(current.items.map((item) => [item.id, item.updated_at]))
        if (!current.layout_version || expected.length !== versions.size ||
            expected.some((item) => versions.get(item.id) !== item.updated_at)) {
            setRefreshRequired(true)
            throw new Error('Раскладка изменилась. Обновите размещения перед продолжением.')
        }
        return current.layout_version
    }
    async function changeLayout(
        action: 'clear' | 'restore',
        version: string,
        items?: NonNullable<PlacementChange['bulk']>['items'],
    ) {
        try {
            return await authorizedRequest<PlacementCollection>(
                `${base}/placements${action === 'restore' ? '/restore' : ''}`, {
                    method: action === 'clear' ? 'DELETE' : 'POST',
                    headers: { 'X-Layout-Version': version },
                    body: items && JSON.stringify({
                        items: items.map(({ project_pattern_id, x, y, rotation, pattern_version }) =>
                            ({ project_pattern_id, x, y, rotation, pattern_version })),
                    }),
                },
            )
        } catch (caught) {
            // A lost response may follow COMMIT. Keep the confirmed layout and
            // require a new read before permitting further mutations.
            setRefreshRequired(true)
            throw caught
        }
    }
    async function clearLayout(snapshot: Placement[]) {
        await mutate(async () => {
            const patternVersions = new Map(patterns.map((item) => [item.id, item.updated_at]))
            const items = snapshot.map((item) => {
                const version = patternVersions.get(item.project_pattern_id)
                if (!version) throw new Error('Лекало проекта недоступно. Обновите раскладку.')
                return { ...poseOf(item), id: item.id, pattern_version: version }
            })
            const emptied = await changeLayout('clear', await confirmedVersion(snapshot))
            setPlacements(emptied.items)
            setSelected(null)
            setAdding(false)
            setResult(null)
            setHistory((value) => recordPlacement(value, {
                id: 0, before: null, after: null,
                bulk: { items, selected, emptyVersion: emptied.layout_version },
            }))
        }, true)
    }
    const showJobResult = useEffectEvent((key: string, response: NestingResult) => {
        setResult(response)
        setResultAlgorithm(job?.details.algorithm ?? '')
        setSelected(null)
        setHistory({ undo: [], redo: [] })
        setHistoryRevision((value) => value + 1)
        if (operation?.key === key) {
            const confirmed = { ...operation, confirmed: true as const }
            sessionStorage.setItem(storageKey, JSON.stringify(confirmed))
            setOperation(confirmed)
        }
    })
    const publishJob = useEffectEvent((key: string, outcome: SaveOutcome) => {
        if (outcome.status === 'active') {
            if (job?.details.status !== outcome.operation.status)
                setHistoryRevision((value) => value + 1)
            adoptJob(outcome.operation, key, operation ?? undefined)
            return true
        }
        if (outcome.status === 'unknown' && (outcome.error || outcome.operationStatus !== 'unknown')) {
            setSyncError('Связь прервана. Статус будет проверен повторно.')
            return true
        }
        if (outcome.status === 'confirmed' || (outcome.status === 'expired' && !outcome.synchronized)) {
            setSyncError('Не удалось загрузить текущие размещения. Повторяем синхронизацию.')
            return true
        }
        setJob(null)
        finishSavedOutcome(outcome, () => {
            sessionStorage.removeItem(storageKey)
            setOperation(null)
        }, operation ?? undefined)
        return false
    })
    useEffect(() => {
        // The initial layout read can hold a snapshot from before the job committed.
        // Let it settle before terminal polling fetches and publishes the saved layout.
        if (!jobKey || loadingWorkspace) return
        const controller = new AbortController()
        let timer: ReturnType<typeof setTimeout>
        let delay = 400
        async function poll(key: string) {
            const outcome = await reconcileSavedNesting(authorizedRequest, base, key,
                (response) => { if (!controller.signal.aborted) showJobResult(key, response) },
                (items) => { if (!controller.signal.aborted) setPlacements(items) },
                undefined, controller.signal)
            if (controller.signal.aborted) return
            if (outcome.status === 'rejected') {
                try {
                    const saved = await authorizedRequest<PlacementCollection>(`${base}/placements`, {
                        signal: AbortSignal.any([controller.signal, AbortSignal.timeout(10_000)]),
                    })
                    if (controller.signal.aborted) return
                    setPlacements(saved.items)
                } catch {
                    if (controller.signal.aborted) return
                    setRefreshRequired(true)
                    setSyncError('Не удалось загрузить текущие размещения. Повторяем синхронизацию.')
                    delay = Math.min(delay * 2, 8000)
                    timer = setTimeout(() => void poll(key), delay)
                    return
                }
            }
            if (publishJob(key, outcome)) {
                delay = outcome.status === 'active' ? 1000 : Math.min(delay * 2, 8000)
                timer = setTimeout(() => void poll(key), delay)
            }
        }
        timer = setTimeout(() => void poll(jobKey), delay)
        return () => {
            controller.abort()
            clearTimeout(timer)
        }
    }, [authorizedRequest, base, jobKey, loadingWorkspace])

    function finishSavedOutcome(outcome: SaveOutcome, clear: () => void, current?: PendingNesting) {
        setHistoryRevision(value => value + 1)
        if (outcome.status === 'active') return
        if (outcome.status === 'expired') {
            setResult(null)
            setResponseSeconds(null)
            setSelected(null)
            setHistory({ undo: [], redo: [] })
            setReplacement(null)
            if (outcome.synchronized) {
                clear()
                setRefreshRequired(false)
                setSyncError(null)
                setError('Срок хранения технического результата этой операции истёк. Загружена текущая сохранённая раскладка; она может отличаться от результата прежнего запуска. Показатели запуска доступны в истории.')
            } else {
                if (current) {
                    const retained = { ...current, resultExpired: true as const }
                    sessionStorage.setItem(storageKey, JSON.stringify(retained))
                    setOperation(retained)
                }
                setRefreshRequired(true)
                setSyncError('Срок хранения технического результата истёк. Не удалось загрузить текущую раскладку. Повторите проверку статуса для безопасной синхронизации.')
                if (outcome.error) setError(getApiErrorMessage(outcome.error))
            }
            return
        }
        if (outcome.status === 'rejected') {
            clear()
            setRefreshRequired(false)
            setSyncError(null)
            setError(getApiErrorMessage(outcome.error))
            return
        }
        if (outcome.status === 'synchronized') {
            clear()
            setRefreshRequired(false)
            setSyncError(null)
            return
        }
        setRefreshRequired(true)
        setReplacement(null)
        if (outcome.status === 'confirmed') {
            setSyncError('Раскрой сохранён. Не удалось загрузить полный список размещений.')
            return
        }
        setSyncError(
            operation?.confirmed
                ? 'Раскрой сохранён. Не удалось проверить статус синхронизации. Повторите проверку позже.'
                : 'Подтверждение сохранения пока не получено. Новый сохраняющий запуск заблокирован: проверьте статус или повторите тот же запуск с сохранённым ключом.',
        )
        if (outcome.error) setError(getApiErrorMessage(outcome.error))
    }
    async function run(request: NestingRequest, rethrow = false, retry?: PendingSave) {
        if (retry?.resultExpired) { await checkOperation(retry); return }
        await mutate(async () => {
            if ((refreshRequired || operation) && !retry) return
            if (retry && !isPendingSaveScope(retry, userId, projectId, surfaceId)) return
            const began = performance.now()
            setResult(null)
            setResponseSeconds(null)
            const current = retry ?? {
                key: crypto.randomUUID(),
                request,
                userId,
                projectId,
                surfaceId,
            }
            sessionStorage.setItem(storageKey, JSON.stringify(current))
            setOperation(current)
            setHistoryRevision(value => value + 1)
            setActivity({
                kind: 'calculating_saved',
                key: current.key,
                cancelling: false,
            })
            const clearOperation = () => {
                sessionStorage.removeItem(storageKey)
                setOperation(null)
            }
            const status = await runNesting(
                authorizedRequest,
                base,
                current.request,
                (response) => {
                    sessionStorage.setItem(
                        storageKey,
                        JSON.stringify({ ...current, confirmed: true }),
                    )
                    setOperation({ ...current, confirmed: true })
                    setActivity({ kind: 'syncing' })
                    setResult(response)
                    setResponseSeconds((performance.now() - began) / 1000)
                    setHistory({ undo: [], redo: [] })
                    setHistoryRevision((value) => value + 1)
                    setResultAlgorithm(current.request.algorithm)
                    setSelected(null)
                },
                setPlacements,
                current.key,
                !!retry,
                backgroundEnabled,
            )
            if (status.status === 'active') {
                adoptJob(status.operation, current.key, current)
                return
            }
            if (backgroundEnabled && status.status === 'unknown' && status.operationStatus !== 'unknown') {
                adoptJob({ status: 'unknown', algorithm: current.request.algorithm }, current.key, current)
                return
            }
            finishSavedOutcome(status, clearOperation, current)
        }, rethrow)
    }
    async function checkOperation(current: PendingNesting, dismissUnknown = false) {
        await mutate(
            async () => {
                if (!isPendingSaveScope(current, userId, projectId, surfaceId)) return
                const outcome = await reconcileSavedNesting(
                    authorizedRequest,
                    base,
                    current.key,
                    (response) => {
                        sessionStorage.setItem(
                            storageKey,
                            JSON.stringify({ ...current, confirmed: true }),
                        )
                        setOperation({ ...current, confirmed: true })
                        setActivity({ kind: 'syncing' })
                        setResult(response)
                        setResultAlgorithm(
                            current.statusOnly ? (current.algorithm ?? '') : current.request.algorithm,
                        )
                        setHistory({ undo: [], redo: [] })
                        setHistoryRevision((value) => value + 1)
                        setSelected(null)
                    },
                    setPlacements,
                )
                const clearOperation = () => {
                    sessionStorage.removeItem(storageKey)
                    setOperation(null)
                    setDismissPending(false)
                }
                if (outcome.status === 'active') {
                    adoptJob(outcome.operation, current.key, current)
                    return
                }
                if (current.statusOnly && outcome.status === 'unknown') {
                    const noOperation = !current.confirmed && outcome.operationStatus === 'unknown'
                    setStatusOnlyUnknown(noOperation)
                    setRefreshRequired(true)
                    if (noOperation && dismissUnknown) {
                        const saved = await authorizedRequest<{ items: Placement[] }>(
                            `${base}/placements`,
                            { signal: AbortSignal.timeout(10_000) },
                        )
                        setPlacements(saved.items)
                        finishSavedOutcome({ status: 'synchronized' }, clearOperation)
                        return
                    }
                    setSyncError(
                        noOperation
                            ? 'Сервер не нашёл операцию. Можно закрыть ожидание после повторной проверки и обновления раскладки.'
                            : 'Проверьте статус прежнего сохранения ещё раз. Повтор этой операции недоступен.',
                    )
                    if (outcome.error) setError(getApiErrorMessage(outcome.error))
                    return
                }
                setStatusOnlyUnknown(false)
                finishSavedOutcome(outcome, clearOperation, current)
            },
            false,
            { kind: 'recovering' },
        )
    }
    async function cancelExecution() {
        if (!execution || cancelling) return
        if (job) setJob({ ...job, cancelling: true })
        else setActivity({ kind: 'calculating_saved', ...execution, cancelling: true })
        try {
            await authorizedRequest<void>(
                `${base}/nesting/operations/${execution.key}`,
                {
                    method: 'DELETE',
                    signal: AbortSignal.timeout(10_000),
                },
            )
        } catch (caught) {
            setError(getApiErrorMessage(caught))
            if (job) setJob((current) => current?.key === job.key ? { ...current, cancelling: false } : current)
            setActivity((current) =>
                'key' in current && current.key === execution.key
                    ? { ...current, cancelling: false }
                    : current,
            )
        }
    }
    function prepareRun() {
        const angles = parseNestingAngles(rotations)
        const parsed = parseQuantityDrafts(quantities)
        if (parsed.error) {
            setError(parsed.error)
            return
        }
        const requested = parsed.patterns
        const request = {
            algorithm,
            patterns: requested,
            allowed_rotations: angles,
            keep_existing: keepExisting,
        }
        const validation = validateNestingRequest(request)
        if (validation) {
            setError(validation)
            return
        }
        if (!keepExisting) setReplacement(request)
        else void run(request)
    }
    function exportSaved(format: 'svg' | 'json') {
        if (!surface) return
        void mutate(async () => {
            const [savedSurface, saved, project] = await Promise.all([
                authorizedRequest<ProjectSurface>(base),
                authorizedRequest<{ items: Placement[] }>(`${base}/placements`),
                authorizedRequest<{ id: number; name: string }>(`/projects/${projectId}`),
            ])
            const report = {
                project: { id: project.id, name: project.name },
                surface: savedSurface,
                placements: saved.items,
                metrics: layoutMetrics(savedSurface.geometry, saved.items),
                patterns: patterns
                    .filter((pattern) =>
                        saved.items.some((item) => item.project_pattern_id === pattern.id),
                    )
                    .map(({ id, name }) => ({ id, name })),
            }
            const data =
                format === 'svg'
                    ? exportLayoutSVG(savedSurface.geometry, saved.items)
                    : JSON.stringify(report, null, 2)
            downloadLayout(
                `nesting-${projectId}-${surfaceId}.${format}`,
                data,
                format === 'svg' ? 'image/svg+xml' : 'application/json',
            )
        })
    }
    const addingPattern = adding ? patterns.find((item) => item.id === patternId) : undefined
    const editingDisabled = busy || refreshRequired || !!operation
    const manualDraftIssue = manualDraft ? issueForPose(manualDraft.id, manualDraft.pose) : null
    const visualPlacements = useMemo(() => {
        if (!manualDraft) return placements
        const pattern = patterns.find((item) => item.id === manualDraft.pose.project_pattern_id)
        if (!pattern) return placements
        const rendered: Placement = {
            id: manualDraft.id,
            project_surface_id: surfaceId,
            updated_at: '',
            ...manualDraft.pose,
            geometry: transformPattern(pattern.geometry, manualDraft.pose),
        }
        if (manualDraft.kind === 'new') return [...placements, rendered]
        return placements.map((item) => item.id === manualDraft.id
            ? { ...item, ...manualDraft.pose, geometry: rendered.geometry } : item)
    }, [manualDraft, patterns, placements, surfaceId])
    const selectedPlacement = visualPlacements.find((item) => item.id === selected)
    function removeSelectedPlacement() {
        if (editingDisabled) return
        if (selectedPlacement?.id === -1) {
            // A new unsaved placement has never been written to PostgreSQL.
            setManualDraft(null)
            setSelected(null)
        } else if (selectedPlacement) {
            // Existing placements are removed only through explicit confirmation.
            setDeleting(true)
        } else if (addingPattern) {
            setAdding(false)
        }
    }
    const metrics = useMemo(
        () => (surface ? layoutMetrics(surface.geometry, placements) : null),
        [surface, placements],
    )
    const patternList = useLocalCollection(patterns)
    const chosenPatterns = useMemo(() => patterns.filter((item) => Number(quantities[item.id]) > 0), [patterns, quantities])
    const quantityList = useLocalCollection(onlyChosen ? chosenPatterns : patterns)
    const quantitySum = chosenPatterns.reduce((sum, item) => sum + Number(quantities[item.id]), 0)

    return (
        <section
            className="nesting-page"
            onKeyDown={(event) => {
                if (event.defaultPrevented) return
                const element = event.target instanceof HTMLElement ? event.target : null
                const action = draftKeyAction(event.key, {
                    adding,
                    blocked: editingDisabled,
                    editable: !!element?.closest('input,textarea,select,[contenteditable="true"]'),
                    modal: !!document.querySelector('dialog[open]'),
                    shift: event.shiftKey,
                    ctrl: event.ctrlKey,
                    alt: event.altKey,
                    meta: event.metaKey,
                })
                if (action === null) return
                event.preventDefault()
                if (action === 'cancel') setAdding(false)
                else changeDraftRotation(String(parseDraftRotation(String(draftRotation + action)) ?? 0))
            }}
        >
            <header>
                <Link to={`/projects/${projectId}/editor`} onClick={(event) => {
                    if (manualDraft) {
                        event.preventDefault()
                        requestManualTransition(() => navigate(`/projects/${projectId}/editor`))
                    }
                }}>← Состав проекта</Link>
                {projectName && <p>{projectName}</p>}
                {surfaceCount > 1 && (
                    <button className="nesting-button nesting-surface-picker-button" type="button"
                        aria-label="Поверхность" title={surface?.name} disabled={busy && !job}
                        onClick={() => setSurfacePicker(true)}>
                        <span className="nesting-surface-picker-label">Поверхность</span>
                        <span className="nesting-surface-picker-current">{surface?.name ?? 'Поверхность'}</span>
                    </button>
                )}
                <h1 title={surface?.name}>
                    {surface?.name ?? 'Раскрой'} · экземпляр №{surfaceId}
                </h1>
                {surface && (
                    <div className="nesting-tools">
                        <button
                            aria-expanded={patternsOpen}
                            onClick={() => {
                                if (
                                    !patternsOpen &&
                                    window.matchMedia('(max-width: 700px)').matches
                                )
                                    closeInspector()
                                setPatternsOpen(!patternsOpen)
                            }}
                        >
                            Лекала
                        </button>
                        <button
                            ref={panelToggle}
                            aria-expanded={inspectorOpen}
                            onClick={() => {
                                if (inspectorOpen) closeInspector()
                                else openInspector(panel)
                            }}
                        >
                            Панель
                        </button>
                        <button
                            className="nesting-primary"
                            aria-label="Автоматический раскрой"
                            onClick={() => requestManualTransition(() => {
                                openInspector('automatic')
                                setAdding(false)
                            })}
                        >
                            Автораскрой
                        </button>
                        <button type="button" disabled={editingDisabled || !placements.length}
                            aria-label="Очистить раскладку"
                            onClick={() => requestManualTransition(() => setClearConfirmation(placements))}>
                            <span className="nesting-clear-label">Очистить раскладку</span>
                            <span className="nesting-clear-label-compact">Очистить</span>
                        </button>
                        <details className="nesting-menu">
                            <summary>Ещё</summary>
                            <div className="nesting-menu-content">
                                <button
                                    disabled={editingDisabled || !history.undo.length}
                                    onClick={() => requestManualTransition(() => { void replay('undo') })}
                                >
                                    Отменить действие
                                </button>
                                <button
                                    disabled={editingDisabled || !history.redo.length}
                                    onClick={() => requestManualTransition(() => { void replay('redo') })}
                                >
                                    Повторить действие
                                </button>
                                <button disabled={busy} onClick={() => requestManualTransition(() => exportSaved('svg'))}>
                                    Экспорт SVG
                                </button>
                                <button disabled={busy} onClick={() => requestManualTransition(() => exportSaved('json'))}>
                                    Экспорт отчёта JSON
                                </button>
                            </div>
                        </details>
                    </div>
                )}
            </header>
            {operation && !execution && (
                <div role="status">
                    <p>
                        {operation.resultExpired
                            ? 'Технический результат недоступен. Требуется загрузить текущую раскладку.'
                            : operation.confirmed
                            ? 'Раскрой сохранён. Ожидается синхронизация размещений.'
                            : operation.statusOnly
                              ? 'Ожидается подтверждение прежнего сохранения раскроя.'
                              : 'Ожидается подтверждение запуска раскроя.'}
                    </p>
                    <button disabled={busy} onClick={() => void checkOperation(operation)}>
                        Проверить статус
                    </button>
                    {!operation.resultExpired && !operation.confirmed && !operation.statusOnly && (
                        <button
                            disabled={busy}
                            onClick={() =>
                                void mutate(async () => {
                                    await authorizedRequest<void>(
                                        `${base}/nesting/operations/${operation.key}`,
                                        { method: 'DELETE', signal: AbortSignal.timeout(10_000) },
                                    )
                                    setSyncError(
                                        'Запрос отмены принят. Проверьте итоговый статус операции.',
                                    )
                                })
                            }
                        >
                            Запросить отмену сохранения
                        </button>
                    )}
                    {!operation.statusOnly && !operation.resultExpired && (
                        <button
                            disabled={busy}
                            onClick={() => void run(operation.request, false, operation)}
                        >
                            Повторить тот же запуск
                        </button>
                    )}
                    {operation.statusOnly && statusOnlyUnknown && (
                        <button disabled={busy} onClick={() => setDismissPending(true)}>
                            Закрыть ожидание
                        </button>
                    )}
                </div>
            )}
            {syncError && (
                <div role="status">
                    <p>{syncError}</p>
                    <button disabled={busy} onClick={() => setReload((value) => value + 1)}>
                        Загрузить размещения
                    </button>
                </div>
            )}
            {error && (
                <div role="alert">
                    <p>{error}</p>
                    <button disabled={busy} onClick={() => setReload(reload + 1)}>
                        Обновить данные
                    </button>
                </div>
            )}
            {result && !busy && !operation && (
                <div role="status" className="nesting-result-summary">
                    <strong>
                        Сохранено · размещено {result.metrics.placed_count} из{' '}
                        {result.metrics.requested_count}
                    </strong>
                    <span>
                        Не размещено {result.metrics.requested_count - result.metrics.placed_count}.
                        {responseSeconds !== null
                            ? ` Время ответа ${format(responseSeconds)} с.`
                            : ''}
                    </span>
                    {result.metrics.placed_count === 0 && (
                        <p>
                            Расчёт завершён успешно, но подходящих свободных позиций не найдено.
                            Проверьте размеры, углы и занятые места.
                        </p>
                    )}
                </div>
            )}
            {!surface && !error && <p role="status">Загружаем рабочую поверхность…</p>}
            <div className="nesting-status">
                {execution ? (
                    <>
                        <span role="status">
                            <span className="nesting-activity-indicator" aria-hidden="true" />
                            {cancelling
                                ? 'Останавливаем расчёт…'
                                : job?.details.status === 'queued'
                                  ? 'В очереди на раскрой…'
                                  : 'Расчёт с сохранением…'}
                        </span>
                        <button
                            className="nesting-button"
                            disabled={cancelling}
                            onClick={() => void cancelExecution()}
                        >
                            Отменить расчёт
                        </button>
                        <ExecutionProgress
                            key={execution.key}
                            job={job?.details}
                            request={operation?.statusOnly ? undefined : operation?.request}
                        />
                    </>
                ) : (
                    <span role="status">
                        {busy
                            ? 'Синхронизация с сервером…'
                            : manualDraft
                              ? manualDraft.notice || (manualDraftIssue ?? 'Положение изменено. Завершите ввод — корректная позиция сохранится автоматически.')
                            : addingPattern
                              ? `Щёлкните по поверхности, чтобы добавить «${addingPattern.name}»`
                              : 'Корректные ручные перемещения сохраняются автоматически'}
                    </span>
                )}
                {!editingDisabled && (selectedPlacement || addingPattern) && (
                    <button
                        type="button"
                        className="nesting-button nesting-delete-action"
                        onClick={removeSelectedPlacement}
                    >
                        {selectedPlacement?.id === -1
                            ? 'Убрать несохранённую деталь'
                            : selectedPlacement
                              ? `Удалить размещение №${selectedPlacement.id}`
                              : 'Отменить добавление'}
                    </button>
                )}
            </div>
            {surface && (
                <div className="nesting-workspace" ref={historyPanel.workspaceRef} data-history-layout={historyPanel.layout}>
                    <aside ref={historyPanel.patternsRef} hidden={!patternsOpen} aria-label="Лекала проекта">
                        <h2>Лекала проекта</h2>
                        <CollectionSearch label="Поиск лекал проекта" value={patternList.search} onChange={patternList.changeSearch} />
                        {!patterns.length && <p>Добавьте лекала на странице проекта.</p>}
                        {patterns.length > 0 && !patternList.total && <p>Лекала не найдены.</p>}
                        {patternList.items.map((item) => (
                            <div className="nesting-pattern" key={item.id}>
                                <div className="nesting-pattern-summary">
                                    <GeometryThumbnail geometry={item.geometry} />
                                    <div className="nesting-pattern-description">
                                        <strong>{item.name}</strong>
                                        <small>Лекало №{item.id}</small>
                                        <button
                                        type="button"
                                        className="nesting-button nesting-pattern-preview-button"
                                        onClick={() => setPatternPreview(item)}
                                        aria-label={`Предпросмотр лекала «${item.name}»`}
                                    >
                                            Предпросмотр
                                        </button>
                                    </div>
                                </div>
                                <button
                                    className="nesting-button"
                                    disabled={editingDisabled}
                                    aria-pressed={adding && item.id === patternId}
                                    onClick={() => requestManualTransition(() => {
                                        if (adding && patternId === item.id) {
                                            setAdding(false)
                                            return
                                        }
                                        setPatternId(item.id)
                                        changeDraftRotation('0')
                                        setAdding(true)
                                        if (window.matchMedia('(max-width: 700px)').matches)
                                            setPatternsOpen(false)
                                        setSelected(null)
                                        setError(null)
                                    })}
                                >
                                    Добавить на поверхность
                                    <span className="visually-hidden"> · {item.name}</span>
                                </button>
                            </div>
                        ))}
                        {patterns.length > 0 && <CollectionPager label="Страницы лекал проекта"
                            page={patternList.page} size={patternList.size} total={patternList.total}
                            onPage={patternList.setPage} onSize={patternList.changeSize} />}
                        <PlacementGroups key={base} placements={placements} patterns={patterns}
                            selected={selected} disabled={editingDisabled} onSelect={(id) => {
                                if (manualDraft?.id === id) return
                                requestManualTransition(() => {
                                    setSelected(id)
                                    setAdding(false)
                                })
                            }} />
                    </aside>
                    <NestingCanvas
                        surface={surface.geometry}
                        placements={visualPlacements}
                        selected={selected}
                        busy={editingDisabled}
                        adding={!!addingPattern}
                        draftPattern={addingPattern?.geometry}
                        draftPatternId={addingPattern?.id}
                        draftRotation={draftRotation}
                        manualDraftId={manualDraft?.id}
                        manualDraftIssue={manualDraftIssue || manualDraft?.notice}
                        validatePose={issueForPose}
                        canEdit={(id) => !manualDraft || manualDraft.id === id}
                        draftControls={
                            addingPattern ? (
                                <div
                                    className="nesting-draft-tools nesting-draft-tools-compact"
                                    role="status"
                                    aria-label="Постановка лекала"
                                >
                                    <strong>Добавление: {addingPattern.name}</strong>
                                    <output aria-label="Угол поворота до постановки">
                                        Угол: <strong>{format(draftRotation)}°</strong>
                                    </output>
                                    <small>
                                        ←/→ — поворот на 1° · Shift+←/→ — на 15° · R / Shift+R — на 90°.
                                        Щёлкните по поверхности для постановки; Esc — отмена.
                                        После постановки точный угол и координаты доступны в «Свойствах».
                                    </small>
                                </div>
                            ) : null
                        }
                        onSelect={(id) => {
                            if (id === selected) return
                            requestManualTransition(() => {
                                setSelected(id)
                                if (id !== null) selectPanel('properties')
                            })
                        }}
                        onAdd={(x, y, rotation) => void add(x, y, rotation)}
                        onMove={(id, x, y, rotation) => void update(id, x, y, rotation)}
                    />
                    {historyPanel.separator && (
                        <div
                            className="nesting-history-resize"
                            role="separator"
                            tabIndex={0}
                            aria-label="Ширина панели истории"
                            aria-orientation="vertical"
                            aria-controls="nesting-inspector"
                            {...historyPanel.separator}
                        />
                    )}
                    <aside
                        id="nesting-inspector"
                        hidden={!inspectorOpen}
                        aria-label="Свойства раскроя"
                        style={historyPanel.layout === 'split'
                            ? { '--nesting-history-width': `${historyPanel.width}px` } as CSSProperties
                            : undefined}
                    >
                        <nav className="nesting-tabs" aria-label="Панель раскроя">
                            <button
                                type="button"
                                aria-pressed={panel === 'properties'}
                                onClick={() => selectPanel('properties')}
                            >
                                Свойства
                            </button>
                            <button
                                type="button"
                                aria-pressed={panel === 'automatic'}
                                onClick={() => requestManualTransition(() => {
                                    selectPanel('automatic')
                                    setAdding(false)
                                })}
                            >
                                Автораскрой
                            </button>
                            <button
                                type="button"
                                aria-pressed={panel === 'history'}
                                onClick={() => requestManualTransition(() => selectPanel('history'))}
                            >
                                История
                            </button>
                        </nav>
                        {panel === 'properties' && !selectedPlacement && (
                            <p>Выберите размещение на поверхности, чтобы изменить его положение.</p>
                        )}
                        {panel === 'properties' && selectedPlacement && (
                            <PlacementProperties
                                key={`${selectedPlacement.id}:${manualFormRevision}`}
                                placement={selectedPlacement}
                                busy={editingDisabled}
                                newPlacement={selectedPlacement.id === -1}
                                onDraftChange={(x, y, angle) => {
                                    editManualDraft(selectedPlacement.id, x, y, angle)
                                }}
                                onSave={(x, y, angle) => {
                                    const next = editManualDraft(selectedPlacement.id, x, y, angle)
                                    if (next) void commitManualDraft(next)
                                }}
                            />
                        )}
                        {panel === 'automatic' && (
                            <section>
                                <h2>Автоматический раскрой</h2>
                                <fieldset className="nesting-quantities">
                                    <legend>Количество лекал</legend>
                                    <small>
                                        Пусто или 0 — не выбирать лекало. Всего не более 500.
                                    </small>
                                    <CollectionSearch label="Поиск лекал для автораскроя"
                                        value={quantityList.search} onChange={quantityList.changeSearch} />
                                    <label><input type="checkbox" checked={onlyChosen}
                                        onChange={(event) => {
                                            setOnlyChosen(event.target.checked)
                                            quantityList.setPage(1)
                                        }} /> Только выбранные</label>
                                    <p>Лекал: {chosenPatterns.length} · Деталей: {quantitySum}</p>
                                    {quantityList.items.map((item) => (
                                        <div className="nesting-quantity-row" key={item.id}>
                                            <label>
                                            {item.name}
                                            <input
                                                type="number"
                                                min="0"
                                                max="500"
                                                step="1"
                                                value={quantities[item.id] ?? ''}
                                                placeholder="0"
                                                disabled={busy}
                                                onChange={(event) =>
                                                    setQuantities({
                                                        ...quantities,
                                                        [item.id]: event.target.value,
                                                    })
                                                }
                                            />
                                            </label>
                                            <GeometryThumbnail geometry={item.geometry} />
                                            <button type="button" className="nesting-pattern-preview-button"
                                                aria-label={`Предпросмотр лекала «${item.name}»`}
                                                onClick={() => setPatternPreview(item)}>Предпросмотр</button>
                                        </div>
                                    ))}
                                    {!quantityList.total && <p>Лекала не найдены.</p>}
                                    {patterns.length > 0 && <CollectionPager label="Страницы лекал автораскроя"
                                        page={quantityList.page} size={quantityList.size} total={quantityList.total}
                                        onPage={quantityList.setPage} onSize={quantityList.changeSize} />}
                                </fieldset>
                                <label>
                                    Алгоритм
                                    <select
                                        value={algorithm}
                                        disabled={busy}
                                        onChange={(event) => setAlgorithm(event.target.value)}
                                    >
                                        {Object.entries(algorithms).map(([value, label]) => (
                                            <option key={value} value={value}>
                                                {label}
                                            </option>
                                        ))}
                                    </select>
                                </label>
                                <label>
                                    Углы через запятую
                                    <input
                                        value={rotations}
                                        disabled={busy}
                                        onChange={(event) => setRotations(event.target.value)}
                                    />
                                </label>
                                <label>
                                    <input
                                        type="checkbox"
                                        checked={keepExisting}
                                        disabled={busy}
                                        onChange={(event) => setKeepExisting(event.target.checked)}
                                    />{' '}
                                    Учитывать сохранённые размещения
                                </label>
                                <p>
                                    «Рассчитать и сохранить» ставит задачу в очередь. Можно покинуть страницу.
                                    Для продолжения расчёта сервер должен работать.
                                </p>
                                {keepExisting && (
                                    <p>
                                        Новые лекала рассчитываются с учётом всех текущих
                                        размещений: {placements.length}.
                                    </p>
                                )}
                                <div className="nesting-auto-actions">
                                    <button
                                        className="nesting-primary"
                                        disabled={
                                            busy ||
                                            refreshRequired ||
                                            !!operation ||
                                            !patterns.length
                                        }
                                        onClick={prepareRun}
                                    >
                                        Рассчитать и сохранить
                                    </button>
                                </div>
                            </section>
                        )}
                        {panel === 'history' && (
                            <NestingHistory
                                active={inspectorOpen}
                                request={authorizedRequest}
                                base={base}
                                labels={algorithms}
                                revision={historyRevision}
                                headingAction={historyPanel.layout === 'compact' ? (
                                    <button type="button" onClick={() => {
                                        closeInspector()
                                        panelToggle.current?.focus()
                                    }}>Закрыть историю</button>
                                ) : (
                                    <button type="button" onClick={() => {
                                        if (historyExpanded) setHistoryExpanded(false)
                                        else requestManualTransition(() => setHistoryExpanded(true))
                                    }}>
                                        {historyExpanded ? 'Вернуть размер' : 'Развернуть историю'}
                                    </button>
                                )}
                            />
                        )}
                        {panel === 'properties' && metrics && (
                            <section className="nesting-metrics">
                                <h2>Текущая раскладка</h2>
                                <dl className="nesting-metrics-list">
                                    <div>
                                        <dt>Доступная площадь</dt>
                                        <dd>{format(metrics.surfaceArea)}</dd>
                                    </div>
                                    {metrics.holesArea > 0 && (
                                        <>
                                            <div>
                                                <dt>Внешний контур</dt>
                                                <dd>{format(metrics.outerArea)}</dd>
                                            </div>
                                            <div>
                                                <dt>Отверстия</dt>
                                                <dd>{format(metrics.holesArea)}</dd>
                                            </div>
                                        </>
                                    )}
                                    <div>
                                        <dt>Занято</dt>
                                        <dd>{format(metrics.placedArea)}</dd>
                                    </div>
                                    <div>
                                        <dt>Свободно</dt>
                                        <dd>{format(metrics.freeArea)}</dd>
                                    </div>
                                    <div>
                                        <dt>Используемый габарит</dt>
                                        <dd>{format(metrics.used_width)} × {format(metrics.used_height)}</dd>
                                    </div>
                                    <div>
                                        <dt>Площадь габарита</dt>
                                        <dd>{format(metrics.used_area)}</dd>
                                    </div>
                                    <div>
                                        <dt>Плотность в габарите</dt>
                                        <dd>{metrics.packing_density === null ? '—' : `${format(metrics.packing_density * 100)}%`}</dd>
                                    </div>
                                    <div className="nesting-metrics-highlight">
                                        <dt>Использование</dt>
                                        <dd>{format(metrics.utilization * 100)}%</dd>
                                    </div>
                                    <div>
                                        <dt>Коэффициент</dt>
                                        <dd>{format(metrics.utilization)}</dd>
                                    </div>
                                    <div>
                                        <dt>Размещений</dt>
                                        <dd>{placements.length}</dd>
                                    </div>
                                    {Object.entries(metrics.counts).map(([id, count]) => (
                                        <div key={id}>
                                            <dt>Лекало №{id}</dt>
                                            <dd>{count}</dd>
                                        </div>
                                    ))}
                                </dl>
                            </section>
                        )}
                        {result && (
                            <section>
                                <h2>Последний запуск в этой сессии</h2>
                                <p>{algorithms[resultAlgorithm as keyof typeof algorithms]}</p>
                                <p>
                                    Запрошено {result.metrics.requested_count}, размещено{' '}
                                    {result.metrics.placed_count}
                                </p>
                                <p>
                                    Площадь поверхности {format(result.metrics.surface_area)},
                                    размещено {format(result.metrics.placed_area)}
                                </p>
                                <p>Использование {format(result.metrics.utilization * 100)}%</p>
                                {result.quality && (
                                    <p>
                                        Габарит новых деталей {format(result.quality.used_width)} × {format(result.quality.used_height)},
                                        площадь {format(result.quality.used_area)},
                                        плотность {result.quality.packing_density == null ? '—' : `${format(result.quality.packing_density * 100)}%`}.
                                        {result.computation_ms !== undefined && ` Вычисление ${format(result.computation_ms / 1000)} с.`}
                                    </p>
                                )}
                                {result.unplaced.map((item) => (
                                    <p key={item.project_pattern_id}>
                                        Не размещено лекало №{item.project_pattern_id} —{' '}
                                        {item.quantity}
                                    </p>
                                ))}
                                {!result.unplaced.length && (
                                    <p>Все запрошенные лекала размещены.</p>
                                )}
                            </section>
                        )}
                    </aside>
                </div>
            )}
            {surfacePicker && <SurfacePicker request={authorizedRequest} projectId={projectId} selected={surfaceId}
                onClose={() => setSurfacePicker(false)} onSelect={(id) =>
                    requestManualTransition(() => navigate(`/projects/${projectId}/surfaces/${id}/nesting`))} />}
            {patternPreview && (
                <GeometryPreviewDialog
                    item={patternPreview}
                    kind="pattern"
                    onClose={() => setPatternPreview(null)}
                />
            )}
            {dismissPending && operation?.statusOnly && (
                <ConfirmDialog
                    title="Закрыть ожидание прежнего сохранения?"
                    confirmLabel="Проверить и закрыть"
                    onClose={() => setDismissPending(false)}
                    onConfirm={() => checkOperation(operation, true)}
                >
                    <p>Статус операции и сохранённые размещения будут проверены ещё раз.</p>
                </ConfirmDialog>
            )}
            {clearConfirmation && (
                <ConfirmDialog title="Очистить раскладку?" confirmLabel="Очистить"
                    onClose={() => setClearConfirmation(null)}
                    onConfirm={() => clearLayout(clearConfirmation)}>
                    <p>Будут удалены сохранённые размещения на этой поверхности: {clearConfirmation.length}.</p>
                    <p>Проект, поверхность, лекала проекта, библиотека и история запусков сохранятся.</p>
                </ConfirmDialog>
            )}
            {deleting && selectedPlacement && selectedPlacement.id !== -1 && (
                <ConfirmDialog
                    title="Удалить размещение?"
                    onClose={() => setDeleting(false)}
                    onConfirm={() =>
                        mutate(async () => {
                            // Use persisted data, not the possibly invalid visual draft.
                            const savedPlacement = placements.find(
                                (item) => item.id === selectedPlacement.id,
                            )
                            if (!savedPlacement) throw new Error('Размещение уже недоступно.')
                            await requestDelete(savedPlacement)
                            setHistory((value) =>
                                recordPlacement(value, {
                                    id: savedPlacement.id,
                                    before: poseOf(savedPlacement),
                                    after: null,
                                }),
                            )
                            setPlacements((items) =>
                                items.filter((item) => item.id !== savedPlacement.id),
                            )
                            setSelected(null)
                            setManualDraft(null)
                            setDeleting(false)
                        }, true)
                    }
                >
                    <p>Удалить размещение №{selectedPlacement.id}? Проектное лекало сохраняется.</p>
                </ConfirmDialog>
            )}
            {showDraftDecision && manualDraft && (
                <ManualDraftDialog
                    newPlacement={manualDraft.kind === 'new'}
                    onContinue={() => {
                        setShowDraftDecision(false)
                        deferredManualAction.current = null
                    }}
                    onDiscard={finishManualTransition}
                    onDelete={async () => {
                        const previous = placements.find((item) => item.id === manualDraft.id)
                        if (!previous) throw new Error('Сохранённое размещение не найдено.')
                        // Explicit, version-checked deletion only after user confirmation.
                        await requestDelete(previous)
                        setPlacements((items) => items.filter((item) => item.id !== previous.id))
                        setHistory((value) => recordPlacement(value, {
                            id: previous.id, before: poseOf(previous), after: null,
                        }))
                        finishManualTransition()
                    }}
                />
            )}
            {replacement && (
                <ConfirmDialog
                    title="Заменить текущую раскладку?"
                    confirmLabel="Запустить с заменой"
                    onClose={() => setReplacement(null)}
                    onConfirm={async () => {
                        const request = replacement
                        setReplacement(null)
                        await run(request)
                    }}
                >
                    <p>
                        Размещения на поверхности №{surfaceId} будут заменены результатом алгоритма.
                    </p>
                </ConfirmDialog>
            )}
        </section>
    )
}
