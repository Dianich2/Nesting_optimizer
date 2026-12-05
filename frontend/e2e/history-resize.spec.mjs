import { expect, test } from '@playwright/test'
import { dataset, session } from './fixtures.mjs'

const historyPanel = (page) => page.getByRole('region', { name: 'История запусков' })
const inspector = (page) => page.getByRole('complementary', { name: 'Свойства раскроя' })
const handle = (page) => page.getByRole('separator', { name: 'Ширина панели истории' })
const canvas = (page) => page.getByLabel('Рабочая поверхность раскроя', { exact: true })
const paneButton = (page) => page.getByRole('button', { name: 'Панель', exact: true })
const historyTab = (page) => inspector(page).getByRole('button', { name: 'История', exact: true })
const propertiesTab = (page) => inspector(page).getByRole('button', { name: 'Свойства', exact: true })
const expand = (page) => historyPanel(page).getByRole('button', { name: 'Развернуть историю', exact: true })
const restore = (page) => historyPanel(page).getByRole('button', { name: 'Вернуть размер', exact: true })
const historyRequest = (request) => new URL(request.url()).pathname.endsWith('/nesting/history')
const mutations = (request) => /\/api\/v1\/projects\/.*\/(nesting|placements)/.test(request.url()) &&
    ['POST', 'PATCH', 'DELETE'].includes(request.method())

async function openHistory(page) {
    if (await paneButton(page).getAttribute('aria-expanded') === 'false') await paneButton(page).click()
    await historyTab(page).click()
    await expect(historyPanel(page)).toBeVisible()
}

async function dimensions(page) {
    return {
        workspace: (await page.locator('.nesting-workspace').boundingBox()).width,
        inspector: (await inspector(page).boundingBox()).width,
        canvas: (await canvas(page).boundingBox())?.width ?? 0,
    }
}

async function assertNoPageOverflow(page) {
    expect(await page.evaluate(() => document.documentElement.scrollWidth -
        document.documentElement.clientWidth)).toBeLessThanOrEqual(1)
}

async function beginDrag(page) {
    const separator = handle(page)
    await separator.evaluate((el) => {
        el.addEventListener('pointerdown', (event) => { el.dataset.testPointer = String(event.pointerId) }, { once: true })
    })
    const box = await separator.boundingBox()
    const start = { x: box.x + box.width / 2, y: box.y + Math.min(box.height / 2, 240) }
    await page.mouse.move(start.x, start.y)
    await page.mouse.down()
    const id = Number(await separator.getAttribute('data-test-pointer'))
    expect(id).toBeGreaterThan(0)
    await expect.poll(() => separator.evaluate((el, id) => el.hasPointerCapture(id), id)).toBe(true)
    return { ...start, id }
}

async function drag(page, offset) {
    const start = await beginDrag(page)
    await page.mouse.move(start.x + offset, start.y, { steps: 4 })
    await page.mouse.up()
}

async function seedRun(call, d, quantity = 1) {
    return await call('POST', d.base + '/nesting', {
        algorithm: 'baseline',
        patterns: [{ project_pattern_id: d.patterns[0].id, quantity }],
        allowed_rotations: [0],
        keep_existing: false,
    }, 200, { 'Idempotency-Key': crypto.randomUUID() })
}

