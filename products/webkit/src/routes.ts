// The page registry. A page directory under pages/ that has a route.tsx
// registers itself; the app's routes.ts hands the glob result to createRoutes
// and App.tsx reads the result.
//
//   // pages/folders/route.tsx
//   import { FolderTree } from 'lucide-react'
//   import type { PageRoute } from '../../routes'
//   import { FoldersPage } from './Folders'
//   const route: PageRoute = {
//     path: '/folders',
//     perm: 'codes',
//     nav: { label: 'Folders', icon: FolderTree, order: 25, phone: false, hint: 'Organise codes' },
//     element: () => <FoldersPage />,
//   }
//   export default route
//
// A route with parameters uses `match` (a RegExp on the hash path); the
// capture groups are passed to `element`. An exact `path` always wins over a
// `match`, so '/codes/new' is not taken for the code called "new".
// (route.tsx, because the element is JSX.)

import type { ReactNode } from 'react'
import type { LucideIcon } from 'lucide-react'

export type PageNav<G extends string = never> = {
  /** Dictionary key. */
  label: string
  icon: LucideIcon
  /** Sidebar order, ascending. The built-in pages use multiples of 10. */
  order: number
  /** In the phone tab bar; false puts it under "More". */
  phone: boolean
  /** Navigation group; none puts the entry at the top, ungrouped. */
  group?: G
  /** One line for the "More" page (dictionary key). */
  hint?: string
  /** True when the current hash path belongs to this item (default: exact, or a sub-path). */
  active?: (route: string) => boolean
}

/** P is the product's permission names, G its navigation group ids. */
export type PageRoute<P extends string = string, G extends string = never> = {
  /** Exact hash path, e.g. '/codes'. Omit when `match` is used. */
  path?: string
  /** Hash path pattern with capture groups, e.g. /^\/codes\/([^/]+)$/. */
  match?: RegExp
  /** Permission the admin needs; without it the dashboard shows instead. */
  perm?: P
  /** Alternative to `perm`: any one of these is enough. */
  anyPerm?: P[]
  /** Present => a navigation entry. Its target is `path`. */
  nav?: PageNav<G>
  element: (params: string[]) => ReactNode
}

export type NavRoute<P extends string, G extends string> = PageRoute<P, G> & { path: string; nav: PageNav<G> }
type Perms<P extends string> = Partial<Record<P, boolean>>

export type Routes<P extends string, G extends string> = {
  routes: PageRoute<P, G>[]
  /** The navigation entries, in order. */
  navRoutes: NavRoute<P, G>[]
  /** The route for a hash path and the capture groups it matched. */
  findRoute: (path: string) => { route: PageRoute<P, G>; params: string[] } | null
  navActive: (r: { path: string; nav: PageNav<G> }, route: string) => boolean
  /** Whether an admin with these permissions may open the route. */
  allowed: (r: { perm?: P; anyPerm?: P[] }, perms: Perms<P> | undefined) => boolean
}

/** Builds the registry from `import.meta.glob('./pages/*\/route.tsx', { eager: true, import: 'default' })`. */
export function createRoutes<P extends string, G extends string = never>(modules: Record<string, PageRoute<P, G> | PageRoute<P, G>[]>): Routes<P, G> {
  const all: PageRoute<P, G>[] = Object.entries(modules)
    .sort(([a], [b]) => a.localeCompare(b))
    .flatMap(([file, m]) => {
      const list = Array.isArray(m) ? m : [m]
      for (const r of list) {
        if (!r.path && !r.match) throw new Error(`${file}: a route needs a path or a match`)
        if (r.nav && !r.path) throw new Error(`${file}: a navigation entry needs an exact path`)
      }
      return list
    })
  const navRoutes = all.filter((r): r is NavRoute<P, G> => !!r.nav && !!r.path).sort((a, b) => a.nav.order - b.nav.order)
  const findRoute: Routes<P, G>['findRoute'] = (path) => {
    const exact = all.find((r) => r.path === path)
    if (exact) return { route: exact, params: [] }
    for (const r of all) {
      const m = r.match?.exec(path)
      if (m) return { route: r, params: m.slice(1).map(decodeURIComponent) }
    }
    return null
  }
  const navActive: Routes<P, G>['navActive'] = (r, route) => {
    if (r.nav.active) return r.nav.active(route)
    return route === r.path || (r.path !== '/' && route.startsWith(r.path + '/'))
  }
  const allowed: Routes<P, G>['allowed'] = (r, perms) => {
    if (r.perm && !perms?.[r.perm]) return false
    if (r.anyPerm && !r.anyPerm.some((p) => perms?.[p])) return false
    return true
  }
  return { routes: all, navRoutes, findRoute, navActive, allowed }
}
