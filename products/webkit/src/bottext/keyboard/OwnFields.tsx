// What an owner's own button does.

import { useT } from '../../i18n'
import { Field } from '../../ui/form'
import type { Edit, Preview, View } from '../api'
import { TextEditor } from '../TextEditor'
import { TEXT, type OwnDef } from './keys'
import type { Own } from './model'

export const KINDS = [
  { kind: 'link' as const, label: 'Open a link' },
  { kind: 'screen' as const, label: 'Open a screen' },
  { kind: 'text' as const, label: 'Send a message' },
]

type Props = {
  view: View
  own: Own
  preview: Preview | undefined
  reply: boolean
  busy: boolean
  onDef: (change: Partial<OwnDef>) => void
  onEdit: (key: string, e: Edit) => void
}

export function OwnFields({ view, own, preview, reply, busy, onDef, onEdit }: Props) {
  const { t } = useT()
  const key = TEXT + own.id
  return (
    <>
      <Field label={t('What it does')}>
        <select value={own.kind} onChange={(e) => onDef({ kind: e.target.value as OwnDef['kind'] })}>
          {KINDS.filter((k) => (!reply || k.kind !== 'link') && (view.targets.length > 0 || k.kind !== 'screen')).map((k) => <option key={k.kind} value={k.kind}>{t(k.label)}</option>)}
        </select>
      </Field>
      {own.kind === 'link' && (
        <Field label={t('Address (https://…)')} hint={t('An https address or a tg:// one.')}>
          <input dir="ltr" inputMode="url" value={own.url} placeholder="https://t.me/…" onChange={(e) => onDef({ url: e.target.value })} />
        </Field>
      )}
      {own.kind === 'screen' && (
        <Field label={t('Screen it opens')}>
          <select value={own.screen} onChange={(e) => onDef({ screen: e.target.value })}>
            <option value="">{t('Choose…')}</option>
            {view.targets.map((x) => <option key={x.screen} value={x.screen}>{x.title}</option>)}
          </select>
        </Field>
      )}
      {own.kind === 'text' && (
        <TextEditor
          key={key}
          item={{ key, group: '', title: t('The message it sends'), when: '', default: own.text_fallback, value: own.text, max: 4096, required: [], vars: view.own_vars }}
          edit={{ value: own.text, hidden: false }}
          shown={preview?.texts[key]}
          busy={busy}
          embedded
          onEdit={(e) => onEdit(key, e)}
        />
      )}
    </>
  )
}
