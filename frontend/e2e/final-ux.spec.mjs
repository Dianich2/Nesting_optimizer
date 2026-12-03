import { expect, test } from '@playwright/test'
import { dataset, session } from './fixtures.mjs'

async function worldPointer(page, canvas, x, y) {
    const client = await canvas.evaluate((svg, point) => {
        const screen = new DOMPoint(...point).matrixTransform(svg.getScreenCTM())
        return { x: Math.round(screen.x), y: Math.round(screen.y) }
    }, [x, y])
    await page.mouse.move(client.x, client.y)
    return client
}

async function coordinatesAt(canvas, client) {
    return canvas.evaluate((svg, { x, y }) => {
        const point = new DOMPoint(x, y).matrixTransform(svg.getScreenCTM().inverse())
        const text = (value) => (Math.abs(value) < 0.005 ? 0 : value).toFixed(2).replace('.', ',')
        return `X: ${text(point.x)} · Y: ${text(point.y)}`
    }, client)
}

for (const theme of ['light', 'dark']) {
    test(`world coordinates, selection and pan in both editors (${theme})`, async ({ page }) => {
        await page.setViewportSize({ width: 1440, height: 1000 })
        const { call } = await session(page, 'canvasux')
        const d = await dataset(call, 'Canvas UX')
        const item = await call('POST', d.base + '/placements', {
            project_pattern_id: d.patterns[0].id, x: 45, y: 45, rotation: 30,
        }, 201)
        const themeToggle = page.getByRole('button', { name: theme === 'dark' ? 'Включить тёмную тему' : 'Включить светлую тему' })
        if (await themeToggle.count()) await themeToggle.click()
        await page.goto(d.base + '/nesting')
        const coordinates = page.getByLabel('Координаты курсора', { exact: true })
        const canvas = page.getByLabel('Рабочая поверхность раскроя', { exact: true })
        const shape = canvas.getByRole('button', { name: `Размещение №${item.id}` })
        await expect(shape).toBeVisible()
        let client = await worldPointer(page, canvas, -1.27, 21.35)
        await expect(coordinates).toHaveText(await coordinatesAt(canvas, client))
        await expect(coordinates).toHaveText(/X: -/)
        await shape.focus()
        await page.keyboard.press('Enter')
        const marks = canvas.locator('.nesting-selection-marks')
        await expect(marks).toBeVisible()
        await expect(marks).toHaveCSS('pointer-events', 'none')
        await expect(shape).toHaveCSS('outline-style', 'none')
        await expect(shape).toHaveCSS('stroke-dasharray', '4px, 2px')

        await worldPointer(page, canvas, 45, 45)
        await page.mouse.down()
        await worldPointer(page, canvas, 55, 55)
        await expect(marks).toHaveCount(0)
        await page.mouse.up()
        await expect(marks).toBeVisible()
        await page.getByRole('button', { name: 'Приблизить', exact: true }).click()
        client = await worldPointer(page, canvas, 35, 40)
        await expect(coordinates).toHaveText(await coordinatesAt(canvas, client))
        await page.getByRole('button', { name: 'Перемещение поля', exact: true }).click()
        await expect(shape).toHaveCSS('cursor', 'grab')
        client = await worldPointer(page, canvas, 40, 35)
        await page.mouse.down()
        await expect(shape).toHaveCSS('cursor', 'grabbing')
        await page.mouse.move(client.x + 26, client.y + 21)
        await page.mouse.up()
        await expect(shape).toHaveCSS('cursor', 'grab')
        await page.getByRole('button', { name: 'Перемещение поля', exact: true }).click()
        await worldPointer(page, canvas, 40, 40)
        await page.mouse.down({ button: 'middle' })
        await expect(shape).toHaveCSS('cursor', 'grabbing')
        await page.mouse.up({ button: 'middle' })
        await expect(shape).not.toHaveCSS('cursor', 'grabbing')
        await page.setViewportSize({ width: 1300, height: 860 })
        client = await worldPointer(page, canvas, 38, 17)
        await expect(coordinates).toHaveText(await coordinatesAt(canvas, client))
        await page.mouse.move(3, 3)
        await expect(coordinates).toHaveText('X: — · Y: —')

        await page.goto('/library')
        await page.locator('.library-panel').first().getByRole('button', {name: /Добавить/}).click()
        const dialog = page.getByRole('dialog')
        const editor = dialog.getByRole('img', { name: /Предпросмотр многоугольника/ })
        client = await worldPointer(page, editor, 84.9, 97.4)
        await expect(dialog.getByLabel('Координаты курсора')).toHaveText(await coordinatesAt(editor, client))
        const pan = dialog.getByRole('button', { name: 'Перемещение поля', exact: true })
        await pan.click()
        await worldPointer(page, editor, 500, 300)
        await page.mouse.down()
        await expect(editor).toHaveCSS('cursor', 'grabbing')
        await page.mouse.up()
        await expect(editor).toHaveCSS('cursor', 'grab')
    })
}

