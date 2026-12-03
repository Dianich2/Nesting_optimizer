import { test, expect } from '@playwright/test'
import { readFile } from 'node:fs/promises'
import { session } from './fixtures.mjs'

// Production images only: no routes, SQL fixture endpoints or mocked responses.
for (const [width, theme] of [[1440, 'light'], [1440, 'dark'], [390, 'light'], [390, 'dark']]) {
    test(`container production smoke ${width} ${theme}`, async ({ page, context }, info) => {
        await page.setViewportSize({ width, height: 1000 })
        const { call } = await session(page, 'doc')
        await call('GET', '/no-such-route', undefined, 404)
        await page.goto('/library')
        const sheetName = `Docker sheet ${width}`, patternName = `Docker part ${width}`
        for (const [section, name, size] of [['Поверхности', sheetName, 100], ['Лекала', patternName, 10]]) {
            await page.locator('.library-panel').filter({ has: page.getByRole('heading', { name: section, exact: true }) }).getByRole('button', { name: /Добавить/ }).click()
            const dialog = page.getByRole('dialog')
            if (!(await dialog.getByLabel('Название', { exact: true }).isVisible())) await dialog.getByRole('button', { name: 'Свойства', exact: true }).click()
            await dialog.getByLabel('Название', { exact: true }).fill(name)
            if (!(await dialog.getByLabel('Ширина', { exact: true }).isVisible())) await dialog.getByRole('button', { name: 'Инструменты', exact: true }).click()
            await dialog.getByLabel('Ширина', { exact: true }).fill(String(size))
            await dialog.getByLabel('Высота', { exact: true }).fill(String(size))
            await dialog.getByRole('button', { name: 'Создать', exact: true }).click()
            await expect(dialog).toBeHidden()
        }
        await page.goto('/projects')
        await page.getByRole('button', { name: /Новый проект/ }).click()
        const projectName = `Docker smoke ${width}`
        await page.getByPlaceholder('Название проекта').fill(projectName)
        await page.getByRole('button', { name: 'Создать проект' }).click()
        await page.locator('article').filter({ hasText: projectName }).getByRole('link').first().click()
        const projectId = Number(new URL(page.url()).pathname.match(/projects\/(\d+)/)[1])
        for (const [section, name] of [['Поверхности', sheetName], ['Лекала', patternName]]) {
            await page.locator('.project-resource-panel').filter({ has: page.getByRole('heading', { name: section, exact: true }) }).getByRole('button', { name: 'Добавить из библиотеки' }).click()
            const picker = page.getByRole('dialog')
            await picker.getByRole('listitem').filter({ hasText: name }).getByRole('button', { name: 'Добавить', exact: true }).click()
            await expect(picker.getByRole('status')).toContainText('Добавлен экземпляр')
            await picker.getByRole('button', { name: 'Закрыть', exact: true }).click()
        }
        await page.getByRole('link', { name: 'Открыть раскрой' }).click()
        const base = new URL(page.url()).pathname.replace(/\/nesting$/, '')
        await expect(page.getByRole('button', { name: 'Выйти', exact: true })).toBeVisible()
        if ((await page.locator('html').getAttribute('data-theme')) !== theme)
            await page.getByRole('button', { name: theme === 'dark' ? 'Включить тёмную тему' : 'Включить светлую тему' }).click()
        await expect(page.locator('html')).toHaveAttribute('data-theme', theme)
        const toggle = page.getByRole('button', { name: 'Лекала', exact: true })
        if ((await toggle.getAttribute('aria-expanded')) === 'false') await toggle.click()
        await page.getByRole('button', { name: new RegExp(`Добавить на поверхность.*${patternName}`) }).click()
        const canvas = page.locator('svg[aria-label="Рабочая поверхность раскроя"]')
        await expect(canvas).toBeVisible()
        await canvas.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))))
        const point = await canvas.evaluate(svg => { const p = new DOMPoint(50, 50).matrixTransform(svg.getScreenCTM()); return { x: p.x, y: p.y } })
        await page.mouse.click(point.x, point.y)
        await expect(canvas.getByRole('button', { name: /Размещение №/ })).toHaveCount(1)
        await page.getByRole('button', { name: 'Автоматический раскрой', exact: true }).click()
        await page.getByRole('spinbutton', { name: patternName }).fill('1')
        const saved = page.waitForResponse(r => r.url().endsWith('/nesting') && r.request().method() === 'POST')
        await page.getByRole('button', { name: 'Рассчитать и сохранить', exact: true }).click()
        expect((await saved).status()).toBe(202)
        await expect(page.getByText('Сохранено · размещено 1 из 1',{exact:true})).toBeVisible()
        const patterns = (await call('GET', `/projects/${projectId}/patterns`)).items
        for (const algorithm of ['baseline', 'nfp_greedy', 'genetic', 'simulated_annealing', 'hybrid']) {
            const input = { algorithm, patterns: [{ project_pattern_id: patterns[0].id, quantity: 2 }], allowed_rotations: [0], keep_existing: false }
            const headers = { 'Idempotency-Key': crypto.randomUUID() }
            const accepted = await call('POST', base + '/nesting', input, 202, headers)
            expect(accepted.operation_key).toBe(headers['Idempotency-Key'])
            let status
            await expect.poll(async () => {
                status = await call('GET', base + '/nesting/operations/' + accepted.operation_key)
                return status.status
            }, {timeout: 20000}).toBe('completed')
            const result = status.result
            expect(result.placements).toHaveLength(2)
            expect(result.metrics.placed_count).toBe(2)
            expect(result.metrics.requested_count).toBe(2)
            expect(result.metrics.surface_area).toBe(10000)
            expect(result.metrics.utilization).toBeCloseTo(0.02, 8)
            expect(result.quality.used_area).toBeGreaterThanOrEqual(200)
            expect(await call('POST', base + '/nesting', input, 200, headers)).toEqual(result)
            await call('POST', base + '/nesting', { ...input, keep_existing: true }, 409, headers)
            expect((await call('GET', base + '/nesting/operations/' + headers['Idempotency-Key'])).status).toBe('completed')
        }
        const refreshed = page.waitForResponse(r => r.url().endsWith('/auth/browser/refresh'))
        await page.reload()
        expect((await refreshed).status()).toBe(200)
        await expect(canvas.getByRole('button', { name: /Размещение №/ })).toHaveCount(2)
        if (!(await page.getByRole('button', { name: 'История', exact: true }).isVisible()))
            await page.getByRole('button', { name: 'Панель', exact: true }).click()
        await page.getByRole('button', { name: 'История', exact: true }).click()
        await expect(page.locator('.nesting-history tbody tr')).toHaveCount(6)
        await page.screenshot({ path: info.outputPath(`docker-history-${width}-${theme}.png`) })
        const more = page.locator('.nesting-page summary').filter({ hasText: 'Ещё' })
        for (const format of ['SVG', 'отчёта JSON']) {
            const button = page.getByRole('button', { name: `Экспорт ${format}`, exact: true })
            if (!(await button.isVisible())) await more.click()
            const download = page.waitForEvent('download'); await button.click()
            const file = await download, path = info.outputPath(format === 'SVG' ? 'docker.svg' : 'docker.json')
            await file.saveAs(path)
            const text = await readFile(path, 'utf8')
            if (format === 'SVG') expect(text).toContain('<svg')
            else expect(JSON.parse(text).placements).toHaveLength(2)
        }
        const cookie = (await context.cookies()).find(c => c.name === 'nesting_refresh')
        expect(cookie.httpOnly).toBe(true); expect(cookie.sameSite).toBe('Strict'); expect(cookie.path).toBe('/api/v1/auth/browser'); expect(cookie.secure).toBe(false)
        const csrf = await page.request.post('/api/v1/auth/browser/refresh', { headers: { Origin: 'http://untrusted.example' } })
        expect(csrf.status()).toBe(403)
        const logout = page.waitForResponse(r => r.url().endsWith('/auth/browser/logout'))
        await page.getByRole('button', { name: 'Выйти', exact: true }).click()
        expect((await logout).status()).toBe(204)
        await expect(page).toHaveURL(/\/login/)
        expect((await context.cookies()).some(c => c.name === 'nesting_refresh')).toBe(false)
    })
}
