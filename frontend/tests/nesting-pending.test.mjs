import assert from 'node:assert/strict'
import test from 'node:test'
import { readPendingNesting } from '../src/features/nesting/runNesting.ts'

const record = {
    key: '11111111-1111-4111-8111-111111111111',
    userId: 7,
    projectId: 1,
    surfaceId: 2,
    request: {
        algorithm: 'baseline',
        patterns: [{ project_pattern_id: 1, quantity: 2 }],
        allowed_rotations: [0, 90],
        keep_existing: true,
    },
}

function installStorage(t) {
    const original = Object.getOwnPropertyDescriptor(globalThis, 'sessionStorage')
    const storage = { getItem: () => null }
    Object.defineProperty(globalThis, 'sessionStorage', { value: storage, configurable: true })
    t.after(() => {
        if (original) Object.defineProperty(globalThis, 'sessionStorage', original)
        else Reflect.deleteProperty(globalThis, 'sessionStorage')
    })
    return storage
}

test('pending nesting is bound to the authenticated owner', (t) => {
    const storage = installStorage(t)
    storage.getItem = () => JSON.stringify(record)
    assert.deepEqual(readPendingNesting('owner-and-surface-key', 7, 1, 2), record)
    assert.equal(readPendingNesting('owner-and-surface-key', 8, 1, 2), null)
    assert.equal(readPendingNesting('owner-and-surface-key', 7, 2, 2), null)
    assert.equal(readPendingNesting('owner-and-surface-key', 7, 1, 3), null)
})

test('malformed and legacy unowned pending requests are rejected', (t) => {
    const storage = installStorage(t)
    for (const value of [
        null,
        [],
        {},
        { ...record, userId: undefined },
        { ...record, key: 'bad' },
        { ...record, request: { ...record.request, algorithm: 'unknown' } },
        {
            ...record,
            request: { ...record.request, patterns: [{ project_pattern_id: 1, quantity: 501 }] },
        },
        { ...record, request: { ...record.request, allowed_rotations: [null] } },
        { ...record, request: { ...record.request, keep_existing: 'false' } },
    ]) {
        storage.getItem = () => JSON.stringify(value)
        assert.equal(readPendingNesting('key', 7, 1, 2), null)
    }
    storage.getItem = () => '{'
    assert.equal(readPendingNesting('key', 7, 1, 2), null)
})

test('retired preview pending is never recovered as a saving operation', (t) => {
    const storage = installStorage(t)
    const preview = { ...record, kind: 'preview' }
    storage.getItem = () => JSON.stringify(preview)
    assert.equal(readPendingNesting('key', 7, 1, 2), null)
    assert.equal(readPendingNesting('key', 8, 1, 2), null)
    assert.equal(readPendingNesting('key', 7, 1, 3), null)
    storage.getItem = () => JSON.stringify({ ...preview, kind: 'other' })
    assert.equal(readPendingNesting('key', 7, 1, 2), null)
    storage.getItem = () =>
        JSON.stringify({ ...preview, request: { ...record.request, preview_id: record.key } })
    assert.equal(readPendingNesting('key', 7, 1, 2), null)
})

test('legacy exact saves can recover by key without a replayable request', (t) => {
    const storage = installStorage(t)
    const { request, ...scope } = record
    for (const id of ['22222222-2222-4222-8222-222222222222', null, false, '', {}]) {
        storage.getItem = () =>
            JSON.stringify({ ...record, request: { ...request, preview_id: id } })
        assert.deepEqual(readPendingNesting('key', 7, 1, 2), {
            ...scope,
            statusOnly: true,
            algorithm: request.algorithm,
        })
        assert.equal(readPendingNesting('key', 8, 1, 2), null)
    }
    storage.getItem = () => JSON.stringify({ ...scope, statusOnly: true, confirmed: true })
    assert.deepEqual(readPendingNesting('key', 7, 1, 2), {
        ...scope,
        statusOnly: true,
        confirmed: true,
    })
})

test('confirmed save survives reload but cannot masquerade as preview', (t) => {
    const storage = installStorage(t)
    storage.getItem = () => JSON.stringify({ ...record, confirmed: true })
    assert.equal(readPendingNesting('key', 7, 1, 2)?.confirmed, true)
    storage.getItem = () => JSON.stringify({ ...record, confirmed: false })
    assert.equal(readPendingNesting('key', 7, 1, 2), null)
    storage.getItem = () => JSON.stringify({ ...record, kind: 'preview', confirmed: true })
    assert.equal(readPendingNesting('key', 7, 1, 2), null)
})
