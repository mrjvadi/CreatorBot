// The one emoji picker of the panels: saved, search, by link. A banner builder
// opens it with place="channel" or "bot" and puts the chosen emoji in its text.

import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Info, X } from 'lucide-react'
import type { Call } from '../api'
import { useT } from '../i18n'
import { useLoad } from '../lib/load'
import { Skeleton } from '../ui/feedback'
import { Tabs } from '../ui/page'
import { createEmojiApi, type Emoji, type Place } from './api'
import { LinkTab } from './LinkTab'
import { placeNote } from './places'
import { SavedTab } from './SavedTab'
import { SearchTab } from './SearchTab'
import './emoji.css'

type Tab = 'saved' | 'search' | 'link'

type Props = { call: Call; open: boolean; place?: Place; onPick: (e: Emoji) => void; onClose: () => void }

export function EmojiPicker(props: Props) {
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const d = ref.current
    if (!d) return
    if (props.open && !d.open) d.showModal()
    if (!props.open && d.open) d.close()
  }, [props.open])
  return (
    <dialog ref={ref} className="em-dialog" onClose={props.onClose}>
      {props.open && <Body {...props} />}
    </dialog>
  )
}

function Body({ call, place = 'bot', onPick, onClose }: Props) {
  const { t } = useT()
  const api = useMemo(() => createEmojiApi(call), [call])
  const [library, reload, set] = useLoad(() => api.library(), [api])
  const [tab, setTab] = useState<Tab>('saved')
  const pick = useCallback(
    (e: Emoji) => {
      // Kept so it is under "saved" next time; choosing works either way.
      api.keep(e.id).catch(() => undefined)
      onPick(e)
      onClose()
    },
    [api, onPick, onClose],
  )
  const data = library.state === 'ok' ? library.data : undefined
  const note = data ? placeNote(place, data.places) : ''
  return (
    <>
      <header className="em-head">
        <h2>{t('Premium emoji')}</h2>
        <button type="button" className="ghost icon" aria-label={t('Close')} onClick={onClose}><X aria-hidden /></button>
      </header>
      {note && <p className="em-note"><Info aria-hidden /> {t(note)}</p>}
      <Tabs<Tab> label={t('Where to take the emoji from')} value={tab} onChange={setTab} tabs={[{ key: 'saved', label: t('My emoji'), count: data?.items.length }, { key: 'search', label: t('Search') }, { key: 'link', label: t('By link') }]} />
      <div className="em-body" role="tabpanel">
        {library.state === 'loading' && <Skeleton rows={4} />}
        {library.state === 'error' && (
          <p className="field-error" role="alert">
            {t(library.error)} <button type="button" className="ghost sm" onClick={reload}>{t('Retry')}</button>
          </p>
        )}
        {data && tab === 'saved' && <SavedTab api={api} items={data.items} on={data.on} onPick={(e) => { onPick(e); onClose() }} onGone={(id) => set({ ...data, items: data.items.filter((x) => x.id !== id) })} />}
        {data && tab === 'search' && (data.on ? <SearchTab api={api} onPick={pick} /> : <p className="hint">{t('The emoji library is switched off in the features.')}</p>)}
        {data && tab === 'link' && <LinkTab api={api} on={data.on} onAdded={() => { reload(); setTab('saved') }} />}
      </div>
    </>
  )
}
