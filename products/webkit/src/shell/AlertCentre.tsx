import { useCallback, useEffect, useRef, useState } from 'react'
import { Bell, BellRing, CheckCircle2, X } from 'lucide-react'
import { useT } from '../i18n'
import { Link, n, useRoute } from '../lib'
import { useDismiss } from './dismiss'
import type { ShellAlert } from './types'

export function AlertCentre({ alerts }: { alerts: ShellAlert[] }) {
  const { t } = useT()
  const [open, setOpen] = useState(false)
  const ref = useRef<HTMLDivElement>(null)
  const close = useCallback(() => setOpen(false), [])
  useDismiss(open, close, ref)
  const route = useRoute()
  useEffect(() => close(), [route, close])
  const need = alerts.filter((a) => a.tone !== 'info').length
  return (
    <div className="pop-wrap" ref={ref}>
      <button type="button" className="tb-btn" aria-haspopup="dialog" aria-expanded={open} onClick={() => setOpen(!open)} title={t('Alerts')} aria-label={need ? t('Alerts: {n} need attention', { n: need }) : t('Alerts')}>
        {need ? <BellRing /> : <Bell />}
        {need > 0 && <span className="dot-badge">{n(need)}</span>}
      </button>
      {open && (
        <>
          <div className="pop-backdrop" onClick={close} />
          <div className="pop-panel" role="dialog" aria-label={t('Alerts')}>
            <div className="pop-head">
              <h2>{t('Alerts')}</h2>
              <button type="button" className="ghost icon" onClick={close} aria-label={t('Close')}>
                <X />
              </button>
            </div>
            {alerts.length === 0 ? (
              <div className="alert-empty">
                <span className="alert-ico ok">
                  <CheckCircle2 />
                </span>
                {t('Everything is in order')}
              </div>
            ) : (
              alerts.map((a) => {
                const Ico = a.icon ?? Bell
                const body = (
                  <>
                    <span className={'alert-ico ' + a.tone}>
                      <Ico />
                    </span>
                    <span className="alert-text">
                      {a.text}
                      {a.sub && <small>{a.sub}</small>}
                    </span>
                  </>
                )
                return a.to ? (
                  <Link key={a.id} to={a.to} className="alert-row">
                    {body}
                  </Link>
                ) : (
                  <div key={a.id} className="alert-row">
                    {body}
                  </div>
                )
              })
            )}
          </div>
        </>
      )}
    </div>
  )
}
