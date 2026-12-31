// «قابلیت‌ها»: every switchable capability of a bot, grouped, searchable.

import { useState } from 'react'
import { Loader2, Search, ToggleLeft } from 'lucide-react'
import type { Call } from '../api'
import { useT } from '../i18n'
import { Badge, Card, CardContent, CardGrid, Confirm, Empty, Notice, PageHead, Skeleton, Switch } from '../ui'
import type { Feature } from './api'
import { blocker, depth, grouped } from './groups'
import { useFeatures } from './useFeatures'
import './features.css'

export function FeaturesPage({ call }: { call: Call }) {
  const { t } = useT()
  const { list, reload, busy, errors, change } = useFeatures(call)
  const [query, setQuery] = useState('')
  const [asking, setAsking] = useState<Feature>()
  const groups = list.state === 'ok' ? grouped(list.data, query) : []
  const all = list.state === 'ok' ? list.data : []
  const flip = (f: Feature, on: boolean) => (!on && f.warn ? setAsking(f) : void change(f.key, on))
  return (
    <div className="features">
      <PageHead title={t('Features')} sub={t('Switching one off deletes nothing; switching it on brings it back.')} />
      {list.state === 'loading' && <Skeleton rows={4} />}
      {list.state === 'error' && (
        <Notice kind="error" retry={reload}>
          {t(list.error)}
        </Notice>
      )}
      {list.state === 'ok' && (
        <>
          <div className="search">
            <Search aria-hidden />
            <input type="search" value={query} onChange={(e) => setQuery(e.target.value)} placeholder={t('Search the features')} aria-label={t('Search the features')} />
          </div>
          {groups.length === 0 && <Empty title={list.data.length === 0 ? t('This bot has no switchable feature') : t('Nothing found')} icon={ToggleLeft} />}
          {groups.map((g) => (
            <section key={g.group} aria-label={g.group}>
              <h2>{g.group}</h2>
              <CardGrid>
                {g.items.map((f) => {
                  const off = blocker(all, f)
                  return (
                  <Card key={f.key} className="feature-row" data-depth={depth(all, f)}>
                    <CardContent>
                    <Switch label={f.fa} hint={f.help_fa} checked={f.on} disabled={busy[f.key] || Boolean(off)} onChange={(on) => flip(f, on)} />
                    <Badge variant={f.on && !off ? 'default' : 'secondary'}>{t(f.on && !off ? 'On' : 'Off')}</Badge>
                    {off && <p className="feature-state">{t('Off while «{name}» is off', { name: off.fa })}</p>}
                    {busy[f.key] && (
                      <p className="feature-state" role="status">
                        <Loader2 className="spin" aria-hidden /> {t('Saving…')}
                      </p>
                    )}
                    {errors[f.key] && (
                      <p className="feature-state field-error" role="alert">
                        {t(errors[f.key] ?? '')}
                      </p>
                    )}
                    </CardContent>
                  </Card>
                  )
                })}
              </CardGrid>
            </section>
          ))}
        </>
      )}
      <Confirm
        open={Boolean(asking)}
        title={asking ? t('Switch «{name}» off?', { name: asking.fa }) : ''}
        body={asking?.warn}
        confirmLabel={t('Switch off')}
        onClose={() => setAsking(undefined)}
        onConfirm={() => {
          if (asking) void change(asking.key, false)
          setAsking(undefined)
        }}
      />
    </div>
  )
}
