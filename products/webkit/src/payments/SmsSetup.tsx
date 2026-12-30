// Confirming card payments by the bank's SMS: the switch, the keys, the address
// to give the forwarding app and the steps.
import { KeyRound } from 'lucide-react'
import { useT } from '../i18n'
import { Link } from '../lib'
import { CopyButton, Notice } from '../ui'
import { DriverFields, type FieldsProps } from './DriverFields'
import { randomKey } from './key'

const KEY = 'forapp_key'
const SWITCH = 'sms'

export function SmsSetup({ switchOn, featuresPath, ...fields }: FieldsProps & { switchOn: boolean; featuresPath: string }) {
  const { t } = useT()
  const { method, draft, change } = fields
  const typed = draft.values[KEY] ?? ''
  const url = method?.deposit_url ?? ''
  const make = () => change({ ...draft, values: { ...draft.values, [KEY]: randomKey() }, clear: draft.clear.filter((c) => c !== KEY) })
  return (
    <fieldset className="pay-group">
      <legend>{t('Confirm by bank SMS')}</legend>
      {!switchOn && (
        <Notice kind="warn">
          {t('This is switched off for the whole bot; receipts are checked by hand.')} <Link to={featuresPath}>{t('Features')}</Link>
        </Notice>
      )}
      <p className="muted small">{t('A phone that receives the bank SMS sends it to the bot, and the exact amount confirms the payment by itself.')}</p>
      <DriverFields {...fields} fields={fields.fields.filter((f) => f.name === SWITCH)} />
      <details className="pay-how">
        <summary>{t('How to set it up')}</summary>
        <ol className="pay-steps">
          <li>{t('Install ForApp on the phone that receives the bank SMS.')}</li>
          <li>{t('Make a key below, copy it and save this page.')}</li>
          <li>{t('In ForApp, put the address below, and the key as X-API-Key.')}</li>
          <li>{t('Switch on «Confirm by bank SMS» here and save.')}</li>
        </ol>
      </details>
      {url ? (
        <div className="field">
          <span className="field-label">{t('Address for ForApp')}</span>
          <div className="linkbox">
            <span className="url">{url}</span>
            <CopyButton text={url} label={t('Copy the address')} />
          </div>
        </div>
      ) : (
        <Notice kind="info">{t('The address appears after you save the method, if the bot has a public address.')}</Notice>
      )}
      <div className="btn-row pay-keytools">
        <button type="button" className="secondary" onClick={make}>
          <KeyRound aria-hidden /> {t('Make a new key')}
        </button>
        {typed && <CopyButton text={typed} label={t('Copy the key')} />}
      </div>
      {typed && <p className="hint">{t('Copy it now: after saving, the key is not shown again.')}</p>}
      <DriverFields {...fields} fields={fields.fields.filter((f) => f.name !== SWITCH)} />
    </fieldset>
  )
}
