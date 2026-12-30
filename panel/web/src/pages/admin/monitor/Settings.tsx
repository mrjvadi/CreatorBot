import { useEffect, useState, type FormEvent } from 'react'
import { can } from '../../../access'
import { useMe } from '../../../App'
import { monitorApi, type Recipients } from '../../../monitorApi'
import { useT } from '../../../i18n'
import { Button, Card, CardHeader, ErrorState, Field, Skeleton, Switch, Textarea, useToast } from '../../../ui'
import { useFail, useLive } from '../shared'
import { MonitorPage, toLatin } from './common'
import { HINTS, SWITCH_GROUPS, SWITCHES } from './words'

export function MonitorSettingsPage() {
  return (
    <MonitorPage tab="settings">
      <div className="mon-grid">
        <SwitchList />
        <People />
      </div>
    </MonitorPage>
  )
}

function SwitchList() {
  const { t } = useT()
  const fail = useFail()
  const toast = useToast()
  const list = useLive(monitorApi.settings, [])
  const [busy, setBusy] = useState('')
  const turn = async (key: string, on: boolean) => {
    setBusy(key)
    try {
      await monitorApi.setSwitch(key, on)
      toast('ok', on ? t('Turned on') : t('Turned off'))
      list.reload()
    } catch (e) {
      fail(e)
    }
    setBusy('')
  }
  if (list.loading) return <Card as="section"><Skeleton.List rows={6} /></Card>
  if (!list.data) return <ErrorState error={list.error} onRetry={list.reload} />
  const all = list.data.switches
  return (
    <div className="mon-groups">
      <p className="mon-note">{t('History is always kept and secrets are always hidden.')}</p>
      {SWITCH_GROUPS.map(([title, has]) => (
        <Card as="section" key={title}>
          <CardHeader title={t(title)} />
          <div className="mon-switches">
            {all.filter((s) => has(s.key)).map((s) => (
              <Switch key={s.key} label={t(SWITCHES[s.key] ?? s.key)} hint={HINTS[s.key] ? t(HINTS[s.key]!) : undefined} checked={s.on} disabled={busy === s.key} onChange={(on) => turn(s.key, on)} />
            ))}
          </div>
        </Card>
      ))}
    </div>
  )
}

const ids = (text: string) => text.split(/[\s,،]+/).filter(Boolean)
const bad = (text: string) => ids(toLatin(text)).some((x) => !/^-?[1-9][0-9]{0,15}$/.test(x))

function People() {
  const { t } = useT()
  const me = useMe()
  const owner = can(me, 'owner')
  const fail = useFail()
  const toast = useToast()
  const list = useLive(monitorApi.recipients, [])
  const [chats, setChats] = useState('')
  const [allowed, setAllowed] = useState('')
  const [busy, setBusy] = useState(false)
  const fill = (r: Recipients) => {
    setChats((r.chats ?? []).join('\n'))
    setAllowed((r.allowed ?? []).join('\n'))
  }
  useEffect(() => {
    if (list.data) fill(list.data)
  }, [list.data])
  const save = async (e: FormEvent) => {
    e.preventDefault()
    if (bad(chats) || bad(allowed)) return
    setBusy(true)
    try {
      fill(await monitorApi.setRecipients({ chats: ids(toLatin(chats)).map(Number), allowed: ids(toLatin(allowed)).map(Number) }))
      toast('ok', t('Saved'))
    } catch (x) {
      fail(x)
    }
    setBusy(false)
  }
  return (
    <Card as="section">
      <CardHeader title={t('Who is told')} lead={owner ? t('One numeric Telegram id on each line. The owner is always included.') : t('Only the platform owner can change these.')} />
      {list.loading ? <Skeleton.List rows={3} /> : !list.data ? <ErrorState error={list.error} onRetry={list.reload} /> : (
        <form className="mon-people" onSubmit={save}>
          <Field label={t('Chats that receive alerts')} error={bad(chats) ? t('Only numbers, one on each line.') : null}>
            <Textarea dir="ltr" rows={3} readOnly={!owner} value={chats} onChange={(e) => setChats(e.target.value)} />
          </Field>
          <Field label={t('People who may use the group bot')} error={bad(allowed) ? t('Only numbers, one on each line.') : null}>
            <Textarea dir="ltr" rows={3} readOnly={!owner} value={allowed} onChange={(e) => setAllowed(e.target.value)} />
          </Field>
          {owner && <Button type="submit" loading={busy} disabled={bad(chats) || bad(allowed)}>{t('Save')}</Button>}
        </form>
      )}
    </Card>
  )
}
