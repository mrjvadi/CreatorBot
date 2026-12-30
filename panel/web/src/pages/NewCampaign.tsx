import { useMemo, useState } from 'react'
import { Megaphone } from 'lucide-react'
import { api, type CampaignKind, type NewCampaignBody } from '../api'
import { useT } from '../i18n'
import { n, toMinor } from '../lib'
import { Button, Field, Notice, Switch, TextInput } from '../ui'
import { CreativeFields, KindPicker, creativeBody, creativeErrors, emptyCreative, readBase64, type CreativeDraft } from './CampaignKind'
import { useApiError } from './customer'

// The advertiser's form. A key is minted per form open, so a double click or a
// retried request makes one campaign and one charge.

export function NewCampaign({ asset, balance, onDone, onCancel }: { asset: string; balance: number | null; onDone: (id: number) => void; onCancel: () => void }) {
  const { t, tn } = useT()
  const errText = useApiError()
  const key = useMemo(() => crypto.randomUUID(), [])
  const [kind, setKind] = useState<CampaignKind>('join')
  const [title, setTitle] = useState('')
  const [chat, setChat] = useState('')
  const [price, setPrice] = useState('')
  const [publishers, setPublishers] = useState(false)
  const [hours, setHours] = useState('24')
  const [creative, setCreative] = useState<CreativeDraft>(emptyCreative)
  const [touched, setTouched] = useState(false)
  const [busy, setBusy] = useState(false)
  const [formErr, setFormErr] = useState('')
  const minor = toMinor(price)
  const chatID = Number(chat.replace(/[^-\d]/g, ''))
  const join = kind === 'join'
  const cErrs = !join && touched ? creativeErrors(creative, t) : {}
  const errs = {
    title: touched && !title.trim() ? t('Write the title.') : null,
    chat: touched && join && !chatID ? t('Enter the channel’s numeric id.') : null,
    price: touched && minor === null ? t('Enter a positive number with at most 9 decimal places.') : null,
  }
  const hoursN = Number(hours)
  const hoursBad = join && publishers && (!Number.isInteger(hoursN) || hoursN < 1 || hoursN > 168)
  const estimate = minor && balance ? Math.floor((balance / minor) * 100) : null

  async function submit() {
    setTouched(true)
    const bad = hoursBad || !title.trim() || minor === null || (join ? !chatID : Object.keys(creativeErrors(creative, t)).length > 0)
    if (bad || minor === null) return
    setBusy(true)
    setFormErr('')
    try {
      const body: NewCampaignBody = { kind, chat_id: join ? chatID : 0, title: title.trim(), price_per_100: { asset, minor }, key }
      if (join && publishers) {
        body.publishers = true
        body.post_hours = hoursN
      }
      if (!join) {
        body.creative = creativeBody(creative)
        if (creative.photo) body.photo = await readBase64(creative.photo)
      }
      onDone((await api.ads.create(body)).id)
    } catch (e) {
      setFormErr(errText(e))
    } finally {
      setBusy(false)
    }
  }
  const unit = join ? t('members') : t('views')
  return (
    <form className="card ad-form" noValidate onSubmit={(e) => { e.preventDefault(); void submit() }}>
      <h2>{t('New campaign')}</h2>
      <KindPicker value={kind} onChange={setKind} />
      <Field label={join ? t('Channel title') : t('Campaign name')} error={errs.title}>
        <TextInput value={title} onChange={(e) => setTitle(e.target.value)} />
      </Field>
      {join ? (
        <>
          <Field label={t('Channel numeric id')} error={errs.chat} hint={t('Forward a post from the channel to @userinfobot and it tells you the id. The platform’s member bot must be an admin of the channel.')}>
            <TextInput ltr inputMode="numeric" value={chat} onChange={(e) => setChat(e.target.value)} placeholder="-1001234567890" />
          </Field>
          <Notice tone="info">{t('The member bot makes the join link itself, one for every bot that shows your campaign. Only someone who joins through it is counted.')}</Notice>
        </>
      ) : (
        <CreativeFields draft={creative} onChange={setCreative} errors={cErrs} />
      )}
      <Field label={t('Price per 100 {unit} ({asset})', { unit, asset })} error={errs.price} hint={estimate !== null && estimate > 0 ? tn('With your balance you get about {n} {unit}.', 'With your balance you get about {n} {unit}.', Math.round(estimate), { n: n(estimate), unit }) : undefined}>
        <TextInput ltr inputMode="decimal" value={price} onChange={(e) => setPrice(e.target.value)} placeholder="5" />
      </Field>
      {join && (
        <div className="pub-offer">
          <Switch checked={publishers} onChange={setPublishers} label={t('Show in channels and groups')} hint={t('Owners of channels and groups post your campaign too. You pay only for members who join and stay.')} />
          {publishers && (
            <Field label={t('How long each post stays (hours)')} hint={t('From 1 to 168 hours (one week).')} error={touched && hoursBad ? t('A whole number from 1 to 168') : undefined}>
              <TextInput ltr inputMode="numeric" value={hours} onChange={(e) => setHours(e.target.value)} className="w-sm" />
            </Field>
          )}
        </div>
      )}
      {formErr && <Notice tone="error">{formErr}</Notice>}
      <div className="actions">
        <Button variant="secondary" onClick={onCancel} disabled={busy}>{t('Cancel')}</Button>
        <Button type="submit" loading={busy} icon={Megaphone}>{t('Send for review')}</Button>
      </div>
    </form>
  )
}
