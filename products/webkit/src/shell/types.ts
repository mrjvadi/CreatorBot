import type { ReactNode } from 'react'
import type { LucideIcon } from 'lucide-react'

export type ShellItem = { path: string; label: string; icon: LucideIcon; phone: boolean; group?: string; active: boolean; badge?: number }
export type ShellGroup = { id: string; label: string; icon: LucideIcon }
export type ShellAlert = { id: string; tone: 'danger' | 'warn' | 'info'; text: string; sub?: string; to?: string; icon?: LucideIcon }
export type PaletteRecord = { id: string; group: string; label: string; sub?: string; icon: LucideIcon; to: string }
export type PaletteAction = { id: string; label: string; icon: LucideIcon; to?: string; run?: () => void }

export type ShellBrand = { name: string; icon: LucideIcon; sub?: string }
export type ShellAccount = { id: number | string; owner: boolean }

export type ShellProps = {
  brand: ShellBrand
  /** Prefix for the localStorage keys (collapsed rail, recent pages). */
  storageKey: string
  items: ShellItem[]
  groups: ShellGroup[]
  account?: ShellAccount
  alerts: ShellAlert[]
  loadRecords?: () => Promise<PaletteRecord[]>
  actions?: PaletteAction[]
  children: ReactNode
}
