// One method: its switch and state, settings, cards and allow/block list.
import type { Kind, Overview, PayApi, PayPerms } from './api'
import { useT } from '../i18n'
import { Link, navigate } from '../lib'
import { CopyButton, Notice, PageHead, Switch } from '../ui'
import { AccessSection } from './AccessSection'
import { CardsSection } from './CardsSection'
import { MethodForm } from './MethodForm'
import { StateLine } from './StateLine'
import { TestButton } from './TestButton'
import { useMethodActions } from './useMethods'

type Props = { api: PayApi; overview: Overview; kind: Kind; perms: PayPerms; path: string; featuresPath: string; currency: string; refresh: () => Promise<void> }

export function MethodView({ api, overview, kind, perms, path, featuresPath, currency, refresh }: Props) {
  const { t } = useT()
  const act = useMethodActions(api, refresh)
  const method = overview.methods.find((m) => m.kind === kind.kind)
  const name = method?.label || kind.label
  const mustFill = !method && kind.fields.some((f) => f.required)
  return (
    <div className="pay-narrow page-stack">
      <PageHead title={name} sub={kind.note} back={{ to: path, label: t('Payment methods') }} />
      <section className="card">
        <Switch
          label={t('Offer to customers')}
          hint={mustFill ? t('Fill in the settings and save first.') : undefined}
          checked={method?.enabled ?? false}
          disabled={!perms.manage || mustFill || act.busy !== ''}
          onChange={(on) => void act.toggle(kind.kind, method, on)}
        />
        <StateLine kind={kind} method={method} />
        {kind.unproven && kind.warning && <Notice kind="warn">{kind.warning}</Notice>}
        {kind.online && !overview.switches.pay_online && (
          <Notice kind="warn">
            {t('Online gateways are switched off for the whole bot, so none is offered.')} <Link to={featuresPath}>{t('Features')}</Link>
          </Notice>
        )}
        {kind.public_address && !overview.public_url && <Notice kind="warn">{t('This gateway needs a public address, and this bot has none.')}</Notice>}
        {kind.can_test && perms.manage && <TestButton api={api} kind={kind.kind} saved={!!method} />}
        {kind.online && method?.webhook_url && <Address url={method.webhook_url} />}
        {kind.docs && (
          <p className="small">
            <a href={kind.docs} target="_blank" rel="noreferrer noopener">
              {t('The gateway’s own guide')}
            </a>
          </p>
        )}
      </section>
      {kind.kind === 'card' && <CardsSection api={api} cards={overview.cards} exists={!!method} canManage={perms.manage} currency={currency} refresh={refresh} />}
      <MethodForm api={api} kind={kind} method={method} switches={overview.switches} currency={currency} canManage={perms.manage} featuresPath={featuresPath} saved={refresh} />
      {method && <AccessSection api={api} kind={kind.kind} canManage={perms.manage} />}
      <button type="button" className="ghost pay-back" onClick={() => navigate(path)}>
        {t('Back to all methods')}
      </button>
    </div>
  )
}

function Address({ url }: { url: string }) {
  const { t } = useT()
  return (
    <div className="field">
      <span className="field-label">{t('Return address to give the gateway')}</span>
      <div className="linkbox">
        <span className="url">{url}</span>
        <CopyButton text={url} label={t('Copy')} />
      </div>
    </div>
  )
}
