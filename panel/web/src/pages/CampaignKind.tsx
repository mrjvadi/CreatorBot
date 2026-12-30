import { useEffect, useState } from 'react'
import { Eye, ImagePlus, Plus, Trash2, UserPlus } from 'lucide-react'
import type { Campaign, CampaignKind, Creative, Money } from '../api'
import { useT } from '../i18n'
import { n } from '../lib'
import { Button, Field, FilePicker, IconButton, MoneyText, StatusChip, TextInput, Textarea } from '../ui'

// What a campaign sells (a member joining, or one person seeing a banner), and
// the banner itself.

export const MAX_CAPTION = 1024
export const MAX_BUTTONS = 3
// Equal to adsv1.MaxCreativeBytes (platform-contracts/ads/v1); the hub cap follows it.
export const MAX_PHOTO = 700 * 1024

function validAmount(value?: Money): value is Money {
  return !!value?.asset && Number.isSafeInteger(value.minor) && value.minor >= 0
}

export function hasBudget(c: Campaign) {
  return [c.budget, c.spent, c.refunded].every(value => validAmount(value) && value.asset === c.budget.asset)
}

/** The price of a hundred units, members or views. */
export function CampaignPrice({ price }: { price?: Campaign['price_per_100'] }) {
  const { t } = useT()
  if (!validAmount(price)) {
    return <span>{t('Unavailable')}</span>
  }
  return <MoneyText minor={price.minor} asset={price.asset} />
}

export const kindOf = (c: Pick<Campaign, 'kind'>): CampaignKind => c.kind ?? 'join'

export function KindChip({ kind }: { kind: CampaignKind }) {
  const { t } = useT()
  return kind === 'view' ? (
    <StatusChip tone="info" icon={Eye}>{t('Banner views')}</StatusChip>
  ) : (
    <StatusChip tone="neutral" icon={UserPlus}>{t('Joins')}</StatusChip>
  )
}

export function KindPicker({ value, onChange }: { value: CampaignKind; onChange: (k: CampaignKind) => void }) {
  const { t } = useT()
  const opts: [CampaignKind, string, string][] = [
    ['join', t('Joins'), t('Pay for each member who joins your channel and stays.')],
    ['view', t('Banner views'), t('Pay for each person who sees your banner, once per person.')],
  ]
  return (
    <fieldset className="kind-pick">
      <legend className="field-label">{t('Campaign type')}</legend>
      <div className="kind-opts">
        {opts.map(([k, label, hint]) => (
          <button key={k} type="button" className={'kind-opt' + (value === k ? ' on' : '')} aria-pressed={value === k} onClick={() => onChange(k)}>
            <strong>{label}</strong>
            <span>{hint}</span>
          </button>
        ))}
      </div>
    </fieldset>
  )
}

export type CreativeDraft = { text: string; buttons: { text: string; url: string }[]; photo: File | null }
export const emptyCreative: CreativeDraft = { text: '', buttons: [], photo: null }

const okUrl = (u: string) => /^https:\/\/\S+$/i.test(u.trim())

/** Errors a draft has, keyed by field; empty when it can be sent. */
export function creativeErrors(d: CreativeDraft, t: (s: string, p?: Record<string, string | number>) => string): Record<string, string> {
  const e: Record<string, string> = {}
  if (!d.text.trim() && !d.photo) e.text = t('Write the banner text or add a picture.')
  if ([...d.text].length > MAX_CAPTION) e.text = t('The text is too long.')
  if (d.photo && !/^image\/(jpeg|png)$/.test(d.photo.type)) e.photo = t('Use a JPEG or PNG picture.')
  else if (d.photo && d.photo.size > MAX_PHOTO) e.photo = t('The picture must be under {kb} KB.', { kb: n(MAX_PHOTO / 1024) })
  if (d.buttons.some((b) => !b.text.trim() || !okUrl(b.url))) e.buttons = t('Each button needs a label and a link starting with https://.')
  return e
}

/** The draft as the API takes it (the picture is read as base64 by the caller). */
export function creativeBody(d: CreativeDraft): Creative {
  return { text: d.text.trim(), buttons: d.buttons.map((b) => [{ text: b.text.trim(), url: b.url.trim() }]) }
}

