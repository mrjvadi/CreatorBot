import { Copy, Forward, Package, Type, type LucideIcon } from 'lucide-react'
import { useT } from '@kit/i18n'
import type { Kind } from './types'

const KINDS: Record<Kind, { label: string; icon: LucideIcon; explain: string }> = {
  text: { label: 'Plain text', icon: Type, explain: 'Text only, with an optional button.' },
  copy: { label: 'Copy a message', icon: Copy, explain: 'Any message (photo, video, file, text…) is copied to everyone without a “forwarded from” label.' },
  forward: { label: 'Forward a message', icon: Forward, explain: 'Any message is forwarded to everyone, with its source shown.' },
  code: { label: 'A code', icon: Package, explain: 'The files of one of your codes are sent to everyone.' },
}

export function Kinds({ offered, value, onPick }: { offered: Kind[]; value: Kind; onPick: (k: Kind) => void }) {
  const { t } = useT()
  return (
    <>
      <div className="bc-kind-label" id="bc-kind-label">{t('What to send')}</div>
      <div className="bc-kinds" role="radiogroup" aria-labelledby="bc-kind-label">
        {offered.map((k) => {
          const { icon: Icon, label } = KINDS[k]
          return (
            <button key={k} type="button" role="radio" aria-checked={value === k} className="bc-kind" onClick={() => onPick(k)}>
              <Icon aria-hidden /> {t(label)}
            </button>
          )
        })}
      </div>
      <p className="bc-explain">{t(KINDS[value].explain)}</p>
    </>
  )
}
