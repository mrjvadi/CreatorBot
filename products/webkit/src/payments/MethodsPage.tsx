// «Payment methods»: what customers may pay with, in the owner's order. With
// `kind` it is that method's own page.
import type { Call } from '../api'
import { useT } from '../i18n'
import { Link, navigate } from '../lib'
import { Notice, PageHead, Skeleton } from '../ui'
import { createPayApi, type Kind, type Overview, type PayApi, type PayPerms } from './api'
import { MethodList } from './MethodList'
import { MethodView } from './MethodView'
import { useOverview } from './useMethods'
import './pay.css'

export type MethodsPageProps = {
  call: Call
  perms: PayPerms
  /** The method of the route's parameter; absent: the list. */
  kind?: string
  /** Hash path the list is at; a method is at `${path}/${kind}`. */
  path?: string
  /** Where the product's feature switches are. */
  featuresPath?: string
  /** Currency of the bot's prices (minimum, maximum, card caps). */
  currency?: string
  /** Where the API is mounted. */
  base?: string
}

export function MethodsPage({ call, perms, kind, path = '/payment-methods', featuresPath = '/features', currency = 'IRT', base }: MethodsPageProps) {
  const { t } = useT()
  const api = createPayApi(call, base)
  if (!perms.view) return <Notice kind="warn">{t('You may not see this page.')}</Notice>
  return <Loaded api={api} perms={perms} kind={kind} path={path} featuresPath={featuresPath} currency={currency} />
}

type LoadedProps = { api: PayApi; perms: PayPerms; kind?: string; path: string; featuresPath: string; currency: string }

function Loaded({ api, perms, kind, path, featuresPath, currency }: LoadedProps) {
  const { t } = useT()
  const { list, retry, refresh, set } = useOverview(api)
  if (list.state !== 'ok')
    return (
      <>
        <PageHead title={t('Payment methods')} />
        {list.state === 'loading' ? (
          <Skeleton rows={5} />
        ) : (
          <Notice kind="error" retry={retry}>
            {t(list.error)}
          </Notice>
        )}
      </>
    )
  const data = list.data
  const chosen: Kind | undefined = data.kinds.find((k) => k.kind === kind)
  if (chosen) return <MethodView key={chosen.kind} api={api} overview={data} kind={chosen} perms={perms} path={path} featuresPath={featuresPath} currency={currency} refresh={refresh} />
  return (
    <>
      <PageHead title={t('Payment methods')} sub={t('Customers see the methods that are on and ready, in this order.')} />
      <ListNotices data={data} featuresPath={featuresPath} canManage={perms.manage} />
      <MethodList
        api={api}
        overview={data}
        canManage={perms.manage}
        open={(k) => navigate(`${path}/${k}`)}
        refresh={refresh}
        reordered={(methods) => set({ ...data, methods })}
      />
    </>
  )
}

function ListNotices({ data, featuresPath, canManage }: { data: Overview; featuresPath: string; canManage: boolean }) {
  const { t } = useT()
  const online = data.kinds.filter((k) => k.online).map((k) => k.kind)
  const onlineOn = data.methods.some((m) => m.enabled && online.includes(m.kind))
  return (
    <>
      {!canManage && <Notice kind="info">{t('You can look, but only an admin who may change settings can edit these.')}</Notice>}
      {!data.switches.pay_online && onlineOn && (
        <Notice kind="warn">
          {t('Online gateways are switched off for the whole bot, so none is offered.')} <Link to={featuresPath}>{t('Features')}</Link>
        </Notice>
      )}
      {!data.public_url && (
        <Notice kind="info">
          {t('This bot has no public address, so gateways that need one are not offered.')}
        </Notice>
      )}
    </>
  )
}
