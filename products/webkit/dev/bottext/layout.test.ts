// node --experimental-strip-types --test layout.test.ts
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { append, arrowStep, canStep, dropsBefore, move, step, take, type Layout } from '../../src/bottext/keyboard/layout.ts'

const l: Layout = { rows: [['a'], ['b', 'c'], ['@data'], ['back']], off: [] }

test('a drag moves within a row, to another and to a new one', () => {
  assert.deepEqual(move(l, 'c', { row: 1, index: 0 }, 8).rows, [['a'], ['c', 'b'], ['@data'], ['back']])
  assert.deepEqual(move(l, 'b', { row: 1, index: 2 }, 8).rows, [['a'], ['c', 'b'], ['@data'], ['back']])
  assert.deepEqual(move(l, 'a', { row: 1, index: 2 }, 8).rows, [['b', 'c', 'a'], ['@data'], ['back']])
  assert.deepEqual(move(l, 'b', { gap: 0 }, 8).rows, [['b'], ['a'], ['c'], ['@data'], ['back']])
  assert.equal(move(l, 'a', { row: 1, index: 0 }, 2), l, 'a full row takes nothing')
})

test('nothing shares a row with the data block', () => {
  assert.deepEqual(move(l, 'a', { row: 2, index: 1 }, 8).rows, [['b', 'c'], ['@data'], ['a'], ['back']])
  assert.deepEqual(step(l, '@data', 'up', 8).rows, [['a'], ['@data'], ['b', 'c'], ['back']])
})

test('steps without dragging', () => {
  assert.deepEqual(step(l, 'c', 'before', 8).rows[1], ['c', 'b'])
  assert.deepEqual(step(l, 'b', 'after', 8).rows[1], ['c', 'b'])
  assert.deepEqual(step(l, 'c', 'up', 8).rows, [['a'], ['c'], ['b'], ['@data'], ['back']])
  assert.deepEqual(step(l, 'a', 'down', 8).rows, [['b', 'c', 'a'], ['@data'], ['back']])
  assert.equal(canStep(l, 'a', 'up', 8), false)
  assert.equal(canStep(l, 'b', 'before', 8), false)
})

test('removing and adding', () => {
  assert.deepEqual(take(l, 'a'), { rows: [['b', 'c'], ['@data'], ['back']], off: ['a'] })
  assert.deepEqual(take(move(l, '~x', { gap: 0 }, 8), '~x'), l)
  assert.deepEqual(move(take(l, 'a'), 'a', { gap: 0 }, 8), l, 'brought back, no longer off')
  assert.deepEqual(append(l, '~x', (id) => id === 'back').rows, [['a'], ['b', 'c'], ['@data'], ['~x'], ['back']])
})

test('arrows and drops follow the direction the keyboard is drawn in', () => {
  assert.equal(arrowStep('ArrowLeft', false), 'before')
  assert.equal(arrowStep('ArrowLeft', true), 'after')
  assert.equal(arrowStep('ArrowRight', true), 'before')
  assert.equal(arrowStep('ArrowUp', true), 'up')
  assert.equal(arrowStep('a', true), undefined)
  assert.equal(dropsBefore(10, 0, 100, false), true)
  assert.equal(dropsBefore(10, 0, 100, true), false)
})
