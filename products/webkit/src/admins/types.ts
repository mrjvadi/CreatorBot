/** One admin as kit/admins (Go) answers: the permission flags are the product's own. */
export type AdminRecord<P> = { telegram_id: number; owner: boolean; perms: P }

/** The signed-in admin. */
export type AdminMe<P> = { telegram_id: number; owner: boolean; perms: P }

/** One permission: `label` and `hint` are dictionary keys of the app. */
export type PermDef<P> = { key: keyof P & string; label: string; hint: string }

/** The product's calls. Each must keep the same identity between renders. */
export type AdminsSource<P> = {
  list: () => Promise<AdminRecord<P>[]>
  add: (id: number, perms: P) => Promise<AdminRecord<P>>
  /** `instant` mode sends the one flag that changed, `draft` mode the whole set. */
  save: (id: number, perms: Partial<P>) => Promise<AdminRecord<P>>
  remove: (id: number) => Promise<unknown>
}

export type AdminsProps<P> = {
  me: AdminMe<P>
  source: AdminsSource<P>
  perms: PermDef<P>[]
  /** What a new admin starts with, as far as the signed-in one can give it. */
  start: P
  /** The sentence under «New admin» (dictionary key). */
  newHint: string
  /** `instant`: every switch saves at once. `draft`: changes wait for «Save». */
  mode?: 'instant' | 'draft'
  /** Switches shown above the permissions, which the signed-in admin always may set. */
  flags?: PermDef<P>[]
  /** How ids are shown and typed; by default as they are. */
  ids?: { show: (digits: string) => string; parse: (typed: string) => string }
}
