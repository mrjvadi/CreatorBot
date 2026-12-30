// Tests src/aiUnits.ts: what an operator types must be what is saved, exactly.
// Run: node scripts/check-ai-units.mjs   (also runs as `prebuild`)
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import ts from 'typescript'

const source = readFileSync(new URL('../src/aiUnits.ts', import.meta.url), 'utf8')
const js = ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 } }).outputText
const u = await import('data:text/javascript;base64,' + Buffer.from(js).toString('base64'))

const parsed = [
  ['1', 9, 1_000_000_000],
  ['0.1', 9, 100_000_000],
  ['2.675', 9, 2_675_000_000],
  ['0.000000001', 9, 1],
  ['.5', 9, 500_000_000],
  ['۱٫۲۵', 9, 1_250_000_000],
  ['10,000', 9, 10_000_000_000_000],
  ['1.10', 1, 11],
  ['', 9, null],
  ['.', 9, null],
  ['-1', 9, null],
  ['1e3', 9, null],
  ['0.0000000001', 9, null],
  ['99999999999999999', 9, null],
]
for (const [input, digits, want] of parsed) assert.equal(u.parseScaled(input, digits), want, `parseScaled(${input}, ${digits})`)

for (const v of [0, 1, 99, 1_000_000_000, 2_675_000_000, 10_000_000_000_000]) assert.equal(u.parseScaled(u.formatScaled(v, 9), 9), v, `round trip ${v}`)

assert.equal(u.percentToBp('0'), 10_000)
assert.equal(u.percentToBp('30'), 13_000)
assert.equal(u.percentToBp('12.34'), 11_234)
assert.equal(u.percentToBp('۲۵'), 12_500)
assert.equal(u.percentToBp('1.234'), null)
assert.equal(u.bpToPercent(13_000), '30')
assert.equal(u.bpToPercent(11_234), '12.34')

assert.equal(u.rateState(0, 100, 3600, 200), 'missing')
assert.equal(u.rateState(5, 0, 3600, 200), 'missing')
assert.equal(u.rateState(5, 1000, 3600, 1000), 'fresh')
assert.equal(u.rateState(5, 1000, 3600, 1000 + 2699), 'fresh')
assert.equal(u.rateState(5, 1000, 3600, 1000 + 2700), 'soon')
assert.equal(u.rateState(5, 1000, 3600, 1000 + 3600), 'stale')

console.log('ai units ok')
