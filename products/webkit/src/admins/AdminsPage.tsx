import { useT } from '../i18n'
import { useLoad } from '../lib/load'
import { CardGrid, Empty, Notice, PageHead, Skeleton } from '../ui'
import { AddAdmin } from './AddAdmin'
import { AdminRow } from './AdminRow'
import type { AdminRecord, AdminsProps } from './types'
import './admins.css'

/**
 * The admins of a bot: add, give and take permissions, remove. The server
 * judges every change (kit/admins); the switches the signed-in admin cannot
 * give are only shown disabled.
 */
export function AdminsPage<P extends Record<string, boolean | undefined>>(props: AdminsProps<P>) {
  const { t } = useT()
  const { me, source } = props
  const [list, reload, set] = useLoad(() => source.list(), [source])
  const grantable = (k: keyof P & string) => me.owner || !!me.perms[k]
  const items = list.state === 'ok' ? list.data : []
  const replace = (a: AdminRecord<P>) => set(items.map((x) => (x.telegram_id === a.telegram_id ? a : x)))

  return (
    <div className="page-stack">
      <PageHead title={t('Admins')} sub={t('Each admin can only give what they hold. The owner has everything and cannot be removed.')} />
      {/* a product that adds with PUT may answer for somebody already listed: they are replaced */}
      <AddAdmin {...props} grantable={grantable} onAdded={(a) => set([...items.filter((x) => x.telegram_id !== a.telegram_id), a])} />
      {list.state === 'loading' && <Skeleton rows={3} />}
      {list.state === 'error' && <Notice kind="error" retry={reload}>{t(list.error)}</Notice>}
      {list.state === 'ok' && items.length === 0 && <Empty title={t('No admins')} />}
      {items.length > 0 && (
        <CardGrid cols={2}>
          {items.map((a) => (
            <AdminRow key={a.telegram_id} {...props} admin={a} grantable={grantable} onChange={replace} onRemoved={(id) => set(items.filter((x) => x.telegram_id !== id))} />
          ))}
        </CardGrid>
      )}
    </div>
  )
}