test('history separator captures the pointer, clamps the split and releases it on interruption', async ({ page }) => {
    const { call } = await session(page, 'historydrag')
    const d = await dataset(call, 'History drag')
    await page.goto(d.base + '/nesting')
    await openHistory(page)
    await expect(historyPanel(page).getByText('На этой странице нет запусков.')).toBeVisible()
    const initial = await dimensions(page)
    expect(initial.inspector / initial.workspace).toBeGreaterThan(0.42)
    expect(initial.inspector / initial.workspace).toBeLessThan(0.54)
    const separator = handle(page)
    await expect(separator).toHaveAttribute('aria-orientation', 'vertical')
    const userSelect = () => page.locator('.nesting-workspace').evaluate((el) => getComputedStyle(el).userSelect)
    const normalUserSelect = await userSelect()
    const start = await beginDrag(page)
    await expect.poll(userSelect).toBe('none')
    await page.mouse.move(start.x - 90, start.y + 100)
    await expect.poll(async () => (await dimensions(page)).inspector).toBeGreaterThan(initial.inspector + 75)
    await expect.poll(async () => (await dimensions(page)).canvas).toBeLessThan(initial.canvas - 75)
    await expect.poll(() => separator.evaluate((el, id) => el.hasPointerCapture(id), start.id)).toBe(true)
    await page.mouse.move(1, start.y + 150)
    await expect.poll(async () => Math.abs((await dimensions(page)).inspector -
        Number(await separator.getAttribute('aria-valuemax')))).toBeLessThanOrEqual(2)
    expect((await dimensions(page)).canvas).toBeGreaterThanOrEqual(235)
    await assertNoPageOverflow(page)
    await page.mouse.move(1438, start.y)
    await expect.poll(async () => Math.abs((await dimensions(page)).inspector -
        Number(await separator.getAttribute('aria-valuemin')))).toBeLessThanOrEqual(2)
    expect((await dimensions(page)).inspector).toBeGreaterThanOrEqual(298)
    await page.mouse.up()
    await expect.poll(() => separator.evaluate((el, id) => el.hasPointerCapture(id), start.id)).toBe(false)
    await expect.poll(userSelect).toBe(normalUserSelect)

    // Use real keyboard focus to exercise :focus-visible.
    await page.keyboard.press('Tab')
    await separator.focus()
    await expect(separator).toBeFocused()
    expect(await separator.evaluate((el) => {
        const style = getComputedStyle(el)
        const indicator = getComputedStyle(el, '::before')
        return el.matches(':focus-visible') && (
            style.outlineStyle !== 'none' || indicator.outlineStyle !== 'none' ||
            style.boxShadow !== 'none' || indicator.boxShadow !== 'none'
        )
    })).toBe(true)
    const minimum = (await dimensions(page)).inspector
    await page.keyboard.press('ArrowLeft')
    await expect.poll(async () => (await dimensions(page)).inspector).toBeGreaterThan(minimum + 10)
    await page.keyboard.press('ArrowRight')
    await expect.poll(async () => (await dimensions(page)).inspector).toBeCloseTo(minimum, 0)

    const cancelled = await beginDrag(page)
    await page.mouse.move(cancelled.x - 40, cancelled.y)
    await separator.dispatchEvent('pointercancel', { pointerId: cancelled.id, pointerType: 'mouse', isPrimary: true })
    await expect.poll(() => separator.evaluate((el, id) => el.hasPointerCapture(id), cancelled.id)).toBe(false)
    const afterCancel = (await dimensions(page)).inspector
    await page.mouse.move(cancelled.x - 100, cancelled.y)
    await page.mouse.up()
    expect((await dimensions(page)).inspector).toBeCloseTo(afterCancel, 0)
    await expect.poll(userSelect).toBe(normalUserSelect)

    const lost = await beginDrag(page)
    await page.mouse.move(lost.x - 40, lost.y)
    await separator.evaluate((el, id) => el.releasePointerCapture(id), lost.id)
    await page.mouse.move(lost.x - 60, lost.y)
    await expect.poll(userSelect).toBe(normalUserSelect)
    await page.mouse.up()
    expect((await dimensions(page)).inspector).toBeCloseTo(afterCancel, 0)

    for (const control of [paneButton(page), propertiesTab(page)]) {
        const interrupted = await beginDrag(page)
        const capturedElement = await separator.elementHandle()
        await page.mouse.move(interrupted.x - 45, interrupted.y)
        // Activate another control while the primary pointer is captured.
        await control.evaluate((button) => button.click())
        await expect(separator).toHaveCount(0)
        await expect.poll(() => capturedElement.evaluate((el, id) => el.hasPointerCapture(id), interrupted.id)).toBe(false)
        await expect.poll(userSelect).toBe(normalUserSelect)
        await page.mouse.move(interrupted.x - 130, interrupted.y)
        await page.mouse.up()
        await openHistory(page)
        await expect(separator).toBeVisible()
    }
    await assertNoPageOverflow(page)
})

