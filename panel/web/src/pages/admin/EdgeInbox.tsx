import type { EdgeInbox } from '../../edgesApi'
import { useT } from '../../i18n'
import { n } from '../../lib'
import { DateText } from '../../ui'

// The payment calls an edge keeps while a bot does not answer. An edge that is
// too old to keep any says nothing, and nothing is shown.
export function InboxFacts({ inbox }: { inbox?: EdgeInbox }) {
  const { t } = useT()
  if (!inbox) return null
  return (
    <>
      <div>
        <dt>{t('Payment calls waiting')}</dt>
        <dd>{n(inbox.waiting)}</dd>
      </div>
      {inbox.waiting > 0 && inbox.oldest && (
        <div>
          <dt>{t('Oldest waiting')}</dt>
          <dd>
            <DateText iso={inbox.oldest} style="relative" />
            {inbox.oldest_host && <> · <bdi dir="ltr">{inbox.oldest_host}</bdi></>}
          </dd>
        </div>
      )}
      <div>
        <dt>{t('Delivered later')}</dt>
        <dd>{n(inbox.delivered)}</dd>
      </div>
      <div>
        <dt>{t('Given up')}</dt>
        <dd>
          {n(inbox.given_up)}
          {inbox.given_up > 0 && inbox.last_given_up && (
            <> · <DateText iso={inbox.last_given_up} style="relative" /> · <bdi dir="ltr">{inbox.last_given_up_host}</bdi></>
          )}
        </dd>
      </div>
    </>
  )
}
