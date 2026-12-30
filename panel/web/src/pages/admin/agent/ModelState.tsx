import type { AgentStatus } from '../../../agentApi'
import { useT } from '../../../i18n'
import { Link, when } from '../../../lib'
import { Notice } from '../../../ui'
import { AGENT } from './route'

// Says when the agent cannot think: the quota is used up, or no answer comes.
export function ModelState({ status }: { status: AgentStatus }) {
  const { t } = useT()
  const since = status.model_limited_since
  const silent = !since && !!status.model.checked_at && !status.model.ok
  if (!since && !silent) return null
  return (
    <Notice tone={since ? 'warn' : 'error'} action={<Link to={`${AGENT}/providers`}>{t('Open AI services')}</Link>}>
      {since
        ? t('The AI service has refused since {time}: its usage limit is reached. Only what needs no AI is answered, such as memory, sums and prices.', { time: when(since, 'relative') })
        : t('The AI service is not answering.')}
    </Notice>
  )
}
