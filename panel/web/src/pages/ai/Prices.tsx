import type { AIPrice } from '../../aiApi'
import { useT } from '../../i18n'
import { money } from '../../lib'

// Prices lists what each model costs the owner now, per million tokens.
export function Prices({ models }: { models: AIPrice[] }) {
  const { t } = useT()
  return (
    <ul className="ai-prices" aria-label={t('Price per million tokens')}>
      {models.map((m) => (
        <li key={m.alias}>
          <bdi dir="ltr" className="mono">{m.alias}</bdi>
          <span><span className="muted">{t('Input')}</span> {money(m.input_nano_per_mtok, 'TON')}</span>
          <span><span className="muted">{t('Output')}</span> {money(m.output_nano_per_mtok, 'TON')}</span>
        </li>
      ))}
    </ul>
  )
}
