// The facts of a language, from the same files the panels read.

type Meta = { code: string; dir: string; locale: string; calendar: string }

const files = import.meta.glob<Meta>('../i18n/lang/*.json', { eager: true, import: 'default' })
const metas = Object.values(files)

export function langMeta(code: string): Meta {
  return metas.find((m) => m.code === code) ?? metas.find((m) => m.code === 'fa')!
}
