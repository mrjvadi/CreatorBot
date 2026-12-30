import { useMemo, useState } from 'react'
import { ExternalLink, Megaphone, Pause, PauseCircle, Play, Plus, Trash2, Wallet as WalletIcon, type LucideIcon } from 'lucide-react'
import { api, type Campaign, type CampaignState, type Wallet } from '../api'
import { useT } from '../i18n'
import { Link, money, n, toMinor, useLoad } from '../lib'
import { Progress } from '../chart'
import { Button, Confirm, Dialog, EmptyState, ErrorState, Field, LinkButton, MoneyText, Notice, PageHeader, Skeleton, StatusChip, TextInput, useToast } from '../ui'
import { MemberBotsPanel, ReadinessChip, wantsReadiness } from './MemberBots'
import { KindChip, StoredCreative, kindOf, CampaignPrice, hasBudget } from './CampaignKind'
import { NewCampaign } from './NewCampaign'
import { GapNotice, LinkStateNotice } from './LinkSource'
import { RowMenu, useApiError, useBotLinks, useNoteText, type RowMenuItem } from './customer'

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
      lead={t('Introduce your channel or banner in the platform’s bots. A join campaign pays only for members who stay (up to 7 days); a banner campaign pays per unique view. Unspent budget comes back.')}
      action={
        <div className="ad-act">
          {balance && (
            <Link to="/wallet" className="ad-bal" title={t('Wallet')}>
              <WalletIcon size={16} aria-hidden /> {t('Balance')}: <MoneyText minor={balance.minor || '0'} asset={balance.asset || asset} />
            </Link>
          )}
          <LinkButton to="/reports" variant="secondary">
            {t('Ad reports')}
          </LinkButton>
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
        <p>{t('Both types are priced per 100. A join campaign pays the price for 100 members who stay the full 7 days (shorter stays cost a share); a banner campaign pays it for 100 different people who see the banner, and a person counts once.')}</p>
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
        items.length > 0 && <CampaignTable items={items} fresh={fresh} busyId={busyId} onFund={setFund} onRemove={setRemove} onState={reload} onPause={(c) => void act(c, () => api.ads.pause(c.id), t(c.state === 'active' ? 'Campaign paused' : 'Campaign resumed'))} />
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

function CampaignTable({ items, fresh, busyId, onFund, onRemove, onPause, onState }: { items: Campaign[]; fresh: number | null; busyId: number | null; onFund: (c: Campaign) => void; onRemove: (c: Campaign) => void; onPause: (c: Campaign) => void; onState: () => void }) {
  const { t } = useT()
  const noteText = useNoteText()
  return (
    <ul className="ad-grid" aria-label={t('Campaigns')}>
      {items.map((c) => {
        if (!hasBudget(c)) return (
          <li key={c.id} className="card ad-card">
            <strong>{c.title}</strong>
            <ErrorState error="Campaign budget details are unavailable." onRetry={onState} />
          </li>
        )
        const live = c.state === 'pending' || c.state === 'active' || c.state === 'paused' || c.state === 'exhausted'
        const off = busyId === c.id
        const total = Number(c.budget.minor)
        const pct = total > 0 ? Math.min(100, Math.round((Number(c.spent.minor) / total) * 100)) : 0
        const menu: RowMenuItem[] = [
          ...(c.state === 'active' || c.state === 'paused' ? [{ key: 'pause', label: c.state === 'active' ? t('Pause') : t('Resume'), icon: c.state === 'active' ? Pause : Play, onSelect: () => !off && onPause(c) }] : []),
          ...(live ? [{ key: 'end', label: t('End campaign'), icon: Trash2, onSelect: () => !off && onRemove(c) }] : []),
        ]
        return (
          <li key={c.id} className={'card ad-card' + (c.id === fresh ? ' hot' : '')}>
            <div className="ad-card-head">
              <div className="ad-card-t">
                <strong>{c.title}</strong>
                <span className="ad-chips"><KindChip kind={kindOf(c)} /><CampaignChip state={c.state} /></span>
                {kindOf(c) === 'join' && wantsReadiness(c.state) && <ReadinessChip state={c.readiness} />}
              </div>
              {menu.length > 0 && <RowMenu items={menu} label={t('More actions')} />}
            </div>
            {kindOf(c) === 'join' && wantsReadiness(c.state) && c.readiness !== 'covered' && c.readiness !== undefined && <MemberBotsPanel id={c.id} onState={onState} />}
            {wantsReadiness(c.state) && c.readiness === 'covered' && <LinkStateNotice state={c.link_state} />}
            <GapNotice gap={c.gap} />
            {c.state === 'rejected' && c.note && <p className="ad-note">{t('Reason: {note}', { note: noteText(c.note) })}</p>}
            <Progress
              value={pct}
              auto
              ariaLabel={t('{p}% of the budget spent', { p: n(pct) })}
              label={t('{p}% of the budget spent', { p: n(pct) })}
              valueText={<MoneyText minor={c.budget.minor} asset={c.budget.asset} />}
            />
            {kindOf(c) === 'view' && <StoredCreative c={c} />}
            <dl className="ad-facts">
              {kindOf(c) === 'view' ? (
                <div><dt>{t('Unique views')}</dt><dd>{n(c.views ?? 0)}</dd></div>
              ) : (
                <div><dt>{t('Members')}</dt><dd>{t('{joined} joined · {inside} inside', { joined: n(c.joined ?? 0), inside: n(c.members ?? 0) })}</dd></div>
              )}
              <div><dt>{kindOf(c) === 'view' ? t('Price per 100 views') : t('Price per 100 members')}</dt><dd><CampaignPrice price={c.price_per_100} /></dd></div>
              <div><dt>{t('Spent')}</dt><dd><MoneyText minor={c.spent.minor} asset={c.spent.asset} /></dd></div>
              <div><dt>{t('Remaining')}</dt><dd><MoneyText minor={remaining(c)} asset={c.budget.asset} /></dd></div>
            </dl>
            <div className="ad-card-act">
              {live && (
                <Button size="sm" variant="secondary" icon={Plus} disabled={off} onClick={() => onFund(c)}>
                  {t('Add budget')}
                </Button>
              )}
              <LinkButton size="sm" variant="ghost" to={`/reports?campaign=${c.id}`}>
                {t('Report')}
              </LinkButton>
            </div>
          </li>
        )
      })}
    </ul>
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
          <div className="wl-quick">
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

