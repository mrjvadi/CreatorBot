import { Bot } from 'lucide-react'
import { useT } from '@kit/i18n'
import { Card, CardContent, CardDescription, CardGrid, CardHeader, CardTitle, DetailList, DetailRow, PageHead } from '@kit/ui'
import { useMe } from '../../App'

export function DashboardPage() {
  const { t } = useT()
  const me = useMe()
  return (
    <div className="page-stack">
      <PageHead title={t('Dashboard')} sub={'@' + me.bot_username} />
      <CardGrid>
        <Card>
          <CardHeader>
            <div>
              <CardTitle>
                <Bot aria-hidden /> {t('Bot')}
              </CardTitle>
              <CardDescription>{t('What this panel manages.')}</CardDescription>
            </div>
          </CardHeader>
          <CardContent>
            <DetailList>
              <DetailRow label={t('Username')}>
                <bdi dir="ltr">@{me.bot_username}</bdi>
              </DetailRow>
            </DetailList>
          </CardContent>
        </Card>
      </CardGrid>
    </div>
  )
}
