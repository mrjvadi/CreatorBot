// The owner's switch of discount codes (products/kit/features).
import type { Call } from '../api'
import { useT } from '../i18n'
import { Notice, Switch } from '../ui'
import { useFeatures } from '../features/useFeatures'

export function FeatureSwitch({ call, feature }: { call: Call; feature: string }) {
  const { t } = useT()
  const { list, reload, busy, errors, change } = useFeatures(call)
  if (list.state === 'loading') return null
  if (list.state === 'error') return <Notice kind="error" retry={reload}>{t(list.error)}</Notice>
  const f = list.data.find((x) => x.key === feature)
  if (!f) return null
  return (
    <section className="card">
      <Switch label={f.fa} hint={f.help_fa} checked={f.on} disabled={busy[f.key]} onChange={(on) => void change(f.key, on)} />
      {errors[f.key] && <p className="field-error" role="alert">{t(errors[f.key] ?? '')}</p>}
    </section>
  )
}
