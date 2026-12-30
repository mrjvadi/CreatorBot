import { useState } from 'react'
import type { Adapted } from '../../../agentGroupsApi'
import { useT } from '../../../i18n'
import { when } from '../../../lib'
import { Button, Card, CardHeader, Confirm } from '../../../ui'
import type { GroupState } from './useGroup'

// The fixed words the service's form may hold.
const WORDS: Record<string, string> = {
  fa: 'Persian', en: 'English', mixed: 'Persian and English',
  casual: 'Casual', formal: 'Formal', playful: 'Playful', technical: 'Technical',
  short: 'Short answers', normal: 'Medium length', long: 'Long answers',
}

export function GroupLearned({ state, adapted }: { state: GroupState; adapted: Adapted | null }) {
  const { t } = useT()
  const [asking, setAsking] = useState(false)
  const forget = async () => {
    await state.act({ reset_adapted: true })
    setAsking(false)
  }
  const word = (w: string) => t(WORDS[w] ?? w)
  return (
    <Card as="section">
      <CardHeader title={t('What it learned about this group')}
        action={adapted && <Button size="sm" variant="secondary" onClick={() => setAsking(true)}>{t('Forget it')}</Button>} />
      {!adapted && <p className="agn-sub">{t('Nothing has been learned yet.')}</p>}
      {adapted && (
        <dl className="agn-facts">
          <div><dt>{t('Usual language')}</dt><dd>{word(adapted.language)}</dd></div>
          <div><dt>{t('Tone')}</dt><dd>{word(adapted.tone)}</dd></div>
          <div><dt>{t('Answer length')}</dt><dd>{word(adapted.length)}</dd></div>
          <div><dt>{t('Topics')}</dt><dd dir="auto">{adapted.topics.join('، ') || '—'}</dd></div>
          <div><dt>{t('Updated')}</dt><dd>{when(adapted.updated_at, 'relative')}</dd></div>
        </dl>
      )}
      <Confirm
        open={asking}
        title={t('Forget what was learned?')}
        consequence={t('It starts from the group’s settings again and may learn anew.')}
        confirmLabel={t('Forget it')}
        busy={state.busy}
        onConfirm={() => void forget()}
        onClose={() => setAsking(false)}
      />
    </Card>
  )
}
