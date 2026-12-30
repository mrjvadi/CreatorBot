import { Sparkles } from 'lucide-react'
import { useT } from '../../i18n'
import { Button, Card, EmptyState } from '../../ui'

// NotRunning is the calm answer of every AI screen while aigate is not there.
export function NotRunning({ onRetry }: { onRetry: () => void }) {
  const { t } = useT()
  return (
    <Card>
      <EmptyState icon={Sparkles} title={t('AI is not switched on for the platform yet')} action={<Button variant="secondary" onClick={onRetry}>{t('Try again')}</Button>}>
        {t('Everything else in the panel works as usual.')}
      </EmptyState>
    </Card>
  )
}
