import { test, expect } from '@playwright/test'
import { session, dataset, rect, sqlStats } from './fixtures.mjs'

test('history cells stay aligned for stored quality, legacy rows, zeroes and unfinished runs', async ({ page }) => {
    const { call } = await session(page, 'historycolumns')
    const d = await dataset(call, 'History columns')
    const fixture = await page.request.get(
        `${process.env.NESTING_E2E_STATS}?history_fixture=columns&surface_id=${d.surface.id}`,
    )
    expect(fixture.status()).toBe(200)
    expect(await fixture.json()).toEqual({ rows: 7 })
    const { items } = await call('GET', d.base + '/nesting/history')
    await page.goto(d.base + '/nesting')
    await page.getByRole('button', { name: 'История', exact: true }).click()
    const history = page.getByRole('region', { name: 'История запусков' })
    await expect(history.getByRole('columnheader')).toHaveText([
        'Сравнение', 'Запуск', 'Дата', 'Алгоритм', 'Статус', 'Размещено / запрошено',
        'Использование', 'Габариты', 'Площадь габарита', 'Плотность', 'Время вычисления',
        'Полная длительность', 'Режим',
    ])
    await expect(history.locator('tbody tr')).toHaveCount(7)
    const expected = [
        ['Успешно', '1 / 1', '0,8%', '10 × 8', '80', '100%', '1,25 с', '2 с', 'Замена'],
        ['Успешно', '1 / 2', '0,5%', '—', '—', '—', '0,5 с', '—', 'Сохранение'],
        ['Успешно', '0 / 3', '0%', '0 × 0', '0', '0%', '0 с', '2 с', 'Замена'],
        ['В очереди', '— / 4', '—', '—', '—', '—', '—', '—', 'Замена'],
        ['Выполняется', '— / 5', '—', '—', '—', '—', '—', '—', 'Замена'],
        ['Отменено', '— / 6', '—', '—', '—', '—', '—', '2 с', 'Замена'],
        ['Ошибка', '— / 7', '—', '—', '—', '—', '—', '2 с', 'Замена'],
    ]
    for (const [index, [status, ...metrics]] of expected.entries()) {
        const run = items.find((item) => item.requested_count === index + 1)
        const row = history.getByRole('row').filter({
            has: page.getByRole('cell', { name: `№${run.id}`, exact: true }),
        })
        const cells = row.getByRole('cell')
        await expect(cells).toHaveCount(13)
        await expect(cells.nth(4).locator('.nesting-run-status')).toHaveText(status)
        expect((await cells.allTextContents()).slice(5).map((text) => text.trim())).toEqual(metrics)
    }
})

for (const width of [1440, 390])
    for (const theme of ['light', 'dark']) {
        test(`history lifecycle ${width} ${theme}`, async ({ page }, info) => {
            test.setTimeout(90000)
            await page.setViewportSize({ width, height: 1000 })
            const { call } = await session(page, 'hist')
            const d = await dataset(call, 'History lifecycle', [rect(10, 10)])
            await call(
                'POST',
                d.base + '/nesting',
                {
                    algorithm: 'baseline',
                    patterns: [{ project_pattern_id: d.patterns[0].id, quantity: 1 }],
                    allowed_rotations: [0],
                    keep_existing: true,
                },
                200,
                { 'Idempotency-Key': crypto.randomUUID() },
            )
            const fixture = await page.request.get(
                `${process.env.NESTING_E2E_STATS}?history_fixture=seed&surface_id=${d.surface.id}`,
            )
            expect(fixture.status()).toBe(200)
            const { key } = await fixture.json()
            await page.goto(d.base + '/nesting')
            const toggle = page.getByRole('button', {
                name: theme === 'dark' ? 'Включить тёмную тему' : 'Включить светлую тему',
            })
            await expect(page.getByRole('button', { name: 'Выйти', exact: true })).toBeVisible()
            if ((await page.locator('html').getAttribute('data-theme')) !== theme)
                await toggle.click()
            await expect(page.locator('html')).toHaveAttribute('data-theme', theme)
            if (width < 700) await page.getByRole('button', { name: 'Панель', exact: true }).click()
            await page.getByRole('button', { name: 'История', exact: true }).click()
            const history = page.getByRole('region', { name: 'История запусков' })
            await expect(
                history.getByRole('heading', { name: 'История запусков раскроя' }),
            ).toBeVisible()
            for (const text of ['Выполняется', 'Успешно', 'Отменено', 'Таймаут', 'Ошибка'])
                await expect(history.getByText(text, { exact: true }).first()).toBeVisible()
            const running = history.locator('tbody tr').filter({ hasText: 'Выполняется' })
            await expect(running).toContainText('— / 1')
            await expect(
                history.locator('tbody tr').filter({ hasText: 'Успешно' }).first(),
            ).toContainText('0 / 1')
            await history.getByText('Причина', { exact: true }).first().click()
            await expect(history).not.toContainText('SELECT private')
            await expect(history).not.toContainText(/NaN|Invalid Date|undefined/)
            await page.screenshot({ path: info.outputPath(`history-${width}-${theme}.png`) })
            let reads = 0,
                writes = 0
            page.on('request', (r) => {
                if (r.url().includes('/nesting/history')) reads++
                if (r.method() === 'POST' && r.url().endsWith('/nesting')) writes++
            })
            await page.reload()
            if (width < 700) await page.getByRole('button', { name: 'Панель', exact: true }).click()
            await page.getByRole('button', { name: 'История', exact: true }).click()
            await expect(history.getByText('Выполняется', { exact: true })).toBeVisible()
            // Closing the panel stops polling while a run is still active.
            await page.getByRole('button', { name: 'Панель', exact: true }).click()
            const closedReads = reads
            await page.waitForTimeout(2300)
            expect(reads).toBe(closedReads)
            await page.getByRole('button', { name: 'Панель', exact: true }).click()
            await expect(history.getByText('Выполняется', { exact: true })).toBeVisible()
            if (width === 1440 && theme === 'light') {
                await page.route(
                    '**/nesting/history?*',
                    (route) =>
                        route.fulfill({ status: 503, json: { error: { code: 'internal_error' } } }),
                    { times: 1 },
                )
                await expect(history.getByRole('alert')).toBeVisible({ timeout: 7000 })
                await expect(history.getByText('Выполняется', { exact: true })).toBeVisible()
                await expect(history.getByRole('alert')).toHaveCount(0, { timeout: 7000 })
            }
            const finished = await page.request.get(
                `${process.env.NESTING_E2E_STATS}?history_fixture=finish&surface_id=${d.surface.id}&key=${key}`,
            )
            expect(finished.status()).toBe(200)
            await expect(history.getByText('Выполняется', { exact: true })).toHaveCount(0, {
                timeout: 7000,
            })
            const stable = reads
            await page.waitForTimeout(2300)
            expect(reads).toBe(stable)
            expect(writes).toBe(0)
            await history.getByRole('button', { name: 'Вперёд', exact: true }).click()
            await expect(history.getByText('Страница 2', { exact: false })).toBeVisible()
            await expect(history.locator('tbody tr')).toHaveCount(7)
            await expect(history).not.toContainText(/NaN|Invalid Date|undefined/)
            expect((await sqlStats(page, d.surface.id)).registered_runs).toBe(17)
            await page.screenshot({
                path: info.outputPath(`history-old-page-${width}-${theme}.png`),
            })
        })
    }
