import { useState } from 'react'
import { Check, Radio, ShieldCheck, X } from 'lucide-react'
import { adminPublishers, type PubChat, type PubChatRow } from '../../../publishersApi'
import { useT } from '../../../i18n'
import { Link, money, n } from '../../../lib'
import { Spark } from '../../../chart'
import { Button, Card, CardHeader, DataTable, EmptyState, Field, MoneyText, Prompt, SearchBox, Skeleton, TextInput, Dialog, useToast, type Column } from '../../../ui'
import { adsCall, FilterChips, useFail, useHashQuery, useLive } from '../shared'
import { AdsLayout } from './Layout'
import { ChatDetail } from './PublisherDetail'
import { CHAT_STATES, ChatName, ChatStateChip, KindText, LabelChip, labelOf, rateMinor, stateText, ASSET } from './pubParts'
import { usePaged } from './pubParts'

// «ناشرها»: the channels waiting for a decision, then every chat that
// publishes ads, with its state, score, quality and what it has earned.

export function AdsPublishersPage() {
  const { t } = useT()
  const toast = useToast()
  const fail = useFail()
  const [qs, setQs] = useHashQuery()
  const kind = qs.get('kind') ?? ''
  const state = qs.get('state') ?? ''
  const q = qs.get('q') ?? ''
  const open = Number(qs.get('chat')) || 0
  const queue = useLive(() => adsCall(adminPublishers.list({ state: 'review', limit: 50 })), [])
  const list = usePaged((cursor) => adsCall(adminPublishers.list({ kind, state, q, cursor, limit: 50 })), [kind, state, q])
  const [approve, setApprove] = useState<PubChat | null>(null)
  const [reject, setReject] = useState<PubChat | null>(null)
  const lead = t('Channels and groups that post ads for members: review, rates, quality and earnings.')

  const reload = () => {
    queue.reload()
    list.reload()
  }
  const href = (id: number) => {
    const p = new URLSearchParams(window.location.hash.split('?')[1] ?? '')
    p.set('chat', String(id))
    return '/admin/ads/publishers?' + p.toString()
  }

  if (queue.loading) return <AdsLayout lead={lead}><Skeleton.List rows={4} /></AdsLayout>
  if (queue.error && !queue.data) return <AdsLayout lead={lead} error={queue.error} onRetry={queue.reload} />
  const waiting = queue.data?.items ?? []

  const scored = (c: PubChat) => c.state !== 'review' && c.state !== 'measuring'
  const columns: Column<PubChatRow>[] = [
    { key: 'chat', header: t('Chat'), primary: true, cell: (r) => <span className="cell-bot"><ChatName chat={r.chat} /><span className="muted small"><KindText kind={r.chat.kind} /> · {t('{n} members', { n: n(r.chat.members) })}</span></span> },
    { key: 'state', header: t('Status'), status: true, cell: (r) => <ChatStateChip state={r.chat.state} /> },
    { key: 'label', header: t('Quality'), cell: (r) => (scored(r.chat) ? <LabelChip label={labelOf(r.chat.score)} /> : '—') },
    { key: 'score', header: t('Score'), align: 'end', nowrap: true, cell: (r) => (scored(r.chat) ? <span className="num">{n(r.chat.score)}</span> : '—') },
    { key: 'q', header: t('Q'), nowrap: true, cell: (r) => !scored(r.chat) ? '—' : <span className="pub-q">{n(r.chat.q, { style: 'percent', maximumFractionDigits: 0 })}{(r.q_trend?.length ?? 0) > 1 && <Spark values={r.q_trend ?? []} ariaLabel={t('Quality trend')} width={56} height={22} />}</span> },
    { key: 'rate', header: t('Rate per 1000'), nowrap: true, cell: (r) => <span className="cell-bot">{r.chat.rate.minor > 0 ? <MoneyText minor={r.chat.rate.minor} asset={r.chat.rate.asset} /> : '—'}{r.chat.tier && <span className="muted small">{t('Tier {tier}', { tier: r.chat.tier })}</span>}</span> },
    { key: 'earned', header: t('Earned'), align: 'end', nowrap: true, cell: (r) => <MoneyText minor={r.earned.minor} asset={r.earned.asset} /> },
    { key: 'joins', header: t('Joins'), align: 'end', hideOnCard: true, cell: (r) => <span className="num">{n(r.joins)}</span> },
  ]

  return (
    <AdsLayout lead={lead}>
      {waiting.length > 0 && (
        <Card className="pub-queue">
          <CardHeader title={t('Waiting for review ({n})', { n: n(waiting.length) })} lead={t('A channel needs your rate before it can post. Groups are measured for a week first.')} />
          <ul className="pub-queue-list">
            {waiting.map(({ chat }) => (
              <li key={chat.id}>
                <div className="pub-queue-who">
                  <ChatName chat={chat} />
                  <span className="muted small">{t('{n} members', { n: n(chat.members) })} · {t('Owner')} <Link to={'/admin/ads/verify?user=' + chat.owner} className="ltr" ><bdi dir="ltr">{chat.owner}</bdi></Link></span>
                </div>
                <div className="pub-queue-act">
                  <Button size="sm" icon={Check} onClick={() => setApprove(chat)}>{t('Approve')}</Button>
                  <Button size="sm" variant="danger" icon={X} onClick={() => setReject(chat)}>{t('Reject')}</Button>
                </div>
              </li>
            ))}
          </ul>
        </Card>
      )}
      <div className="admin-list">
        <DataTable
          caption={t('Publishers')}
          rows={list.items}
          rowKey={(r) => String(r.chat.id)}
          columns={columns}
          pending={list.loading && list.items.length === 0}
          href={(r) => href(r.chat.id)}
          rowClass={(r) => (r.chat.state === 'suspicious' || r.chat.state === 'banned' ? 'row-warn' : undefined)}
          toolbar={
            <>
              <SearchBox value={q} onSearch={(v) => setQs({ q: v || null })} label={t('Search publishers')} placeholder={t('Title, username or owner id')} />
              <FilterChips label={t('Chat type')} value={kind} onChange={(id) => setQs({ kind: id || null })} items={[{ id: '', label: t('All') }, { id: 'channel', label: t('Channels') }, { id: 'group', label: t('Groups') }]} />
              <FilterChips label={t('Status')} value={state} onChange={(id) => setQs({ state: id || null })} items={[{ id: '', label: t('Any status') }, ...CHAT_STATES.map((s) => ({ id: s, label: t(stateText(s)) }))]} />
            </>
          }
          empty={<EmptyState icon={Radio} title={list.error ? t('Could not load') : t('No publishers yet')}>{list.error ?? t('Chats appear here when their owner adds a platform bot.')}</EmptyState>}
          footer={
            list.more || list.total !== undefined ? (
              <div className="pub-more">
                <span className="muted small">{list.total !== undefined ? t('{shown} of {total}', { shown: n(list.items.length), total: n(list.total) }) : ''}</span>
                {list.more && <Button variant="secondary" size="sm" loading={list.loading} onClick={list.loadMore}>{t('Show more')}</Button>}
              </div>
            ) : undefined
          }
        />
      </div>
      <Dialog open={open !== 0} onClose={() => setQs({ chat: null })} title={t('Chat details')} icon={ShieldCheck}>
        {open !== 0 && <ChatDetail key={open} id={open} onChanged={reload} onClose={() => setQs({ chat: null })} />}
      </Dialog>
      {approve && (
        <ApproveDialog
          chat={approve}
          onClose={() => setApprove(null)}
          onDone={() => {
            setApprove(null)
            toast('ok', t('Approved'))
            reload()
          }}
        />
      )}
      <Prompt
        open={!!reject}
        title={t('Reject this chat?')}
        body={reject ? t('“{name}” will not post ads.', { name: reject.title }) : ''}
        label={t('Note')}
        multiline
        confirmLabel={t('Reject')}
        danger
        onConfirm={(note) => {
          const c = reject
          setReject(null)
          if (c) void adsCall(adminPublishers.review(c.id, false, undefined, note.trim())).then(() => { toast('ok', t('Rejected')); reload() }, fail)
        }}
        onClose={() => setReject(null)}
      />
    </AdsLayout>
  )
}

