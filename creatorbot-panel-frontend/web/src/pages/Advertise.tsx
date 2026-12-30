import { useMemo, useState } from 'react'
import { ExternalLink, Megaphone, Pause, PauseCircle, Play, Plus, Wallet as WalletIcon, type LucideIcon } from 'lucide-react'
import { api, type Campaign, type CampaignState, type Wallet } from '../api'
import { useT } from '../i18n'
import { Link, money, n, toMinor, useLoad } from '../lib'
import { Button, Confirm, DataTable, Dialog, EmptyState, ErrorState, Field, LinkButton, MoneyText, Notice, PageHeader, Skeleton, StatusChip, TextInput, useToast, type Column } from '../ui'
import { useApiError, useBotLinks, useNoteText } from './customer'

// The advertiser's page: the same thing the ads bot offers in Telegram.
// Propose a channel, wait for the operator, fund it from the wallet, pause or
// end it. A key is minted per form open, so a double click or a retried
// request makes one campaign and one charge.

function remaining(c: Campaign): number {
  return Math.max(0, Number(c.budget.minor) - Number(c.spent.minor) - Number(c.refunded.minor))
}

// StatePill is imported by the operator's ads page; it keeps its name.
export function StatePill({ state }: { state: CampaignState }) {
  return <CampaignChip state={state} />
}

function CampaignChip({ state }: { state: CampaignState }) {
  const { t } = useT()
  const m: Record<CampaignState, [Parameters<typeof StatusChip>[0]['tone'], string, LucideIcon?]> = {
    pending: ['warn', t('Awaiting review')],
    active: ['ok', t('Running')],
    paused: ['neutral', t('Paused'), PauseCircle],
    rejected: ['danger', t('Rejected')],
    exhausted: ['orange', t('Out of budget')],
    deleted: ['neutral', t('Removed')],
  }
  return <StatusChip tone={m[state][0]} icon={m[state][2]}>{m[state][1]}</StatusChip>
}

export function AdvertisePage() {
  const { t } = useT()
  const toast = useToast()
  const errText = useApiError()
  const links = useBotLinks()
  const [camps, reload] = useLoad(() => api.ads.campaigns(), [])
  const [wallet, reloadWallet] = useLoad(() => api.wallet(), [])
  const [creating, setCreating] = useState(false)
  const [fund, setFund] = useState<Campaign | null>(null)
  const [remove, setRemove] = useState<Campaign | null>(null)
  const [busyId, setBusyId] = useState<number | null>(null)
  const [fresh, setFresh] = useState<number | null>(null)

  const balance = wallet.state === 'ok' ? wallet.data.balance.spendable : null
  const asset = camps.state === 'ok' ? (camps.data.items[0]?.budget.asset ?? balance?.asset ?? 'TON') : (balance?.asset ?? 'TON')

  async function act(c: Campaign, fn: () => Promise<unknown>, ok: string) {
    setBusyId(c.id)
    try {
      await fn()
      toast('ok', ok)
      reload()
      reloadWallet()
    } catch (e) {
      toast('error', errText(e))
    } finally {
      setBusyId(null)
    }
  }

  const header = (
    <PageHeader
      title={t('Advertise')}
      lead={t('Introduce your channel in the platform’s bots. You pay only for members who stay up to 7 days; the rest of the budget comes back.')}
      action={
        <div className="ad-act">
          {balance && (
            <Link to="/wallet" className="ad-bal" title={t('Wallet')}>
              <WalletIcon size={16} aria-hidden /> {t('Balance')}: <MoneyText minor={balance.minor || '0'} asset={balance.asset || asset} />
            </Link>
          )}
          <Button icon={Plus} onClick={() => setCreating(true)} disabled={creating || camps.state !== 'ok'}>
            {t('New campaign')}
          </Button>
          {links.ads() && (
            <LinkButton href={links.ads()} external variant="secondary" icon={ExternalLink}>
              {t('In the ads bot')}
            </LinkButton>
          )}
        </div>
      }
    />
  )

  if (camps.state === 'loading')
    return (
      <>
        {header}
        <Skeleton.List rows={4} />
      </>
    )
  if (camps.state === 'error')
    return (
      <>
        {header}
        <ErrorState title={t('Advertising is not available right now')} error="This part is not available right now. Try again in a moment." onRetry={reload} />
      </>
    )
  const items = camps.data.items
  return (
    <>
      {header}
      <details className="ad-how">
        <summary>{t('How is it calculated?')}</summary>
        <p>{t('For a member who stays the full 7 days you pay the price you set; shorter stays cost a share of it. Bots in cheaper categories earn a percentage of that price.')}</p>
      </details>
      {creating && (
        <NewCampaign
          asset={asset}
          balance={balance ? Number(balance.minor || 0) : null}
          onCancel={() => setCreating(false)}
          onDone={(id) => {
            setCreating(false)
            setFresh(id)
            reload()
          }}
        />
      )}
      {fresh !== null && items.some((c) => c.id === fresh) && <Notice tone="info">{t('Sent. An operator will review it.')}</Notice>}
      {items.length === 0 && !creating ? (
        <EmptyState icon={Megaphone} title={t('You have no campaigns yet')} action={<Button icon={Plus} onClick={() => setCreating(true)}>{t('New campaign')}</Button>}>
          {t('Introduce your channel. After an operator approves it and you fund it, members come from the platform’s bots.')}
        </EmptyState>
      ) : (
        items.length > 0 && <CampaignTable items={items} fresh={fresh} busyId={busyId} onFund={setFund} onRemove={setRemove} onPause={(c) => void act(c, () => api.ads.pause(c.id), t(c.state === 'active' ? 'Campaign paused' : 'Campaign resumed'))} />
      )}
      <FundDialog c={fund} wallet={wallet.state === 'ok' ? wallet.data : null} onClose={() => setFund(null)} onFunded={() => { setFund(null); reload(); reloadWallet() }} />
      <Confirm
        open={!!remove}
        title={t('End this campaign?')}
        consequence={remove ? t('“{title}” ends right now and the unspent budget ({amount}) returns to your wallet.', { title: remove.title, amount: money(remaining(remove), remove.budget.asset) }) : ''}
        confirmLabel={t('End campaign')}
        onConfirm={() => {
          const c = remove
          setRemove(null)
          if (c) void act(c, () => api.ads.remove(c.id), t('Campaign ended'))
        }}
        onClose={() => setRemove(null)}
      />
    </>
  )
}

