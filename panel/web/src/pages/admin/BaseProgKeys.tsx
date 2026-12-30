import { useEffect, useState, type FormEvent } from 'react'
import { FlaskConical, KeyRound, Pencil, Plus, Trash2 } from 'lucide-react'
import { adminKeys, services as svcApi, type OperatorKey, type SvcEndpoint } from '../../api'
import { useT } from '../../i18n'
import { describe, useLoad } from '../../lib'
import { Button, Confirm, DataTable, Dialog, EmptyState, ErrorState, Field, IconButton, Notice, Select, Skeleton, StatusChip, TextInput, Textarea, useToast } from '../../ui'

const blank: OperatorKey = { key: '', service: '', endpoint: '', params: {}, path: '', format: 'text', title: '', help: '' }
const paramsText = (p: Record<string, string>) => Object.entries(p).map(([k, v]) => k + '=' + v).join('\n')
const parseParams = (s: string): Record<string, string> =>
  Object.fromEntries(s.split('\n').map((l) => l.trim()).filter((l) => l.includes('=')).map((l) => [l.slice(0, l.indexOf('=')).trim(), l.slice(l.indexOf('=') + 1).trim()]))
const KEY_RE = /^[a-z0-9_-]+(\.[a-z0-9_-]+){1,2}$/