function ApproveDialog({ chat, onClose, onDone }: { chat: PubChat; onClose: () => void; onDone: () => void }) {
  const { t } = useT()
  const fail = useFail()
  const [rate, setRate] = useState('')
  const [busy, setBusy] = useState(false)
  const [bad, setBad] = useState(false)
  const minor = rateMinor(rate)
  async function go() {
    if (minor === null) return setBad(true)
    setBusy(true)
    try {
      await adsCall(adminPublishers.review(chat.id, true, { asset: ASSET, minor }))
      onDone()
    } catch (e) {
      fail(e)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={t('Approve “{name}”', { name: chat.title })}
      actions={
        <>
          <Button variant="secondary" onClick={onClose} disabled={busy}>{t('Cancel')}</Button>
          <Button loading={busy} onClick={() => void go()}>{t('Approve')}</Button>
        </>
      }
    >
      <form className="stack-sm" noValidate onSubmit={(e) => { e.preventDefault(); void go() }}>
        <p className="muted">{t('{n} members. The rate is what the chat’s owner earns per 1000 members who join and stay; you can change it any time.', { n: n(chat.members) })}</p>
        <Field label={t('Rate per 1000 joins ({asset})', { asset: ASSET })} error={bad && minor === null ? t('Enter a positive amount with at most 9 decimals.') : undefined} hint={minor ? t('{amount} per 1000 joins', { amount: money(minor, ASSET) }) : undefined}>
          <TextInput data-initial ltr inputMode="decimal" value={rate} onChange={(e) => setRate(e.target.value)} placeholder="1.5" />
        </Field>
      </form>
    </Dialog>
  )
}

