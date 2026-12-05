import test from 'node:test'
import assert from 'node:assert/strict'
import {
    clampHistoryWidth,
    historyWidthRange,
    parseHistoryWidth,
} from '../src/features/nesting/useHistoryPanel.ts'

test('history gets a 48% default and reserves space for the canvas and separator', () => {
    assert.deepEqual(historyWidthRange(1440, 273.6), { min: 316, max: 900, initial: 691 })
    assert.deepEqual(historyWidthRange(1440, 0), { min: 316, max: 1174, initial: 691 })
    assert.equal(clampHistoryWidth(null, historyWidthRange(1920, 275)), 922)
})

test('history enters compact mode when the workspace cannot fit both columns', () => {
    assert.equal(historyWidthRange(700, 0), null)
    assert.equal(historyWidthRange(768, 190), null)
    assert.deepEqual(historyWidthRange(772, 190), { min: 316, max: 316, initial: 371 })
    assert.deepEqual(historyWidthRange(768, 0), { min: 316, max: 502, initial: 369 })
    for (const invalid of [-1, NaN, Infinity]) {
        assert.equal(historyWidthRange(invalid, 0), null)
        assert.equal(historyWidthRange(1440, invalid), null)
    }
})

test('clamping preserves the preferred width for the next desktop viewport', () => {
    const preferred = parseHistoryWidth('1100')
    assert.equal(clampHistoryWidth(preferred, historyWidthRange(1024, 195)), 563)
    assert.equal(clampHistoryWidth(preferred, historyWidthRange(1440, 0)), 1100)
    assert.equal(clampHistoryWidth(-100, historyWidthRange(1440, 0)), 316)
    assert.equal(clampHistoryWidth(NaN, historyWidthRange(1440, 0)), 691)
})

test('invalid saved widths use the default', () => {
    for (const invalid of [null, '', 'bad', 'NaN', 'Infinity', '-1', '315', '400.5', '400px', '9007199254740992']) {
        assert.equal(parseHistoryWidth(invalid), null)
    }
    assert.equal(parseHistoryWidth('316'), 316)
    assert.equal(parseHistoryWidth('893'), 893)
})
