import { aiApi, type BotAI } from '../../aiApi'
import { ErrorState, Skeleton } from '../../ui'
import { BotAIMoney } from './BotAIMoney'
import { BotAISwitch } from './BotAISwitch'
import { NotRunning } from './NotRunning'
import { useAILoad } from './useAILoad'
import '../../styles/pages/ai.css'

// BotAIPane is the AI tab of one bot: the switch with its price, the owner's
// daily limit and what it has cost.
export function BotAIPane({ id }: { id: string }) {
  const [status, reload, set] = useAILoad<BotAI>(() => aiApi.botStatus(id), [id])
  // After a refused switch: read the state again without taking the card (and
  // its message) off the screen.
  const refresh = () => void aiApi.botStatus(id).then(set, () => {})
  if (status.state === 'loading') return <Skeleton.List rows={4} />
  if (status.state === 'off') return <NotRunning onRetry={reload} />
  if (status.state === 'error') return <ErrorState error={status.error} onRetry={reload} />
  return (
    <>
      <BotAISwitch id={id} ai={status.data} onChange={set} onFailed={refresh} />
      <BotAIMoney ai={status.data} />
    </>
  )
}
