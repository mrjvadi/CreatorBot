import { useState, type FormEvent } from 'react'
import { adminBaseProg, type ApiOffer } from '../../../api'
import { useT } from '../../../i18n'
import { describe, exactAmount, toMinor } from '../../../lib'
import { Button, Field, Notice, TextInput } from '../../../ui'

export function OfferEditor({ service, offer }: { service: string; offer?: ApiOffer | null }) {
  const { t } = useT()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [saved, setSaved] = useState(false)
  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const amount = String(form.get('price') ?? '').trim()
    const price = /^0(?:[.٫]0+)?$/.test(amount.replaceAll('۰', '0')) ? 0 : toMinor(amount)
    setSaved(false)
    if (price === null) {
      setError(t('Enter the price in TON.'))
      return
    }
    setBusy(true)
    setError('')
    try {
      await adminBaseProg.saveOffer(service, {
        price_minor_per_1000: price, requests_per_minute: Number(form.get('limit')),
        base_url: String(form.get('origin') ?? ''),
      })
      setSaved(true)
    } catch (e) {
      setError(describe(e))
    } finally {
      setBusy(false)
    }
  }
  return <details className="bp-more">
    <summary>{t('Price and request limit')}</summary>
    <form className="stack-sm" onSubmit={(event) => void save(event)}>
      <p className="muted small">{t('Draft price list for offering the API')}</p>
      <Field label={t('Price per 1000 requests (TON)')} required>
        <TextInput name="price" inputMode="decimal" dir="ltr" required defaultValue={offer ? exactAmount(offer.price_minor_per_1000) : ''} />
      </Field>
      <Field label={t('Most requests per minute')} required>
        <TextInput name="limit" type="number" min={1} max={100000} required defaultValue={offer?.requests_per_minute} />
      </Field>
      <Field label={t('HTTPS base address')} required>
        <TextInput name="origin" type="url" dir="ltr" required defaultValue={offer?.base_url} />
      </Field>
      {error && <Notice tone="error">{error}</Notice>}
      {saved && <Notice tone="ok">{t('Settings saved.')}</Notice>}
      <Button type="submit" loading={busy}>{t('Save price list')}</Button>
    </form>
  </details>
}
