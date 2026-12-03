import test from 'node:test'
import assert from 'node:assert/strict'
import { compareRunFitness, historyStatuses, historyNumber, historyDate, historyElapsed, historyFailure, historyQueue, pollHistory } from '../src/features/nesting/history.ts'

const page = status => ({ items: [{ status }], has_next: false })
const flush = async () => { for (let i=0;i<12;i++) await Promise.resolve() }

test('history fitness uses the backend metric order and inclusive relative tolerance', () => {
    const zero = { unplacedCount: 0, placedArea: 0, usedArea: 0, usedHeight: 0 }
    for (const [metric, direction] of [['placedArea', -1], ['usedArea', 1], ['usedHeight', 1]]) {
        for (const equal of [0, 0.999e-9, 1e-9]) {
            assert.equal(compareRunFitness({ ...zero, [metric]: equal }, zero), 0)
        }
        const justOutside = { ...zero, [metric]: 1.001e-9 }
        assert.equal(Math.sign(compareRunFitness(justOutside, zero)), direction)
        assert.equal(Math.sign(compareRunFitness(zero, justOutside)), -direction)
        const large = { ...zero, [metric]: 1e6 }
        assert.equal(compareRunFitness({ ...large, [metric]: 1e6 + 0.0009 }, large), 0)
        assert.equal(Math.sign(compareRunFitness({ ...large, [metric]: 1e6 + 0.0011 }, large)), direction)
    }
    assert.ok(compareRunFitness({ ...zero, unplacedCount: 1, placedArea: 1e6 }, zero) > 0)
    assert.ok(compareRunFitness({ ...zero, placedArea: 2e-9, usedArea: 5 }, zero) < 0)
    assert.ok(compareRunFitness({ ...zero, placedArea: 1e-9, usedArea: 2e-9, usedHeight: 0 },
        { ...zero, usedHeight: 5 }) > 0)
    assert.ok(compareRunFitness({ ...zero, usedArea: 1e-9, usedHeight: 2e-9 }, zero) > 0)
})

function clock() {
    const tasks = new Map(); let id=0
    return { tasks, set(fn,ms) { tasks.set(++id,{fn,ms});return id }, clear(key) { tasks.delete(key) }, tick() { const [id,t] = tasks.entries().next().value;tasks.delete(id);t.fn() } }
}
test('all six statuses, NULL, zero, historical/invalid dates, duration and safe errors', () => {
    assert.deepEqual(Object.values(historyStatuses), ['В очереди','Выполняется','Успешно','Отменено','Таймаут','Ошибка'])
    for (const n of [null,undefined,NaN,Infinity]) assert.equal(historyNumber(n,100,'%'),'—')
    assert.equal(historyNumber(0,100,'%'),'0%'); assert.equal(historyNumber(0),'0')
    for (const date of [null,undefined,'invalid']) assert.equal(historyDate(date),'—')
    assert.equal(historyElapsed({started_at:null,finished_at:null}),'—')
    assert.equal(historyElapsed({started_at:'2026-11-30T10:00:00Z',finished_at:'2026-11-30T10:00:02Z'}),'2 с')
    assert.equal(historyElapsed({started_at:'bad',finished_at:'bad'}),'—')
    for (const [status,code,word] of [['cancelled','nesting_cancelled','отменён'],['timeout','nesting_timeout','прежней версии'],['failed','nesting_overloaded','заняты']]) assert.match(historyFailure({status,error_code:code}),new RegExp(word))
    assert.equal(historyFailure({status:'completed'}),'')
    assert(!historyFailure({status:'failed',error_code:'SELECT secret'}).includes('SELECT'))
})
test('running polling stops at terminal and releases timers on unmount', async () => {
    const c=clock(),seen=[];let calls=0
    const stop=pollHistory(async()=>page(++calls===1?'queued':'completed'),x=>seen.push(x),()=>assert.fail(),historyQueue(),c.set,c.clear)
    await flush();assert.equal(calls,1);assert.equal(c.tasks.size,1);assert.equal([...c.tasks.values()][0].ms,2000)
    c.tick();await flush();assert.equal(calls,2);assert.equal(c.tasks.size,0);assert.equal(seen.length,2);stop()
    const end=pollHistory(async()=>page('running'),()=>{},()=>{},historyQueue(),c.set,c.clear)
    await flush();end();assert.equal(c.tasks.size,0)
})
test('scope/page/revision changes serialize requests and discard stale responses', async () => {
    const c=clock(),queue=historyQueue(),seen=[];let resolve,active=0,max=0
    const old=pollHistory(async()=>{active++;max=Math.max(max,active);await new Promise(r=>resolve=r);active--;return page('running')},()=>seen.push('old'),()=>{},queue,c.set,c.clear)
    await flush();old()
    const next=pollHistory(async()=>{active++;max=Math.max(max,active);active--;return page('completed')},()=>seen.push('page2-other-surface'),()=>{},queue,c.set,c.clear)
    await flush();assert.equal(max,1);assert.equal(seen.length,0);resolve();await flush()
    assert.deepEqual(seen,['page2-other-surface']);assert.equal(max,1);assert.equal(c.tasks.size,0);next()
})
test('temporary failure preserves last data and retries with a bounded delay', async () => {
    const c=clock(),seen=[],errors=[];let calls=0
    const stop=pollHistory(async()=>{calls++;if(calls>1&&calls<4)throw Error('offline');return page(calls===1?'running':'timeout')},x=>seen.push(x),e=>errors.push(e),historyQueue(),c.set,c.clear)
    await flush();c.tick();await flush();assert.equal(seen.length,1);assert.equal(errors.length,1)
    c.tick();await flush();assert.equal([...c.tasks.values()][0].ms,4000)
    c.tick();await flush();assert.equal(seen.at(-1).items[0].status,'timeout');assert.equal(c.tasks.size,0);stop()
})