test('server search, paging and library preview keep the selected picker open', async ({page}) => {
    const { call } = await session(page, 'listux')
    const project = await call('POST', '/projects', { name: 'Проект UX' }, 201)
    const sheet = {
        exterior: { points: [{x:-50,y:-40},{x:50,y:-40},{x:50,y:40},{x:-50,y:40}] },
        holes: [{ points: [{x:-12,y:-10},{x:12,y:-10},{x:12,y:10},{x:-12,y:10}] }],
    }
    const items = []
    for (let i=0; i<21; i++) items.push(await call('POST', '/surfaces', {name:'Лист '+(i%2),geometry:sheet}, 201))

    await page.goto('/projects')
    await page.getByLabel('Поиск проектов').fill('#'+project.id)
    await expect(page.locator('.project-card')).toHaveCount(1)
    await page.getByLabel('Сортировка').selectOption('name')
    await expect(page.locator('.project-card')).toHaveCount(1)
    await page.goto('/library')
    const panel = page.getByRole('heading', {name:'Поверхности',exact:true}).locator('..').locator('..')
    await expect(panel.locator('.library-item')).toHaveCount(20)
    const pager = panel.getByRole('navigation', {name:'Страницы: Поверхности'})
    await pager.getByLabel('На странице').selectOption('10')
    await expect(panel.locator('.library-item')).toHaveCount(10)
    await pager.getByRole('button',{name:'Далее'}).click()
    await pager.getByRole('button',{name:'Далее'}).click()
    await expect(panel.locator('.library-item')).toHaveCount(1)
    await panel.getByLabel('Поиск: Поверхности').fill('#'+items[0].id)
    const row = panel.locator('.library-item')
    await expect(row).toHaveCount(1)
    const preview = row.getByRole('button',{name:/Предпросмотр поверхности/})
    await preview.click()
    const dialog = page.getByRole('dialog',{name:items[0].name})
    await expect(dialog.getByText('Отверстий',{exact:true})).toBeVisible()
    await expect(dialog.getByRole('img').locator('path')).toHaveAttribute('fill-rule','evenodd')
    await page.keyboard.press('Escape')
    await expect(preview).toBeFocused()

    await page.goto(`/projects/${project.id}/editor`)
    await page.locator('.project-resource-panel').first().getByRole('button',{name:'Добавить из библиотеки'}).click()
    const picker = page.getByRole('dialog',{name:'Поверхности библиотеки'})
    await picker.getByLabel('Поиск в библиотеке').fill('#'+items[0].id)
    await expect(picker.getByRole('listitem')).toHaveCount(1)
    await picker.getByLabel('Масштаб геометрии').fill('2')
    await picker.getByRole('button',{name:/Предпросмотр поверхности/}).click()
    await page.keyboard.press('Escape')
    await expect(picker).toBeVisible()
    await expect(picker.getByLabel('Масштаб геометрии')).toHaveValue('2')
    await picker.getByRole('button',{name:'Добавить',exact:true}).click()
    await expect(picker.getByRole('status')).toContainText('Добавлен экземпляр')
})

test('bulk clear cancellation, atomic Undo and Redo with new IDs', async ({page}) => {
    const { call } = await session(page,'clearux')
    const d = await dataset(call,'Clear UX')
    for (const x of [20,40]) {
        await call('POST', d.base+'/placements', {project_pattern_id:d.patterns[0].id,x,y:20,rotation:0}, 201)
    }
    const before = (await call('GET',d.base+'/placements')).items
    await page.goto(d.base+'/nesting')
    const clear = page.getByRole('button',{name:'Очистить раскладку',exact:true})
    await clear.click()
    await page.getByRole('dialog').getByRole('button',{name:'Отмена',exact:true}).click()
    expect((await call('GET',d.base+'/placements')).items).toEqual(before)
    await clear.click()
    await page.getByRole('dialog').getByRole('button',{name:'Очистить',exact:true}).click()
    await expect(clear).toBeDisabled()
    expect((await call('GET',d.base+'/placements')).items).toHaveLength(0)
    await page.locator('.nesting-page summary').filter({hasText:'Ещё'}).click()
    await page.getByRole('button',{name:'Отменить действие',exact:true}).click()
    await expect(clear).toBeEnabled()
    const restored = (await call('GET',d.base+'/placements')).items
    expect(restored.map(p=>p.x).sort()).toEqual([20,40])
    expect(restored.every(p=>!before.some(previous=>previous.id===p.id))).toBe(true)
    await page.getByRole('button',{name:'Повторить действие',exact:true}).click()
    await expect(clear).toBeDisabled()
    await page.reload()
    await expect(clear).toBeDisabled()
    expect((await call('GET',d.base+'/nesting/history')).items).toHaveLength(0)
})