test('expanded history keeps comparisons and pagination, and remembers only the split width', async ({ page }) => {
    const { call } = await session(page, 'historywidth')
    const d = await dataset(call, 'History settings')
    const other = await call('POST', `/projects/${d.project.id}/surfaces`, {
        source_surface_id: d.original.id, scale: 1.1,
    }, 201)
    for (let i = 0; i < 11; i++) await seedRun(call, d)
    await seedRun(call, d, 2)
    await page.goto(d.base + '/nesting')
    await openHistory(page)
    const history = historyPanel(page)
    const checkboxes = history.getByRole('checkbox', { name: /Сравнить запуск/ })
    const pager = history.getByRole('navigation', { name: 'Страницы истории' })
    const comparison = history.getByRole('region', { name: 'Сравнение запусков' })
    await checkboxes.nth(1).check()
    await checkboxes.first().check()
    await expect(comparison.getByText('Разные исходные условия. Результаты нельзя ранжировать вместе.')).toBeVisible()
    await comparison.getByRole('button', { name: /Исключить запуск/ }).last().click()
    await pager.getByRole('button', { name: 'Вперёд' }).click()
    await expect(checkboxes).toHaveCount(2)
    await checkboxes.first().check()
    await expect(comparison.getByText(/Лучший результат по Fitness/)).toHaveCount(2)
    const comparedBefore = await comparison.locator('tbody th').allTextContents()
    const requests = []
    page.on('request', (request) => {
        if (historyRequest(request) || mutations(request)) requests.push(request.method())
    })
    const initial = (await dimensions(page)).inspector
    await drag(page, -75)
    const preferred = (await dimensions(page)).inspector
    expect(preferred).toBeGreaterThan(initial + 55)
    await expand(page).click()
    await expect(restore(page)).toBeVisible()
    await expect(handle(page)).toHaveCount(0)
    await expect(page.getByRole('link', { name: '← Состав проекта' })).toBeVisible()
    await expect(paneButton(page)).toBeVisible()
    await expect.poll(async () => {
        const live = await dimensions(page)
        return live.workspace - live.inspector
    }).toBeLessThanOrEqual(4)
    await expect(pager).toContainText('Страница 2')
    await expect(checkboxes.first()).toBeChecked()
    await expect(comparison.locator('tbody th')).toHaveText(comparedBefore)
    await restore(page).click()
    await expect.poll(async () => (await dimensions(page)).inspector).toBeCloseTo(preferred, 0)
    await expect(pager).toContainText('Страница 2')
    await expect(checkboxes.first()).toBeChecked()
    await expect(comparison.locator('tbody th')).toHaveText(comparedBefore)
    expect(requests).toEqual([])

    await paneButton(page).click()
    await expect(history).toHaveCount(0)
    await openHistory(page)
    await expect.poll(async () => (await dimensions(page)).inspector).toBeCloseTo(preferred, 0)
    for (const tab of [propertiesTab(page), inspector(page).getByRole('button', { name: 'Автораскрой', exact: true })]) {
        await tab.click()
        await expect(handle(page)).toHaveCount(0)
        expect((await dimensions(page)).inspector).toBeLessThan(300)
        await openHistory(page)
        await expect.poll(async () => (await dimensions(page)).inspector).toBeCloseTo(preferred, 0)
    }
    await expand(page).click()
    await page.reload()
    await openHistory(page)
    await expect(expand(page)).toBeVisible()
    await expect.poll(async () => (await dimensions(page)).inspector).toBeCloseTo(preferred, 0)
    await page.getByRole('button', { name: 'Поверхность', exact: true }).click()
    await page.getByRole('dialog', { name: 'Выбор поверхности' })
        .getByRole('button', { name: `Открыть поверхность №${other.id}`, exact: true }).click()
    await expect(page).toHaveURL(new RegExp(`/surfaces/${other.id}/nesting$`))
    await openHistory(page)
    await expect(history.getByText('На этой странице нет запусков.')).toBeVisible()
    await expect.poll(async () => (await dimensions(page)).inspector).toBeCloseTo(preferred, 0)
})

