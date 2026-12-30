// Lane P3 (operator pages redesign): Persian strings. Split in parts so parallel
// workers never edit the same lines; this file is the single entry merged in i18n.tsx.
import { faP3a } from './i18n-p3a'
import { faP3b } from './i18n-p3b'
import { faP3c } from './i18n-p3c'
import { faP3d } from './i18n-p3d'
import { faP3e } from './i18n-p3e'
import { faP4 } from './i18n-p4'
export const faP3: Record<string, string> = { ...faP3a, ...faP3b, ...faP3c, ...faP3d, ...faP3e, ...faP4 }
