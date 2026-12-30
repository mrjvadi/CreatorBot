import { useT } from '../../../i18n'
import { PageHeader } from '../../../ui'
import { DepositsPanel } from '../Deposits'
import '../../../styles/pages/admin.css'
import '../../../styles/pages/admin-money.css'

export function FinanceDepositsPage() {
  const { t } = useT()
  return (
    <>
      <PageHeader title={t('Deposits')} lead={t('Incoming TON transfers and the request each one matched.')} />
      <DepositsPanel />
    </>
  )
}
