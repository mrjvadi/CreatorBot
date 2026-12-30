import { RefreshCw } from 'lucide-react'
import { useT } from '../../../i18n'
import { Button, Card, CardHeader } from '../../../ui'

// Shown when nobody answers the archive's subjects. The steps are the
// operator's list from mediaarchive/README.md, in words.
export function ArchiveDown({ onRetry }: { onRetry: () => void }) {
  const { t } = useT()
  const steps = [
    'Open the account policy in Telegram accounts: add media-archive to the callers, and to write_allow add the central group, every source bot (@name) and every private invite as +code the bots may ask to join',
    'Make the account a member of the central group and of the source channel',
    'Make every uploader bot that opts in a member of the central group',
    'Deploy the mediaarchive service with its keys (database, bus identity, platform signing key, tgagent caller key, group id)',
  ]
  return (
    <Card className="ar-down">
      <CardHeader title={t('The shared archive service is not reachable')} lead={t('It is not deployed yet, or it is not answering. Nothing here is lost; this page shows live data as soon as the service runs.')} />
      <h3 className="ar-h3">{t('What to set up')}</h3>
      <ol className="ar-steps">
        {steps.map((s) => (
          <li key={s}>{t(s)}</li>
        ))}
      </ol>
      <Button variant="secondary" icon={RefreshCw} onClick={onRetry}>
        {t('Check again')}
      </Button>
    </Card>
  )
}
