import { test } from 'node:test'
import assert from 'node:assert/strict'
import { layoutMetrics } from '../src/features/nesting/geometry.ts'

function rect(x,y,width,height) {
    return { exterior:{points:[{x,y},{x:x+width,y},{x:x+width,y:y+height},{x,y:y+height}]}, holes:[] }
}
function placements(origins) {
    return origins.map(([x,y])=>({project_pattern_id:1,geometry:rect(x,y,40,30)}))
}

test('surface-origin extent distinguishes layouts with the same utilization',()=>{
    const sheet=rect(0,0,200,120)
    const compact=layoutMetrics(sheet,placements([[0,0],[40,0],[0,30],[40,30]]))
    const spread=layoutMetrics(sheet,placements([[0,0],[150,0],[0,80],[150,80]]))
    assert.equal(compact.utilization,0.2)
    assert.equal(spread.utilization,0.2)
    assert.equal(compact.used_area,4800)
    assert.equal(spread.used_area,20900)
    assert.equal(compact.packing_density,1)
    assert.equal(spread.packing_density,4800/20900)
})

test('negative origins, holes and empty layouts use distinct zero and null values',()=>{
    const sheet=rect(-20,-30,100,100)
    sheet.holes.push(rect(25,25,10,10).exterior)
    const placed=layoutMetrics(sheet,placements([[-20,-30]]))
    assert.equal(placed.surfaceArea,9900)
    assert.equal(placed.used_width,40)
    assert.equal(placed.used_height,30)
    assert.equal(placed.packing_density,1)
    const empty=layoutMetrics(sheet,[])
    assert.equal(empty.used_area,0)
    assert.equal(empty.used_height,0)
    assert.equal(empty.packing_density,null)
})
