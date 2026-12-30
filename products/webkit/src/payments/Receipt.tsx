// The receipt the customer sent: the picture, or where to see it.
import { useState } from 'react'
import { ExternalLink, ImageOff } from 'lucide-react'
import { useT } from '../i18n'
import type { Payment } from './api'

export function Receipt({ payment, src }: { payment: Payment; src: string | undefined }) {
  const { t } = useT()
  const [broken, setBroken] = useState(false)
  if (!payment.receipt_file_id) return null
  return (
    <section>
      <h3>{t('Receipt')}</h3>
      {!src && <p className="muted small">{t('The picture is in the bot’s message to the admins.')}</p>}
      {src && payment.receipt_kind === 'photo' && !broken && (
        <a href={src} target="_blank" rel="noreferrer" className="pay-receipt">
          <img src={src} alt={t('Receipt of payment {code}', { code: payment.code })} onError={() => setBroken(true)} />
        </a>
      )}
      {src && broken && (
        <p className="muted small pay-broken">
          <ImageOff aria-hidden size={16} /> {t('The picture could not be loaded.')}
        </p>
      )}
      {src && payment.receipt_kind === 'document' && (
        <a className="btn secondary" href={src} target="_blank" rel="noreferrer">
          <ExternalLink aria-hidden /> {t('Open the receipt file')}
        </a>
      )}
    </section>
  )
}