test('history clamps to a narrow workspace, scrolls each mobile table and restores desktop preference', async ({ page }) => {
    const { call } = await session(page, 'historycompact')
    const d = await dataset(call, 'Narrow history')
    await seedRun(call, d)
    await seedRun(call, d)
    await page.goto(d.base + '/nesting')
    await openHistory(page)
    const history = historyPanel(page)
    const checkboxes = history.getByRole('checkbox', { name: /Сравнить запуск/ })
    await checkboxes.first().check()
    await checkboxes.last().check()
    const patternsButton = page.getByRole('button', { name: 'Лекала', exact: true })
    await patternsButton.click()
    const start = await beginDrag(page)
    await page.mouse.move(1, start.y)
    await page.mouse.up()
    const preferred = (await dimensions(page)).inspector
    expect(preferred).toBeGreaterThan(900)
    await patternsButton.click()
    await expect.poll(async () => (await dimensions(page)).inspector).toBeLessThan(preferred - 100)
    expect((await dimensions(page)).canvas).toBeGreaterThanOrEqual(235)

    const splitResize = await beginDrag(page)
    await page.setViewportSize({ width: 1024, height: 900 })
    await expect(handle(page)).toBeVisible()
    await expect.poll(() => handle(page).evaluate((el, id) => el.hasPointerCapture(id), splitResize.id)).toBe(false)
    await page.mouse.up()
    await assertNoPageOverflow(page)
    expect((await dimensions(page)).inspector).toBeLessThan(preferred)
    const compactResize = await beginDrag(page)
    const capturedElement = await handle(page).elementHandle()
    await page.setViewportSize({ width: 701, height: 850 })
    await expect(handle(page)).toHaveCount(0)
    await expect.poll(() => capturedElement.evaluate((el, id) => el.hasPointerCapture(id), compactResize.id)).toBe(false)
    await expect(page.locator('.nesting-workspace')).not.toHaveCSS('user-select', 'none')
    await page.mouse.up()
    await assertNoPageOverflow(page)

    await page.setViewportSize({ width: 390, height: 850 })
    await openHistory(page)
    await expect(handle(page)).toHaveCount(0)
    const mobile = await dimensions(page)
    expect(mobile.inspector / mobile.workspace).toBeGreaterThan(0.9)
    await assertNoPageOverflow(page)
    const scrolls = history.locator('.nesting-history-scroll')
    await expect(scrolls).toHaveCount(2)
    for (const scroll of await scrolls.all()) {
        const position = await scroll.evaluate((el) => {
            el.scrollLeft = el.scrollWidth
            return { left: el.scrollLeft, excess: el.scrollWidth - el.clientWidth }
        })
        expect(position.excess).toBeGreaterThan(0)
        expect(position.left).toBe(position.excess)
    }
    await expect(history.getByRole('navigation', { name: 'Страницы истории' })).toBeVisible()
    await history.getByRole('button', { name: 'Закрыть историю', exact: true }).click()
    await expect(history).toHaveCount(0)
    await expect(paneButton(page)).toBeFocused()
    await expect(canvas(page)).toBeVisible()
    await openHistory(page)
    await expect(history.getByRole('checkbox', { name: /Сравнить запуск/, checked: true })).toHaveCount(2)
    await page.setViewportSize({ width: 1440, height: 1000 })
    await expect(handle(page)).toBeVisible()
    await expect.poll(async () => (await dimensions(page)).inspector).toBeCloseTo(preferred, 0)
    await assertNoPageOverflow(page)
})

test('expanded empty history keeps loading and retry usable', async ({ page }) => {
    const { call } = await session(page, 'historyload')
    const d = await dataset(call, 'History retry')
    const failure = Promise.withResolvers()
    await page.route('**/nesting/history?*', async (route) => {
        await failure.promise
        await route.fulfill({ status: 503, json: { error: { code: 'internal_error' } } })
    }, { times: 1 })
    await page.goto(d.base + '/nesting')
    await openHistory(page)
    const history = historyPanel(page)
    try {
        await expect(history.getByText('Загружаем историю…')).toBeVisible()
        await expand(page).click()
        await expect(history.getByText('Загружаем историю…')).toBeVisible()
    } finally { failure.resolve() }
    await expect(history.getByRole('alert')).toBeVisible()
    await history.getByRole('button', { name: 'Повторить', exact: true }).click()
    await expect(history.getByText('На этой странице нет запусков.')).toBeVisible()
    await expect(restore(page)).toBeVisible()
    await restore(page).click()
    await expect(handle(page)).toBeVisible()
})

async function worldPoint(page, x, y) {
    const svg = canvas(page)
    await expect.poll(() => svg.evaluate((el) => {
        const box = el.getBoundingClientRect()
        return Math.abs(el.viewBox.baseVal.width / el.viewBox.baseVal.height - box.width / box.height)
    })).toBeLessThan(0.002)
    return await svg.evaluate((el, { x, y }) => {
        const point = new DOMPoint(x, y).matrixTransform(el.getScreenCTM())
        return { x: point.x, y: point.y }
    }, { x, y })
}