function CampaignTable({ items, fresh, busyId, onFund, onRemove, onPause }: { items: Campaign[]; fresh: number | null; busyId: number | null; onFund: (c: Campaign) => void; onRemove: (c: Campaign) => void; onPause: (c: Campaign) => void }) {
  const { t } = useT()
  const noteText = useNoteText()
  const cols: Column<Campaign>[] = [
    {
      key: 'title',
      header: t('Campaign'),
      primary: true,
      cell: (c) => (
        <span className={'ad-name' + (c.id === fresh ? ' hot' : '')}>
          {c.title}
          {c.state === 'rejected' && c.note && <span className="ad-note">{t('Reason: {note}', { note: noteText(c.note) })}</span>}
        </span>
      ),
    },
    { key: 'state', header: t('Status'), status: true, cell: (c) => <CampaignChip state={c.state} /> },
    {
      key: 'budget',
      header: t('Budget and spending'),
      cell: (c) => {
        const total = Number(c.budget.minor)
        const pct = total > 0 ? Math.min(100, Math.round((Number(c.spent.minor) / total) * 100)) : 0
        return (
          <span className="ad-budget">
            <span className="bar-track" role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={pct} aria-label={t('{p}% of the budget spent', { p: n(pct) })}>
              <span className="bar-fill" style={{ width: pct + '%' }} />
            </span>
            <span className="small">{t('{p}% of the budget spent', { p: n(pct) })} · <MoneyText minor={c.budget.minor} asset={c.budget.asset} /></span>
          </span>
        )
      },
    },
    { key: 'members', header: t('Members'), cell: (c) => <span className="small">{t('{joined} joined · {inside} inside', { joined: n(c.joined ?? 0), inside: n(c.members ?? 0) })}</span> },
    { key: 'price', header: t('Price per member'), cell: (c) => <span className="small"><MoneyText minor={c.price_per_member.minor} asset={c.price_per_member.asset} /></span> },
  ]
  return (
    <DataTable<Campaign>
      caption={t('Campaigns')}
      columns={cols}
      rows={items}
      rowKey={(c) => String(c.id)}
      actions={(c) => {
        const live = c.state === 'pending' || c.state === 'active' || c.state === 'paused' || c.state === 'exhausted'
        const off = busyId === c.id
        return (
          <div className="ad-btns">
            {live && (
              <Button size="sm" variant={c.state === 'active' || c.state === 'exhausted' ? 'primary' : 'secondary'} disabled={off} onClick={() => onFund(c)}>
                {t('Add budget')}
              </Button>
            )}
            {(c.state === 'active' || c.state === 'paused') && (
              <Button size="sm" variant="secondary" icon={c.state === 'active' ? Pause : Play} disabled={off} onClick={() => onPause(c)}>
                {c.state === 'active' ? t('Pause') : t('Resume')}
              </Button>
            )}
            {live && (
              <Button size="sm" variant="danger" disabled={off} onClick={() => onRemove(c)}>
                {t('End campaign')}
              </Button>
            )}
          </div>
        )
      }}
    />
  )
}