test('a canvas selection reveals its hidden placement and quantity drafts survive pages', async ({page}) => {
    const { call }=await session(page,'grouppage')
    const rect=(width,height)=>({exterior:{points:[{x:0,y:0},{x:width,y:0},{x:width,y:height},{x:0,y:height}]},holes:[]})
    const d=await dataset(call,'Groups and quantities',Array.from({length:11},()=>rect(10,10)),rect(300,100))
    for(let i=0;i<15;i++) await call('POST',d.base+'/placements',{
        project_pattern_id:d.patterns[0].id,x:12+15*i,y:40,rotation:0,
    },201)
    await page.goto(d.base+'/nesting')
    const canvas=page.getByLabel('Рабочая поверхность раскроя')
    await expect(canvas.getByRole('button',{name:/Размещение №/})).toHaveCount(15)
    const ordered=(await call('GET',d.base+'/placements')).items
    const selected=ordered[12].id
    const listButton=page.getByRole('button',{name:`№${selected} · лекало №${d.patterns[0].id}`,exact:true})
    expect(await listButton.count()).toBe(0)
    await canvas.getByRole('button',{name:`Размещение №${selected}`,exact:true}).click()
    await expect(listButton).toHaveAttribute('aria-pressed','true')
    await page.getByLabel('Поиск размещений').fill('#'+ordered[0].id)
    const reveal=page.getByRole('button',{name:'Показать выбранное',exact:true})
    await reveal.click()
    await expect(listButton).toHaveAttribute('aria-pressed','true')
    await expect(canvas.getByRole('button',{name:/Размещение №/})).toHaveCount(15)

    await page.getByRole('button',{name:'Автоматический раскрой',exact:true}).click()
    const first=page.getByRole('spinbutton',{name:'Part 10',exact:true})
    await first.fill('2')
    const pager=page.getByRole('navigation',{name:'Страницы лекал автораскроя'})
    await pager.getByRole('button',{name:'Далее'}).click()
    await page.getByRole('spinbutton',{name:'Part 0',exact:true}).fill('0.5')
    await pager.getByRole('button',{name:'Назад'}).click()
    await expect(first).toHaveValue('2')
    await page.getByRole('button',{name:'Рассчитать и сохранить',exact:true}).click()
    await expect(page.getByRole('alert')).toBeVisible()
    expect((await call('GET',d.base+'/nesting/history')).items).toHaveLength(0)
    await pager.getByRole('button',{name:'Далее'}).click()
    await expect(page.getByRole('spinbutton',{name:'Part 0',exact:true})).toHaveValue('0.5')
    await page.getByRole('spinbutton',{name:'Part 0',exact:true}).fill('1')
    await page.getByLabel('Только выбранные').check()
    await expect(page.getByRole('spinbutton',{name:'Part 10',exact:true})).toHaveValue('2')
    await expect(page.getByText('Лекал: 2 · Деталей: 3')).toBeVisible()
})

test('comparison keeps selected history rows across pages',async({page})=>{
    const {call}=await session(page,'qualityui')
    const d=await dataset(call,'Quality comparison')
    const input={algorithm:'baseline',patterns:[{project_pattern_id:d.patterns[0].id,quantity:1}],
        allowed_rotations:[0],keep_existing:false}
    for(let i=0;i<11;i++) await call('POST',d.base+'/nesting',input)
    await page.goto(d.base+'/nesting')
    await page.getByRole('button',{name:'История',exact:true}).click()
    const history=page.getByRole('region',{name:'История запусков'})
    await history.getByRole('checkbox',{name:/Сравнить запуск/}).first().check()
    await history.getByRole('button',{name:'Вперёд'}).click()
    await expect(history.getByRole('checkbox',{name:/Сравнить запуск/})).toHaveCount(1)
    await history.getByRole('checkbox',{name:/Сравнить запуск/}).check()
    const comparison=page.getByRole('region',{name:'Сравнение запусков'})
    await expect(comparison.locator('tbody tr')).toHaveCount(2)
    await expect(comparison.getByText(/Лучший результат по Fitness/)).toHaveCount(2)
})

test('large collections render only the current page up to 1000 projects',async({page},info)=>{
    const {call}=await session(page,'uxtable')
    const user=await call('GET','/users/me')
    const measurements=[]
    for(const count of [20,100,500,1000]) {
        const seed=await page.request.get(`${process.env.NESTING_E2E_STATS}?seed_project_count=${count}&owner_id=${user.id}`)
        expect(seed.status()).toBe(200)
        const start=performance.now()
        await page.goto('/projects')
        await page.getByLabel('Поиск проектов').fill('UX bulk')
        await expect(page.getByText('Всего проектов: '+count,{exact:true})).toBeVisible()
        const cards=page.locator('.project-card')
        await expect(cards).toHaveCount(20)
        const pager=page.getByRole('navigation',{name:'Страницы проектов'})
        expect(await pager.getByRole('button',{name:'Далее'}).isEnabled()).toBe(count>20)
        measurements.push({count,visibleCards:await cards.count(),readyMilliseconds:Math.round(performance.now()-start)})
    }
    await info.attach('large-collections.json',{body:JSON.stringify(measurements),contentType:'application/json'})
    console.log('UX_LIST '+JSON.stringify(measurements))
})
