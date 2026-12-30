// Fails when one key has different translations in the i18n dictionaries
// (i18n.tsx, i18n-customer.ts, i18n-withdrawals.ts, i18n-tg.ts, ...), or the
// same key twice in one dictionary. The merge order silently picked a winner
// before; now a second value for a key is a build error.
// Run: node scripts/check-i18n.mjs   (also runs as `prebuild`)
import { readdirSync, readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { join } from 'node:path'
import ts from 'typescript'

const dir = fileURLToPath(new URL('../src/', import.meta.url))
const files = readdirSync(dir).filter((f) => /^i18n.*\.(ts|tsx)$/.test(f))
const seen = new Map() // key -> [{ file, line, value }]
let bad = 0

const text = (n) => (ts.isStringLiteralLike(n) ? n.text : null)

for (const f of files) {
  const src = ts.createSourceFile(f, readFileSync(join(dir, f), 'utf8'), ts.ScriptTarget.Latest, true)
  const visit = (node) => {
    // A dictionary is a variable typed Record<string, string> with an object literal.
    if (ts.isVariableDeclaration(node) && node.type && /Record<\s*string\s*,\s*string\s*>/.test(node.type.getText(src)) && node.initializer && ts.isObjectLiteralExpression(node.initializer)) {
      const own = new Map()
      for (const p of node.initializer.properties) {
        if (!ts.isPropertyAssignment(p)) continue
        const key = ts.isIdentifier(p.name) ? p.name.text : text(p.name)
        const value = text(p.initializer)
        if (key === null || value === null) continue
        const line = src.getLineAndCharacterOfPosition(p.getStart()).line + 1
        if (own.has(key)) {
          console.error(`${f}:${line}: key ${JSON.stringify(key)} appears twice in the same dictionary (first at line ${own.get(key)})`)
          bad++
        }
        own.set(key, line)
        if (!seen.has(key)) seen.set(key, [])
        seen.get(key).push({ file: f, line, value })
      }
    }
    ts.forEachChild(node, visit)
  }
  visit(src)
}

for (const [key, list] of seen) {
  if (new Set(list.map((x) => x.value)).size > 1) {
    console.error(`key ${JSON.stringify(key)} has different translations:`)
    for (const x of list) console.error(`  ${x.file}:${x.line}  ${JSON.stringify(x.value)}`)
    bad++
  }
}
if (bad) {
  console.error(`i18n check failed: ${bad} problem(s)`)
  process.exit(1)
}
console.log(`i18n check ok: ${seen.size} keys in ${files.length} files`)
