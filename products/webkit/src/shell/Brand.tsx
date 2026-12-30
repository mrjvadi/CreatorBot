import type { ShellBrand } from './types'

export function Brand({ brand }: { brand: ShellBrand }) {
  return (
    <>
      <span className="brand-mark">
        <brand.icon aria-hidden />
      </span>
      <span className="sb-brand-text">
        <div className="sb-brand-name">{brand.name}</div>
        {brand.sub && <div className="sb-brand-sub">{brand.sub}</div>}
      </span>
    </>
  )
}
