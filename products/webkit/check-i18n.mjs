// Fails when two i18n dictionaries define the same key with different values
// (the last merge would win silently). It reads the kit's dictionaries and the
// app's own src/i18n/. Each app's check-i18n.mjs calls checkI18n(import.meta.url); the
// build runs it, and so does the Go test internal/web TestI18nNoConflictingKeys.
import { existsSync, readdirSync, readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { dirname } from 'node:path'
import { fileURLToPath } from 'node:url'

/** `appUrl` is the import.meta.url of the app's check-i18n.mjs, which sits in the app's folder. */
export function checkI18n(appUrl) {
  const appDir = dirname(fileURLToPath(appUrl))
  // typescript comes from the app's node_modules, not from the kit's folder.
  const require = createRequire(appDir + '/')
  const ts = require('typescript')
  const kitDir = fileURLToPath(new URL('./src/i18n/', import.meta.url))
  const roots = [kitDir, appDir + '/src/i18n/']
  // Persian's dictionaries sit in the root; another language's in its folder.
  const languages = new Set(roots.flatMap((r) => readdirSync(r, { withFileTypes: true }).filter((e) => e.isDirectory() && e.name !== 'lang').map((e) => e.name)))
  let total = 0
  const problems = []
  for (const code of ['', ...languages]) {
    const dirs = roots.map((r) => (code ? r + code + '/' : r)).filter((d) => existsSync(d))
    total += checkDictionaries(dirs, ts, require, problems)
  }
  if (problems.length) {
    console.error('i18n: duplicate keys with different values:\n' + problems.join('\n'))
    process.exit(1)
  }
  console.log(`i18n: ${total} keys, no conflicts`)
}

function checkDictionaries(dirs, ts, require, problems) {
  const kitDir = fileURLToPath(new URL('./src/i18n/', import.meta.url))
  const seen = new Map()
  for (const dir of dirs) {
    for (const f of readdirSync(dir).filter((n) => n.endsWith('.ts')).sort()) {
      const label = (dir.startsWith(kitDir) ? 'webkit/' : '') + f
      const src = readFileSync(dir + f, 'utf8')
      const js = ts.transpileModule(src, { compilerOptions: { module: ts.ModuleKind.CommonJS } }).outputText
      const m = { exports: {} }
      new Function('module', 'exports', 'require', js)(m, m.exports, require)
      const dict = m.exports.default
      // Duplicate keys inside one literal are collapsed by JS; detect them in the AST.
      const sf = ts.createSourceFile(f, src, ts.ScriptTarget.Latest, true)
      const visit = (n) => {
        if (ts.isObjectLiteralExpression(n)) {
          const own = new Map()
          for (const p of n.properties) {
            if (!ts.isPropertyAssignment(p)) continue
            const k = ts.isIdentifier(p.name) ? p.name.text : ts.isStringLiteralLike(p.name) ? p.name.text : null
            const v = ts.isStringLiteralLike(p.initializer) ? p.initializer.text : null
            if (k === null || v === null) continue
            if (own.has(k) && own.get(k) !== v) problems.push(`${label}: "${k}" twice in one file with different values`)
            own.set(k, v)
          }
        }
        ts.forEachChild(n, visit)
      }
      visit(sf)
      for (const [k, v] of Object.entries(dict)) {
        if (seen.has(k) && seen.get(k).v !== v) problems.push(`"${k}": ${seen.get(k).f} = «${seen.get(k).v}» vs ${label} = «${v}»`)
        else seen.set(k, { f: label, v })
      }
    }
  }
  return seen.size
}