function NewCampaign({ asset, balance, onDone, onCancel }: { asset: string; balance: number | null; onDone: (id: number) => void; onCancel: () => void }) {
  const { t, tn } = useT()
  const errText = useApiError()
  const key = useMemo(() => crypto.randomUUID(), [])
  const [title, setTitle] = useState('')
  const [chat, setChat] = useState('')
  const [link, setLink] = useState('')
  const [price, setPrice] = useState('')
  const [touched, setTouched] = useState(false)
  const [busy, setBusy] = useState(false)
  const [formErr, setFormErr] = useState('')
  const minor = toMinor(price)
  const chatID = Number(chat.replace(/[^-\d]/g, ''))
  const errs = {
    title: touched && !title.trim() ? t('Write the channel title.') : null,
    link: touched && !/^https?:\/\/t\.me\//i.test(link.trim()) ? t('Paste the invite link (it starts with https://t.me/).') : null,
    chat: touched && !chatID ? t('Enter the channel’s numeric id.') : null,
    price: touched && minor === null ? t('Enter a positive number with at most 9 decimal places.') : null,
  }
  const estimate = minor && balance ? Math.floor(balance / minor) : null

  async function submit() {
    setTouched(true)
    if (!title.trim() || !/^https?:\/\/t\.me\//i.test(link.trim()) || !chatID || minor === null) return
    setBusy(true)
    setFormErr('')
    try {
      const c = await api.ads.create({ chat_id: chatID, title: title.trim(), join_url: link.trim(), price_per_member: { asset, minor }, key })
      onDone(c.id)
    } catch (e) {
      setFormErr(errText(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <form
      className="card ad-form"
      noValidate
      onSubmit={(e) => {
        e.preventDefault()
        void submit()
      }}
    >
      <h2>{t('New campaign')}</h2>
      <Field label={t('Channel title')} error={errs.title}>
        <TextInput value={title} onChange={(e) => setTitle(e.target.value)} />
      </Field>
      <Field label={t('Invite link')} error={errs.link}>
        <TextInput ltr value={link} onChange={(e) => setLink(e.target.value)} placeholder="https://t.me/+…" />
      </Field>
      <Field label={t('Channel numeric id')} error={errs.chat} hint={t('Forward a post from the channel to @userinfobot and it tells you the id. The platform’s member bot must be an admin of the channel.')}>
        <TextInput ltr inputMode="numeric" value={chat} onChange={(e) => setChat(e.target.value)} placeholder="-1001234567890" />
      </Field>
      <Field label={t('Price per member ({asset})', { asset })} error={errs.price} hint={estimate !== null && estimate > 0 ? tn('With your balance you get about {n} member.', 'With your balance you get about {n} members.', Math.round(estimate), { n: n(estimate) }) : undefined}>
        <TextInput ltr inputMode="decimal" value={price} onChange={(e) => setPrice(e.target.value)} placeholder="0.5" />
      </Field>
      {formErr && <Notice tone="error">{formErr}</Notice>}
      <div className="actions">
        <Button variant="secondary" onClick={onCancel} disabled={busy}>
          {t('Cancel')}
        </Button>
        <Button type="submit" loading={busy} icon={Megaphone}>
          {t('Send for review')}
        </Button>
      </div>
    </form>
  )
}

function FundDialog({ c, wallet, onClose, onFunded }: { c: Campaign | null; wallet: Wallet | null; onClose: () => void; onFunded: () => void }) {
  const { t } = useT()
  const errText = useApiError()
  // One key per open dialog: a retry of the same submit is one charge.
  const key = useMemo(() => crypto.randomUUID(), [c?.id]) // eslint-disable-line react-hooks/exhaustive-deps
  const [value, setValue] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const minor = toMinor(value)
  const bal = wallet ? Number(wallet.balance.spendable.minor || 0) : null
  const short = minor !== null && bal !== null && minor > bal
  const open = !!c
  async function fund() {
    if (!c || minor === null || short) return
    setBusy(true)
    setErr('')
    try {
      await api.ads.fund(c.id, { asset: c.budget.asset, minor }, key)
      setValue('')
      onFunded()
    } catch (e) {
      setErr(errText(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog
      open={open}
      onClose={() => { setValue(''); setErr(''); onClose() }}
      title={t('Add budget')}
      actions={
        <>
          <Button variant="secondary" onClick={onClose}>{t('Cancel')}</Button>
          {short ? (
            <LinkButton to="/wallet">{t('Top up your wallet')}</LinkButton>
          ) : (
            <Button loading={busy} disabled={minor === null} onClick={() => void fund()}>{t('Add to budget')}</Button>
          )}
        </>
      }
    >
      {c && (
        <div className="stack-sm">
          <p className="hint">{t('Moved from your wallet into “{title}”. What is not spent comes back when you end the campaign.', { title: c.title })}</p>
          {wallet && <p>{t('Your balance')}: <MoneyText minor={wallet.balance.spendable.minor || '0'} asset={wallet.balance.spendable.asset || c.budget.asset} /></p>}
          <Field label={t('Amount ({asset})', { asset: c.budget.asset })} error={short ? t('Your balance is not enough.') : null}>
            <TextInput data-initial="" ltr inputMode="decimal" value={value} onChange={(e) => setValue(e.target.value)} />
          </Field>
          <div className="wal-quick">
            {[1, 5, 10].map((q) => (
              <button key={q} type="button" className="fchip" onClick={() => setValue(String(q))}><bdi dir="ltr">{n(q)} {c.budget.asset}</bdi></button>
            ))}
          </div>
          {minor !== null && (
            <p>{t('New budget')}: <strong><MoneyText minor={Number(c.budget.minor) + minor} asset={c.budget.asset} /></strong></p>
          )}
          {err && <Notice tone="error">{err}</Notice>}
        </div>
      )}
    </Dialog>
  )
}