test('history resize and expansion preserve canvas view, selection and manual editing', async ({ page }) => {
    const { call } = await session(page, 'historycanvas')
    const d = await dataset(call, 'History and canvas')
    const placements = async () => (await call('GET', d.base + '/placements')).items
    await page.goto(d.base + '/nesting')
    const svg = canvas(page)
    async function addAt(x, y) {
        await page.getByRole('button', { name: /Добавить на поверхность.*Part 0/ }).click()
        const point = await worldPoint(page, x, y)
        await page.mouse.click(point.x, point.y)
    }
    await addAt(32, 30)
    const persisted = svg.getByRole('button', { name: /^Размещение №[1-9]\d*$/ })
    await expect(persisted).toHaveCount(1)
    const [before] = await placements()
    const placement = svg.getByRole('button', { name: `Размещение №${before.id}`, exact: true })
    await expect(placement).toHaveAttribute('fill', '#e9434b')
    await page.getByRole('button', { name: 'Приблизить', exact: true }).click()
    const pan = page.getByRole('button', { name: 'Перемещение поля', exact: true })
    const svgBox = await svg.boundingBox()
    const unpanned = await svg.getAttribute('viewBox')
    await pan.click()
    await page.mouse.move(svgBox.x + svgBox.width / 2, svgBox.y + svgBox.height / 2)
    await page.mouse.down()
    await page.mouse.move(svgBox.x + svgBox.width / 2 + 20, svgBox.y + svgBox.height / 2 + 15)
    await page.mouse.up()
    await expect(svg).not.toHaveAttribute('viewBox', unpanned)
    await pan.click()
    await openHistory(page)
    await drag(page, 62)
    await drag(page, -93)
    await worldPoint(page, before.x, before.y)
    const view = await svg.getAttribute('viewBox')
    const zoom = await page.getByLabel('Масштаб полотна').textContent()
    const writes = []
    page.on('request', (request) => { if (mutations(request)) writes.push(request.method()) })
    for (let i = 0; i < 2; i++) {
        await expand(page).click()
        await expect(restore(page)).toBeVisible()
        await restore(page).click()
        await worldPoint(page, before.x, before.y)
        await expect(placement).toHaveAttribute('fill', '#e9434b')
        await expect(page.getByLabel('Масштаб полотна')).toHaveText(zoom)
        await expect.poll(async () => {
            const values = (await svg.getAttribute('viewBox')).split(' ').map(Number)
            const previous = view.split(' ').map(Number)
            return Math.max(...values.map((value, j) => Math.abs(value - previous[j])))
        }).toBeLessThan(0.01)
    }
    expect(writes).toEqual([])
    expect(await placements()).toEqual([before])

    const from = await worldPoint(page, before.x - 2, before.y - 2)
    const to = await worldPoint(page, before.x + 10, before.y - 2)
    const movedResponse = page.waitForResponse((response) =>
        response.request().method() === 'PATCH' && response.url().endsWith(`/placements/${before.id}`))
    await page.mouse.move(from.x, from.y)
    await page.mouse.down()
    await page.mouse.move(to.x, to.y, { steps: 5 })
    await page.mouse.up()
    const response = await movedResponse
    expect(response.status()).toBe(200)
    const moved = await response.json()
    expect(moved.x).toBeCloseTo(before.x + 12, 0)
    expect(moved.y).toBeCloseTo(before.y, 0)
    await page.getByText('Ещё', { exact: true }).click()
    await page.getByRole('button', { name: 'Отменить действие', exact: true }).click()
    await expect.poll(async () => (await placements())[0].x).toBe(before.x)
    await page.getByRole('button', { name: 'Повторить действие', exact: true }).click()
    await expect.poll(async () => (await placements())[0].x).toBe(moved.x)
    await page.getByText('Ещё', { exact: true }).click()
    await addAt(moved.x, moved.y)
    const draft = svg.getByRole('button', { name: 'Размещение №-1', exact: true })
    await expect(draft).toHaveAttribute('fill', '#dc2626')
    await historyTab(page).click()
    const decision = page.getByRole('dialog', { name: 'Есть несохранённое размещение' })
    await expect(decision).toBeVisible()
    await decision.getByRole('button', { name: 'Продолжить редактирование' }).click()
    await expect(draft).toBeVisible()
    expect(await placements()).toHaveLength(1)
    expect(writes).toEqual(['PATCH', 'PATCH', 'PATCH'])
})
