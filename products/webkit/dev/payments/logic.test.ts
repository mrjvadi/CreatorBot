// node --experimental-strip-types --test logic.test.ts
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { candidates } from '../../src/payments/candidates.ts'
import { moved } from '../../src/payments/move.ts'
import { queries } from '../../src/payments/query.ts'

const pay = (code: string, price: number, asked: number, currency = 'IRT') => ({ code, price, asked, currency }) as Parameters<typeof candidates>[1][number]

test('a deposit is offered only payments it covers, the exact sum first', () => {
  const list = [pay('A', 100_000, 100_100), pay('B', 100_000, 100_047), pay('C', 200_000, 200_000), pay('D', 1, 1, 'TON')]
  assert.deepEqual(candidates(1_000_470, list).map((p) => p.code), ['B', 'A'])
})

test('«needs you» reads held payments before receipts, and a search looks everywhere', () => {
  assert.deepEqual(queries('attention', { by: 'code', text: '' }), [{ tab: 'held' }, { tab: 'review' }])
  assert.deepEqual(queries('paid', { by: 'code', text: ' K7MQ4D ' }), [{ code: 'K7MQ4D' }])
  assert.deepEqual(queries('paid', { by: 'user', text: '5120000090' }), [{ user_id: '5120000090' }])
  assert.deepEqual(queries('all', { by: 'code', text: '' }), [{ tab: '' }])
})

test('moving a row stays inside the list', () => {
  const list = ['a', 'b', 'c']
  assert.deepEqual(moved(list, 0, 2), ['b', 'c', 'a'])
  assert.equal(moved(list, 0, -1), list)
  assert.equal(moved(list, 2, 3), list)
})
