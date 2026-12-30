import { useState } from 'react'
import { Bot, Megaphone, Radio, Settings2 } from 'lucide-react'
import { myPublisher, type ChatEarning, type MyChat, type Window } from '../publishersApi'
import { useT } from '../i18n'
import { n, useLoad } from '../lib'
import { Button, Card, CardHeader, Dialog, EmptyState, ErrorState, Field, LinkButton, MoneyText, PageHeader, Skeleton, StatusChip, Switch, TextInput, useToast, type Tone } from '../ui'
import { useApiError } from './customer'
import { WindowsEditor, windowsValid } from './WindowsEditor'

// «کانال‌ها و گروه‌های من»: a person who owns a channel or group adds the
// platform's bot, sees its state, sets when and how often ads may appear,
// and reads what it earned. No scores here.

const MIN_CHANNEL = 1000
const MIN_GROUP = 200

const STATE: Record<string, { tone: Tone; text: string }> = {
  active: { tone: 'ok', text: 'Active' },
  pending: { tone: 'warn', text: 'Pending' },
  paused: { tone: 'neutral', text: 'Paused' },
  disabled: { tone: 'neutral', text: 'Disabled' },
  banned: { tone: 'danger', text: 'Banned' },
}

export function PublisherPage() {
  const { t } = useT()
  const [list, reload] = useLoad(() => myPublisher.chats(), [])
  const [earn, reloadEarn] = useLoad(() => myPublisher.earnings(), [])
  const [edit, setEdit] = useState<MyChat | null>(null)
  const lead = t('Add the platform’s bot to your channel or group and earn for every member it brings.')

  if (list.state === 'loading') return <><PageHeader title={t('My channels and groups')} lead={lead} /><Skeleton.List rows={3} /></>
  if (list.state === 'error') return <><PageHeader title={t('My channels and groups')} lead={lead} /><ErrorState error={list.error} onRetry={reload} /></>
  const { items, channel_bot_url, group_bot_url } = list.data
  const by = new Map<number, ChatEarning>((earn.state === 'ok' ? earn.data.chats : []).map((c) => [c.chat_id, c]))

  return (
    <>
      <PageHeader title={t('My channels and groups')} lead={lead} />
      <Card className="pub-add">
        <CardHeader title={t('Add the bot')} lead={t('Add it as an admin. A channel needs at least {c} members, a group at least {g}.', { c: n(MIN_CHANNEL), g: n(MIN_GROUP) })} />
        <div className="pub-add-btns">
          {channel_bot_url && <LinkButton href={channel_bot_url} external icon={Radio}>{t('Add to a channel')}</LinkButton>}
          {group_bot_url && <LinkButton href={group_bot_url} external icon={Bot} variant="secondary">{t('Add to a group')}</LinkButton>}
          {!channel_bot_url && !group_bot_url && <p className="muted small">{t('The bot links are not available right now.')}</p>}
        </div>
      </Card>
      {earn.state === 'ok' && items.length > 0 && (
        <dl className="pub-totals" aria-label={t('Earnings')}>
          <div><dt>{t('Earned')}</dt><dd><MoneyText minor={earn.data.total.minor} asset={earn.data.total.asset} /></dd></div>
          <div><dt>{t('Pending')}</dt><dd><MoneyText minor={earn.data.pending.minor} asset={earn.data.pending.asset} /></dd></div>
          <div><dt>{t('Chats')}</dt><dd className="num">{n(items.length)}</dd></div>
        </dl>
      )}
      {items.length === 0 ? (
        <Card><EmptyState icon={Megaphone} title={t('No channels or groups yet')}>{t('When you add the bot, your chat appears here.')}</EmptyState></Card>
      ) : (
        <ul className="pub-chats">
          {items.map((c) => {
            const s = STATE[c.state] ?? { tone: 'neutral' as Tone, text: c.state }
            const e = by.get(c.id)
            return (
              <li key={c.id} className="card pub-chat">
                <div className="pub-chat-head">
                  <span className="pub-name">
                    <strong>{c.title}</strong>
                    {c.username && <a className="muted small ltr" dir="ltr" href={`https://t.me/${c.username}`} target="_blank" rel="noreferrer noopener">@{c.username}</a>}
                  </span>
                  <span className="pub-chips">
                    <StatusChip tone="neutral">{c.kind === 'channel' ? t('Channel') : t('Group')}</StatusChip>
                    <StatusChip tone={s.tone}>{t(s.text)}</StatusChip>
                  </span>
                </div>
                <dl className="pub-facts">
                  <div><dt>{t('Members')}</dt><dd className="num">{n(c.members)}</dd></div>
                  <div><dt>{t('Earned')}</dt><dd><MoneyText minor={c.earned.minor} asset={c.earned.asset} /></dd></div>
                  <div><dt>{t('Pending')}</dt><dd><MoneyText minor={c.pending.minor} asset={c.pending.asset} /></dd></div>
                  <div><dt>{t('Joins')}</dt><dd className="num">{n(e?.joins ?? 0)}</dd></div>
                </dl>
                <p className="muted small pub-sum">{c.approval === 'manual' ? t('You approve each post in private chat.') : t('Posts go up automatically.')} · {c.windows?.length ? t('{n} time windows', { n: n(c.windows.length) }) : t('All day')} · {t('Up to {n} posts a day', { n: n(c.daily_cap) })}</p>
                <div className="actions"><Button variant="secondary" size="sm" icon={Settings2} onClick={() => setEdit(c)}>{t('Settings')}</Button></div>
              </li>
            )
          })}
        </ul>
      )}
      {edit && <SettingsDialog chat={edit} onClose={() => setEdit(null)} onSaved={() => { setEdit(null); reload(); reloadEarn() }} />}
    </>
  )
}

