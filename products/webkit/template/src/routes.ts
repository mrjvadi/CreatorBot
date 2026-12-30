// The page registry: every pages/*/route.tsx registers itself (see webkit/src/routes.ts).
import { createRoutes, type PageRoute as KitPageRoute } from '@kit/routes'
import type { Perms } from './api'

export type PageRoute = KitPageRoute<keyof Perms>

const modules = import.meta.glob<PageRoute | PageRoute[]>('./pages/*/route.tsx', { eager: true, import: 'default' })
export const { routes, navRoutes, findRoute, navActive, allowed } = createRoutes<keyof Perms>(modules)
