import { test, expect } from '@playwright/test'
import { session, dataset, rect, sqlStats } from './fixtures.mjs'
for (const [width, theme] of [[1440, 'light'], [390, 'dark']]) {
    test(`expired technical result safely recovers ${width} ${theme}`, async ({ page }, info) => {
        await page.setViewportSize({ width, height: 1000 })
        const { call } = await session(page, 'exp')
        const d = await dataset(call, 'Expired result', [rect(10, 10)])
        const input = { algorithm: 'baseline', patterns: [{ project_pattern_id: d.patterns[0].id, quantity: 1 }], allowed_rotations: [0], keep_existing: true }
        const key = crypto.randomUUID()
        await call('POST', d.base + '/nesting', input, 200, { 'Idempotency-Key': key })
        const current = await call('GET', d.base + '/placements')
        const compact = await page.request.get(`${process.env.NESTING_E2E_STATS}?history_fixture=compact&surface_id=${d.surface.id}&key=${key}`)
        expect(compact.status()).toBe(200)
        expect((await compact.json()).compacted).toBe(1)
        expect((await call('POST', d.base + '/nesting', input, 410, { 'Idempotency-Key': key })).error.code).toBe('nesting_result_expired')
        expect((await call('POST', d.base + '/nesting', { ...input, keep_existing: false }, 409, { 'Idempotency-Key': key })).error.code).toBe('conflict_error')
        expect((await call('GET', d.base + '/nesting/operations/' + key, undefined, 410)).error.code).toBe('nesting_result_expired')
        await call('DELETE', d.base + '/nesting/operations/' + key, undefined, 404)
        const before = await sqlStats(page, d.surface.id)
        const who = await call('GET', '/users/me')
        await page.evaluate(({ owner, d, key, theme, width, input }) => {
            sessionStorage.setItem(`nesting.pending:${owner}:${d.base}`, JSON.stringify({ key, userId: owner, projectId: d.project.id, surfaceId: d.surface.id, ...(width === 1440 ? { request: input } : { statusOnly: true }) }))
            localStorage.setItem('nesting-optimizer-theme', theme)
        }, { owner: who.id, d, key, theme, width, input })
        // Gate the fault on the real 410 response; StrictMode may repeat initial reads.
        let recovering = false
        await page.route('**/nesting/operations/*', async route => {
            const response = await route.fetch()
            if (response.status() === 410) recovering = true
            await route.fulfill({ response })
        })
        await page.route('**/placements', route => recovering ? route.abort() : route.continue())
        let posts = 0
        page.on('request', r => { if (r.method() === 'POST' && r.url().endsWith('/nesting')) posts++ })
        await page.goto(d.base + '/nesting')
        await expect(page.locator('html')).toHaveAttribute('data-theme', theme)
        if (width === 1440) await page.getByRole('button', { name: 'Проверить статус', exact: true }).click()
        await expect(page.getByText('Срок хранения технического результата истёк.', { exact: false })).toBeVisible()
        expect(await page.evaluate(() => Object.keys(sessionStorage).filter(k => k.startsWith('nesting.pending:')).length)).toBe(1)
        const add = page.locator('.nesting-button').filter({ hasText: 'Добавить на поверхность' }).first()
        await expect(add).toBeDisabled()
        await expect(page.getByRole('button', { name: 'Повторить тот же запуск' })).toHaveCount(0)
        await page.screenshot({ path: info.outputPath(`expired-blocked-${width}-${theme}.png`) })
        await page.reload()
        await expect(page.getByText('Срок хранения технического результата истёк.', { exact: false })).toBeVisible()
        expect(posts).toBe(0)
        await page.unroute('**/placements')
        await page.getByRole('button', { name: 'Проверить статус', exact: true }).click()
        await expect(page.getByText('Загружена текущая сохранённая раскладка;', { exact: false })).toBeVisible()
        expect(await page.evaluate(() => Object.keys(sessionStorage).filter(k => k.startsWith('nesting.pending:')).length)).toBe(0)
        expect(posts).toBe(0)
        await expect(add).toBeEnabled()
        expect((await sqlStats(page, d.surface.id)).optimize_calls).toBe(before.optimize_calls)
        expect((await sqlStats(page, d.surface.id)).registered_runs).toBe(before.registered_runs)
        expect(await call('GET', d.base + '/placements')).toEqual(current)
        await page.screenshot({ path: info.outputPath(`expired-recovered-${width}-${theme}.png`) })
        const next = await call('POST', d.base + '/nesting', { ...input, keep_existing: false }, 200, { 'Idempotency-Key': crypto.randomUUID() })
        expect(next.placements.length).toBe(1)
    })
}