// found: what the baseProg catalogue reports per service (subjects like svc.v1.currency.symbol).
export function KeysManager({ serviceNames, found }: { serviceNames: string[]; found: Record<string, string[]> }) {
  const { t } = useT()
  const toast = useToast()
  const [list, reload] = useLoad(async () => (await adminKeys.list()).keys, [])
  const [editing, setEditing] = useState<{ key: OperatorKey; isNew: boolean } | null>(null)
  const [removing, setRemoving] = useState<OperatorKey | null>(null)
  const [busy, setBusy] = useState(false)

  async function remove() {
    if (!removing) return
    setBusy(true)
    try {
      await adminKeys.remove(removing.key)
      setRemoving(null)
      toast('ok', t('Key deleted'))
      reload()
    } catch (e) {
      toast('error', describe(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <section className="bk">
      <div className="bk-bar">
        <p className="muted small">{t('Keys you add here appear in the customers\' services guide and work in every bot, with no code change.')}</p>
        <Button icon={Plus} onClick={() => setEditing({ key: { ...blank, service: serviceNames[0] ?? '' }, isNew: true })}>{t('Add key')}</Button>
      </div>
      {list.state === 'loading' && <Skeleton.List rows={4} />}
      {list.state === 'error' && <ErrorState error={list.error} onRetry={reload} />}
      {list.state === 'ok' && (
        <DataTable<OperatorKey>
          caption={t('Operator keys')}
          rows={list.data}
          rowKey={(k) => k.key}
          empty={<EmptyState icon={KeyRound} title={t('No operator key yet')} action={<Button variant="secondary" icon={Plus} onClick={() => setEditing({ key: { ...blank, service: serviceNames[0] ?? '' }, isNew: true })}>{t('Add key')}</Button>}>{t('Built-in keys (currency, news, weather...) are always there. Add your own for any service.')}</EmptyState>}
          columns={[
            { key: 'key', header: t('Key'), primary: true, cell: (k) => <bdi dir="ltr" className="mono">{'{{' + k.key + '}}'}</bdi> },
            { key: 'title', header: t('Title'), cell: (k) => <span dir="auto">{k.title || '—'}</span> },
            { key: 'src', header: t('Source'), cell: (k) => <bdi dir="ltr" className="mono">{k.service}.{k.endpoint}</bdi> },
            { key: 'path', header: t('Value path'), cell: (k) => k.path ? <bdi dir="ltr" className="mono">{k.path}</bdi> : '—', hideOnCard: true },
            { key: 'fmt', header: t('Format'), status: true, cell: (k) => <StatusChip tone="info">{k.format === 'number' ? t('Number') : k.format === 'list' ? t('List') : t('Text')}</StatusChip> },
          ]}
          actions={(k) => <>
            <IconButton icon={Pencil} label={t('Edit key {key}', { key: k.key })} onClick={() => setEditing({ key: k, isNew: false })} />
            <IconButton icon={Trash2} label={t('Delete key {key}', { key: k.key })} onClick={() => setRemoving(k)} />
          </>}
        />
      )}
      {editing && <KeyDialog init={editing.key} isNew={editing.isNew} serviceNames={serviceNames} found={found} onClose={() => setEditing(null)} onSaved={() => { setEditing(null); reload() }} />}
      <Confirm
        open={!!removing}
        title={t('Delete this key?')}
        consequence={t('Bot texts that still contain it keep the placeholder as typed.')}
        body={removing && <p><bdi dir="ltr" className="mono">{'{{' + removing.key + '}}'}</bdi></p>}
        confirmLabel={t('Delete key')}
        busy={busy}
        onConfirm={() => void remove()}
        onClose={() => setRemoving(null)}
      />
    </section>
  )
}

function KeyDialog({ init, isNew, serviceNames, found, onClose, onSaved }: { init: OperatorKey; isNew: boolean; serviceNames: string[]; found: Record<string, string[]>; onClose: () => void; onSaved: () => void }) {
  const { t } = useT()
  const [k, setK] = useState<OperatorKey>(init)
  const [params, setParams] = useState(paramsText(init.params))
  const [docs, setDocs] = useState<SvcEndpoint[] | null>(null)
  useEffect(() => {
    let live = true
    setDocs(null)
    if (!k.service) return
    svcApi.get(k.service).then((d) => live && setDocs(d.endpoints.filter((e) => e.documented)), () => live && setDocs([]))
    return () => { live = false }
  }, [k.service])
  const ep = docs?.find((e) => e.name === k.endpoint)
  const names = docs && docs.length ? docs.map((e) => e.name) : (found[k.service] ?? []).map((x) => x.split('.').pop() ?? x)
  function pick(name: string) {
    const e = docs?.find((x) => x.name === name)
    setK({ ...k, endpoint: name, params: e ? Object.fromEntries(e.params.filter((p) => p.required || p.example).map((p) => [p.name, p.example ?? ''])) : {} })
    setTest(null)
  }
  const setParam = (name: string, v: string) => { setK({ ...k, params: { ...k.params, [name]: v } }); setTest(null) }
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const [test, setTest] = useState<{ ok: boolean; text: string } | null>(null)
  const set = (patch: Partial<OperatorKey>) => { setK({ ...k, ...patch }); setTest(null) }
  const body = (): OperatorKey => ({ ...k, key: k.key.trim().toLowerCase(), params: ep ? Object.fromEntries(Object.entries(k.params).filter(([, v]) => v.trim() !== '')) : parseParams(params), path: k.path.trim() })

  function check(): string {
    const b = body()
    if (!KEY_RE.test(b.key)) return t('The key must look like service.name or service.name.arg (lowercase letters, digits, - and _).')
    if (!b.service || !b.endpoint.trim()) return t('Choose the service and the endpoint.')
    if (ep) { const miss = ep.params.find((p) => p.required && !(b.params[p.name] ?? '').trim()); if (miss) return t('Fill in the required parameter {name}.', { name: miss.name }) }
    return ''
  }
  async function runTest() {
    const m = check()
    if (m) return setErr(m)
    setErr('')
    setBusy(true)
    try {
      const r = await adminKeys.test(body())
      setTest({ ok: true, text: r.value })
    } catch (e) {
      setTest({ ok: false, text: describe(e) })
    } finally {
      setBusy(false)
    }
  }
  async function save(e: FormEvent) {
    e.preventDefault()
    const m = check()
    if (m) return setErr(m)
    setBusy(true)
    setErr('')
    try {
      await adminKeys.save(body())
      onSaved()
    } catch (e2) {
      setErr(describe(e2))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog open onClose={onClose} icon={KeyRound} title={isNew ? t('Add key') : t('Edit key')}
      actions={<>
        <Button variant="secondary" icon={FlaskConical} loading={busy} onClick={() => void runTest()}>{t('Test')}</Button>
        <Button type="submit" form="bk-form" loading={busy}>{t('Save key')}</Button>
      </>}>
      <form id="bk-form" className="bk-form" onSubmit={(e) => void save(e)}>
        <Field label={t('Key')} hint={t('Example: currency.bitcoin  (shown to customers as {{currency.bitcoin}})')}>
          <TextInput ltr data-initial="" value={k.key} readOnly={!isNew} onChange={(e) => set({ key: e.target.value })} autoComplete="off" />
        </Field>
        <div className="bk-two">
          <Field label={t('Service')}>
            {serviceNames.length ? <Select value={k.service} onChange={(e) => setK({ ...k, service: e.target.value, endpoint: '', params: {} })}>{serviceNames.map((s) => <option key={s} value={s}>{s}</option>)}</Select>
              : <TextInput ltr value={k.service} onChange={(e) => set({ service: e.target.value })} />}
          </Field>
          <Field label={t('Endpoint')} hint={ep ? ep.summary : undefined}>
            {names.length ? (
              <Select value={k.endpoint} onChange={(e) => pick(e.target.value)}>
                <option value="">{t('Choose…')}</option>
                {names.map((x) => { const d = docs?.find((e) => e.name === x); return <option key={x} value={x}>{d?.title ? d.title + ' (' + x + ')' : x}</option> })}
              </Select>
            ) : <TextInput ltr value={k.endpoint} onChange={(e) => set({ endpoint: e.target.value })} autoComplete="off" />}
          </Field>
        </div>
        {ep ? (
          ep.params.length > 0 && <fieldset className="bk-params">
            <legend>{t('Parameters')}</legend>
            {ep.params.map((p) => (
              <Field key={p.name} label={p.name} required={p.required} optional={!p.required} hint={p.help + (p.example ? ' — ' + t('Example') + ': ' + p.example : '')}>
                {p.enum && p.enum.length ? (
                  <Select value={k.params[p.name] ?? ''} onChange={(e) => setParam(p.name, e.target.value)}><option value="">—</option>{p.enum.map((v) => <option key={v} value={v}>{v}</option>)}</Select>
                ) : <TextInput ltr value={k.params[p.name] ?? ''} placeholder={p.example} onChange={(e) => setParam(p.name, e.target.value)} autoComplete="off" />}
              </Field>
            ))}
          </fieldset>
        ) : k.endpoint && <Field label={t('Parameters')} hint={t('One per line: name=value')}><Textarea dir="ltr" rows={3} value={params} onChange={(e) => { setParams(e.target.value); setTest(null) }} /></Field>}
        <div className="bk-two">
          <Field label={t('Value path')} hint={t('Dot path into the JSON, e.g. data.price')}><TextInput ltr value={k.path} onChange={(e) => set({ path: e.target.value })} autoComplete="off" /></Field>
          <Field label={t('Format')}>
            <Select value={k.format} onChange={(e) => set({ format: e.target.value as OperatorKey['format'] })}>
              <option value="text">{t('Text')}</option><option value="number">{t('Number')}</option><option value="list">{t('List')}</option>
            </Select>
          </Field>
        </div>
        <Field label={t('Title')} hint={t('What customers read, e.g. Bitcoin price')}><TextInput value={k.title} onChange={(e) => set({ title: e.target.value })} /></Field>
        <Field label={t('Help text')} optional><TextInput value={k.help} onChange={(e) => set({ help: e.target.value })} /></Field>
        {err && <Notice tone="error">{err}</Notice>}
        {test && <Notice tone={test.ok ? 'ok' : 'error'} title={test.ok ? t('Live value') : t('Test failed')}><span dir="auto" className="bk-test">{test.text}</span></Notice>}
      </form>
    </Dialog>
  )
}
