import { expect,test } from '@playwright/test'
import { session,dataset,sqlStats } from './fixtures.mjs'

test('accepted job survives lost response and a new login @background', async ({page,browser}) => {
    const {call,login,password}=await session(page,'bgaccept')
    const d=await dataset(call,'Background UX')
    await page.goto(d.base+'/nesting')
    await page.getByRole('button',{name:'Автоматический раскрой',exact:true}).click()
    await page.getByRole('spinbutton',{name:'Part 0',exact:true}).fill('2')
    let key
    let acceptedAt
    await page.route('**/nesting',async(route)=>{
        if(route.request().method()!=='POST') return route.continue()
        const response=await route.fetch()
        expect(response.status()).toBe(202)
        const status=await response.json()
        expect(['queued','running']).toContain(status.status)
        key=status.operation_key
        acceptedAt=status.accepted_at
        await route.abort()
    })
    await page.getByRole('button',{name:'Рассчитать и сохранить',exact:true}).click()
    await expect.poll(()=>key).toBeTruthy()
    await page.getByRole('button',{name:'Выйти',exact:true}).click()
    await expect(page).toHaveURL(/\/login/)
    await page.close()
    const second=await browser.newContext()
    try {
        const tab=await second.newPage()
        await tab.goto('/login')
        await tab.getByLabel('Логин или электронная почта').fill(login)
        await tab.locator('#login-password').fill(password)
        await tab.getByRole('button',{name:'Войти',exact:true}).click()
        await expect(tab).toHaveURL(/\/projects/)
        await tab.goto(d.base+'/nesting')
        await expect(tab.getByRole('button',{name:'Отменить расчёт',exact:true})).toBeVisible()
        await tab.reload()
        await expect(tab.getByRole('button',{name:'Отменить расчёт',exact:true})).toBeVisible()
        await expect(tab.getByText('Сохранено · размещено 2 из 2',{exact:true})).toBeVisible({timeout:15000})
        expect(await sqlStats(tab,d.surface.id)).toMatchObject({placements:2,nesting_runs:1,optimize_calls:1})
        expect(Number.isFinite(Date.parse(acceptedAt))).toBe(true)
    } finally { await second.close() }
})

test('cancel background replacement preserves the previous layout @background', async ({page}) => {
    const {call}=await session(page,'bgcancel')
    const d=await dataset(call,'Cancel replace')
    await call('POST',d.base+'/placements',{
        project_pattern_id:d.patterns[0].id,x:40,y:40,rotation:90,
    },201)
    const previous = (await call('GET',d.base+'/placements')).items
    await page.goto(d.base+'/nesting')
    await page.getByRole('button',{name:'Автоматический раскрой',exact:true}).click()
    await page.getByRole('spinbutton',{name:'Part 0',exact:true}).fill('2')
    await page.getByLabel('Учитывать сохранённые размещения').uncheck()
    await page.getByRole('button',{name:'Рассчитать и сохранить',exact:true}).click()
    await page.getByRole('dialog').getByRole('button',{name:'Запустить с заменой'}).click()
    const cancel=page.getByRole('button',{name:'Отменить расчёт'})
    await expect(cancel).toBeEnabled()
    await cancel.click()
    await expect(cancel).toHaveCount(0,{timeout:10000})
    const history=await call('GET',d.base+'/nesting/history')
    expect(history.items).toHaveLength(1)
    expect(history.items[0]).toMatchObject({status:'cancelled',quality:null,placed_count:null})
    expect((await call('GET',d.base+'/placements')).items).toEqual(previous)
})

test('a late initial layout cannot overwrite a completed background result @background', async ({ page }) => {
    const { call } = await session(page, 'bgopen')
    const d = await dataset(call, 'Open during completion')
    const previous = await call('POST', d.base + '/placements', {
        project_pattern_id: d.patterns[0].id, x: 70, y: 70, rotation: 90,
    }, 201)
    const key = crypto.randomUUID()
    const activeURL = d.base + '/nesting/operations/active'
    await call('POST', d.base + '/nesting', {
        algorithm: 'baseline',
        patterns: [{ project_pattern_id: d.patterns[0].id, quantity: 2 }],
        allowed_rotations: [0], keep_existing: false,
    }, 202, { 'Idempotency-Key': key })
    const initialActive = page.waitForResponse((response) =>
        response.url().endsWith(activeURL) && response.request().method() === 'GET')
    const release = Promise.withResolvers()
    const captured = Promise.withResolvers()
    const followup = Promise.withResolvers()
    let reads = 0
    await page.route('**/placements', async (route) => {
        if (route.request().method() !== 'GET') return route.continue()
        const first = ++reads === 1
        const response = await route.fetch()
        if (first) {
            captured.resolve(await response.json())
            await release.promise
        }
        await route.fulfill({ response })
        if (!first) followup.resolve()
    })
    const saved = page.getByText('Сохранено · размещено 2 из 2', { exact: true })
    try {
        await page.goto(d.base + '/nesting')
        expect(await (await initialActive).json()).toMatchObject({ operation_key: key })
        expect((await captured.promise).items.map(({ id }) => id)).toEqual([previous.id])
        await expect.poll(async () => (await call('GET', d.base + '/nesting/operations/' + key)).status,
            { timeout: 12000 }).toBe('completed')
        // If terminal polling races the open, let it clear the active job
        // before delivering the older response. Otherwise unblock the open.
        const raced = await Promise.race([
            followup.promise.then(() => true),
            new Promise((resolve) => setTimeout(resolve, 2200, false)),
        ])
        if (raced) await expect(page.getByRole('button', { name: 'Отменить расчёт', exact: true })).toHaveCount(0)
    } finally {
        release.resolve()
    }

    await expect(saved).toBeVisible()
    const canvas = page.getByLabel('Рабочая поверхность раскроя')
    const current = (await call('GET', d.base + '/placements')).items
    expect(current).toHaveLength(2)
    await expect(canvas.getByRole('button', { name: /Размещение №/ })).toHaveCount(2)
    for (const { id } of current)
        await expect(canvas.getByRole('button', { name: `Размещение №${id}`, exact: true })).toBeVisible()
    await expect(canvas.getByRole('button', { name: `Размещение №${previous.id}`, exact: true })).toHaveCount(0)
    await expect(page.getByRole('button', { name: 'Отменить расчёт', exact: true })).toHaveCount(0)
})
