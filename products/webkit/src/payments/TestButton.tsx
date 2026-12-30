// «Test connection»: checks the stored keys; no money moves.
import { useState } from 'react'
import { Loader2, PlugZap } from 'lucide-react'
import { useT } from '../i18n'
import { Notice } from '../ui'
import type { PayApi, TestResult } from './api'
import { payError } from './errors'

export function TestButton({ api, kind, saved }: { api: PayApi; kind: string; saved: boolean }) {
  const { t } = useT()
  const [busy, setBusy] = useState(false)
  const [result, setResult] = useState<TestResult | { error: string } | null>(null)
  async function run() {
    setBusy(true)
    setResult(null)
    try {
      setResult(await api.test(kind))
    } catch (e) {
      setResult({ error: payError(e, t, 'settings') })
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className="pay-test">
      <button type="button" className="secondary" disabled={busy || !saved} onClick={() => void run()}>
        {busy ? <Loader2 className="spin" aria-hidden /> : <PlugZap aria-hidden />} {t('Test connection')}
      </button>
      <span className="hint">{saved ? t('Checks the saved keys. No money moves.') : t('Save the settings first.')}</span>
      {result && 'error' in result && <Notice kind="error">{result.error}</Notice>}
      {result && 'ok' in result && (
        <Notice kind={result.ok ? 'ok' : 'error'}>
          {result.ok ? t('The gateway accepted the keys.') : result.message ? t('The gateway refused: {reason}', { reason: result.message }) : t('The gateway could not be reached or refused the keys.')}
        </Notice>
      )}
    </div>
  )
}