export function readBase64(f: File): Promise<string> {
  return new Promise((ok, no) => {
    const r = new FileReader()
    r.onload = () => ok(String(r.result).split(',')[1] ?? '')
    r.onerror = () => no(r.error)
    r.readAsDataURL(f)
  })
}

export function CreativeFields({ draft, onChange, errors }: { draft: CreativeDraft; onChange: (d: CreativeDraft) => void; errors: Record<string, string> }) {
  const { t } = useT()
  const left = MAX_CAPTION - [...draft.text].length
  return (
    <div className="kind-creative">
      <div className="kind-fields">
        <Field label={t('Banner text')} error={errors.text} hint={t('{n} characters left', { n: n(left) })}>
          <Textarea rows={4} value={draft.text} onChange={(e) => onChange({ ...draft, text: e.target.value })} />
        </Field>
        <Field label={t('Picture')} optional error={errors.photo} hint={t('JPEG or PNG, up to {kb} KB.', { kb: n(MAX_PHOTO / 1024) })}>
          <FilePicker accept="image/jpeg,image/png" file={draft.photo} onChange={(photo) => onChange({ ...draft, photo })} />
        </Field>
        <div className="stack-sm">
          {draft.buttons.map((b, i) => (
            <div className="kind-btn" key={i}>
              <TextInput aria-label={t('Button {n} label', { n: i + 1 })} placeholder={t('Button label')} value={b.text} onChange={(e) => onChange({ ...draft, buttons: draft.buttons.map((x, j) => (j === i ? { ...x, text: e.target.value } : x)) })} />
              <TextInput ltr aria-label={t('Button {n} link', { n: i + 1 })} placeholder="https://" value={b.url} onChange={(e) => onChange({ ...draft, buttons: draft.buttons.map((x, j) => (j === i ? { ...x, url: e.target.value } : x)) })} />
              <IconButton icon={Trash2} variant="danger" label={t('Remove button {n}', { n: i + 1 })} onClick={() => onChange({ ...draft, buttons: draft.buttons.filter((_, j) => j !== i) })} />
            </div>
          ))}
          {errors.buttons && <p className="field-error" role="alert">{errors.buttons}</p>}
          {draft.buttons.length < MAX_BUTTONS && (
            <div>
              <Button variant="secondary" size="sm" icon={Plus} onClick={() => onChange({ ...draft, buttons: [...draft.buttons, { text: '', url: '' }] })}>{t('Add a button')}</Button>
            </div>
          )}
        </div>
      </div>
      <CreativePreview draft={draft} />
    </div>
  )
}

/** The banner as a user sees it in the chat. */
export function CreativePreview({ draft }: { draft: Pick<CreativeDraft, 'text' | 'buttons' | 'photo'> }) {
  const { t } = useT()
  const url = useObjectUrl(draft.photo)
  return (
    <figure className="kind-prev" aria-label={t('Preview')}>
      <figcaption className="muted small">{t('Preview')}</figcaption>
      <div className="kind-bubble">
        {url ? <img src={url} alt="" /> : draft.photo ? null : <ImagePlus className="kind-noimg" aria-hidden />}
        <p>{draft.text || t('Your banner text appears here.')}</p>
      </div>
      {draft.buttons.filter((b) => b.text.trim()).map((b, i) => <span className="kind-pbtn" key={i}>{b.text}</span>)}
    </figure>
  )
}

/** A stored banner on a campaign card, by its public address. */
export function StoredCreative({ c }: { c: Campaign }) {
  const { t } = useT()
  const cr = c.creative
  if (!cr) return null
  return (
    <figure className="kind-prev kind-stored" aria-label={t('Banner')}>
      <div className="kind-bubble">
        {cr.photo_sha && <img src={`/m/ads/${cr.photo_sha}.jpg`} alt="" loading="lazy" />}
        <p>{cr.text}</p>
      </div>
      {(cr.buttons ?? []).flat().map((b, i) => <span className="kind-pbtn" key={i}>{b.text}</span>)}
    </figure>
  )
}

function useObjectUrl(f: File | null): string | null {
  const [u, setU] = useState<string | null>(null)
  useEffect(() => {
    if (!f || !/^image\/(jpeg|png)$/.test(f.type)) {
      setU(null)
      return
    }
    const x = URL.createObjectURL(f)
    setU(x)
    return () => URL.revokeObjectURL(x)
  }, [f])
  return u
}
