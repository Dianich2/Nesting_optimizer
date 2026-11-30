import test from 'node:test'
import assert from 'node:assert/strict'
import { runNesting, reconcileSavedNesting, readPendingNesting } from '../src/features/nesting/runNesting.ts'
import { ApiError } from '../src/shared/api/http.ts'
import { getApiErrorMessage } from '../src/shared/api/errorMessages.ts'
const expired = new ApiError(410, 'nesting_result_expired', 'private driver error')
for (const source of ['POST', 'GET']) for (const fails of [false, true]) {
    test(`expired ${source}, placements failure=${fails}, no historical confirmation or extra POST`, async () => {
        const calls = []
        let synchronized = false
        const request = async (path, options) => {
            calls.push([path, options?.method ?? 'GET'])
            if (path.endsWith('/placements')) {
                if (fails) throw Error('offline')
                return { items: [{ id: 99 }] }
            }
            throw expired
        }
        const sync = items => { synchronized = true; assert.deepEqual(items, [{ id: 99 }]) }
        const result = source === 'POST'
            ? await runNesting(request, '/s', {}, assert.fail, sync, 'uuid', true)
            : await reconcileSavedNesting(request, '/s', 'uuid', assert.fail, sync)
        assert.equal(result.status, 'expired')
        assert.equal(result.synchronized, !fails)
        assert.equal(synchronized, !fails)
        assert.equal(calls.filter(([, method]) => method === 'POST').length, source === 'POST' ? 1 : 0)
        assert.equal(calls.length, 2)
        if (fails) {
            const again = await reconcileSavedNesting(async path => path.endsWith('/placements') ? { items: [] } : Promise.reject(expired), '/s', 'uuid', assert.fail, () => {})
            assert.deepEqual(again, { status: 'expired', synchronized: true })
        }
    })
}
test('expired localization ignores unsafe stored text', () => {
    assert.match(getApiErrorMessage(expired), /срок|Срок/)
    assert(!getApiErrorMessage(expired).includes('private'))
})
test('expired pending flag survives reload and scope remains checked', () => {
    const record = { key: '11111111-1111-4111-8111-111111111111', userId: 1, projectId: 2, surfaceId: 3, statusOnly: true, resultExpired: true }
    globalThis.sessionStorage = { getItem: () => JSON.stringify(record) }
    assert.equal(readPendingNesting('key', 1, 2, 3).resultExpired, true)
    assert.equal(readPendingNesting('key', 4, 2, 3), null)
    delete globalThis.sessionStorage
})