function SettingsDialog({ chat, onClose, onSaved }: { chat: MyChat; onClose: () => void; onSaved: () => void }) {
  const { t } = useT()
  const toast = useToast()
  const errText = useApiError()
  const [manual, setManual] = useState(chat.approval === 'manual')
  const [windows, setWindows] = useState<Window[]>(chat.windows ?? [])
  const [cap, setCap] = useState(String(chat.daily_cap))
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const capN = Number(cap)
  const capBad = !Number.isInteger(capN) || capN < 0 || capN > chat.max_cap
  const bad = capBad || !windowsValid(windows)
  async function save() {
    if (bad) return
    setBusy(true)
    setErr('')
    try {
      await myPublisher.update(chat.id, { approval: manual ? 'manual' : 'auto', windows, daily_cap: capN })
      toast('ok', t('Saved'))
      onSaved()
    } catch (e) {
      setErr(errText(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={t('Settings of “{name}”', { name: chat.title })}
      actions={
        <>
          <Button variant="secondary" onClick={onClose} disabled={busy}>{t('Cancel')}</Button>
          <Button loading={busy} disabled={bad} onClick={() => void save()}>{t('Save')}</Button>
        </>
      }
    >
      <div className="stack-sm">
        <Switch checked={manual} onChange={setManual} label={t('Approve every post myself')} hint={t('The bot asks you in private chat before each post. No answer in 2 hours skips it.')} />
        <Field label={t('Posts per day')} hint={t('At most {n}', { n: n(chat.max_cap) })} error={capBad ? t('A whole number from 0 to {n}', { n: n(chat.max_cap) }) : undefined}>
          <TextInput ltr inputMode="numeric" value={cap} onChange={(e) => setCap(e.target.value)} className="w-sm" />
        </Field>
        <fieldset className="pub-fieldset">
          <legend className="field-label">{t('When ads may appear (Tehran time)')}</legend>
          <WindowsEditor value={windows} onChange={setWindows} />
        </fieldset>
        {err && <p className="field-error" role="alert">{err}</p>}
      </div>
    </Dialog>
  )
}
