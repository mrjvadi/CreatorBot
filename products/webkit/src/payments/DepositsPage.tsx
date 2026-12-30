// «Bank SMS deposits»: every SMS the bot got and what came of it.
import { useState } from 'react'
import { MessageSquareText } from 'lucide-react'
import type { Call } from '../api'
import { useT } from '../i18n'
import { Chip, Notice, PageHead } from '../ui'
import { createPayApi, type Deposit, type PayPerms } from './api'
import { AttachDialog } from './AttachDialog'
import { DepositRow } from './DepositRow'
import { Paged } from './Paged'
import { usePaged } from './usePaged'
import { DEPOSITS } from './words'
import './pay.css'

const FILTERS = ['', 'unmatched', 'ambiguous', 'ignored', 'matched'] as const

export function DepositsPage({ call, perms, base }: { call: Call; perms: PayPerms; base?: string }) {
  const { t } = useT()
  if (!perms.view) return <Notice kind="warn">{t('You may not see this page.')}</Notice>
  return <Deposits call={call} perms={perms} base={base} />
}

function Deposits({ call, perms, base }: { call: Call; perms: PayPerms; base?: string }) {
  const { t } = useT()
  const api = createPayApi(call, base)
  const [status, setStatus] = useState<(typeof FILTERS)[number]>('')
  const [attaching, setAttaching] = useState<Deposit | null>(null)
  const list = usePaged<Deposit>([(before) => api.deposits(status, before)], status)
  return (
    <div className="page-stack">
      <PageHead title={t('Bank SMS deposits')} sub={t('A deposit that paid nothing can be attached to a payment here.')} />
      <div className="chips" role="group" aria-label={t('Filter')}>
        {FILTERS.map((f) => (
          <Chip key={f} pressed={f === status} onClick={() => setStatus(f)}>
            {f ? t(DEPOSITS[f].label) : t('All')}
          </Chip>
        ))}
      </div>
      <Paged list={list} count={list.rows.length} empty={{ title: t('No deposit here'), text: t('Deposits appear when your phone sends the bank SMS to the bot.'), icon: MessageSquareText }}>
        {list.rows.map((d) => (
          <DepositRow key={d.id} deposit={d} canReview={perms.review} onAttach={() => setAttaching(d)} />
        ))}
      </Paged>
      {attaching && (
        <AttachDialog
          api={api}
          deposit={attaching}
          onClose={() => setAttaching(null)}
          onDone={() => {
            setAttaching(null)
            list.reload()
          }}
        />
      )}
    </div>
  )
}
