import { useState } from 'react'
import { Bot as BotIcon, Inbox, Plus, Trash2 } from 'lucide-react'
import { LANGS, useT } from '../i18n'
import {
  Badge,
  Button,
  Card,
  CardHeader,
  Confirm,
  CopyField,
  DataTable,
  DateText,
  EmptyState,
  ErrorState,
  Field,
  IconButton,
  LinkButton,
  MoneyText,
  Notice,
  NumberText,
  PageHeader,
  Pagination,
  Prompt,
  SearchBox,
  Section,
  Select,
  Skeleton,
  Stat,
  StatusChip,
  Switch,
  Tabs,
  TextInput,
  useTheme,
  useToast,
  type Column,
} from '../ui'

// Dev page (#/__kit, only in dev builds or with ?kit=1): every shared
// component in every state, for screenshot review in both themes and both
// languages. Not linked from any navigation.

type Row = { id: string; name: string; status: 'ok' | 'warn' | 'danger'; amount: number; exp: string }
const day = 86_400_000
const rows: Row[] = [
  { id: 'inst_9f2c1a77', name: 'Uploader dev', status: 'ok', amount: 4_000_000_000, exp: new Date(Date.now() + 3 * day).toISOString() },
  { id: 'inst_77aa01bc', name: 'VPN bot with a very long name that has to wrap instead of clipping', status: 'warn', amount: 1_250_000_000, exp: new Date(Date.now() + 40 * day).toISOString() },
  { id: 'inst_01ce55de', name: 'Archive', status: 'danger', amount: 0, exp: new Date(Date.now() - 2 * day).toISOString() },
]

function Block({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <Card>
      <CardHeader title={title} />
      <div className="stack">{children}</div>
    </Card>
  )
}

export function KitPage() {
  const { t, lang, setLang } = useT()
  const { mode, setMode } = useTheme()
  const toast = useToast()
  const [tab, setTab] = useState('a')
  const [sw, setSw] = useState(true)
  const [confirm, setConfirm] = useState(false)
  const [typed, setTyped] = useState(false)
  const [prompt, setPrompt] = useState(false)
  const [q, setQ] = useState('')
  const [page, setPage] = useState(2)
  const [loading, setLoading] = useState(false)
  const label: Record<Row['status'], string> = { ok: t('Healthy'), warn: t('Starting'), danger: t('Unhealthy') }
  const cols: Column<Row>[] = [
    { key: 'name', header: t('Bot'), primary: true, cell: (r) => r.name },
    { key: 'status', header: t('Status'), status: true, cell: (r) => <StatusChip tone={r.status}>{label[r.status]}</StatusChip> },
    { key: 'amount', header: t('Amount'), align: 'end', cell: (r) => <MoneyText minor={r.amount} asset="TON" /> },
    { key: 'exp', header: t('Expiry'), nowrap: true, cell: (r) => <DateText iso={r.exp} /> },
    { key: 'id', header: 'ID', nowrap: true, hideOnCard: true, cell: (r) => <span className="mono">{r.id}</span> },
  ]

  return (
    <>
      <PageHeader
        title="UI kit"
        lead="Every shared component in every state. Dev only."
        action={
          <Button icon={Plus} onClick={() => toast('ok', t('Saved'))}>
            {t('New bot')}
          </Button>
        }
      />
      <div className="row" data-kit="switches">
        {LANGS.map((l) => (
          <Button key={l.code} size="sm" variant={lang === l.code ? 'primary' : 'secondary'} onClick={() => setLang(l.code)}>
            {l.label}
          </Button>
        ))}
        {(['light', 'dark', 'system'] as const).map((m) => (
          <Button key={m} size="sm" variant={mode === m ? 'primary' : 'secondary'} onClick={() => setMode(m)}>
            {m}
          </Button>
        ))}
      </div>

      <Block title="Buttons">
        <div className="btn-row">
          <Button>Primary</Button>
          <Button variant="secondary">Secondary</Button>
          <Button variant="ghost">Ghost</Button>
          <Button variant="danger">Danger</Button>
          <Button variant="danger-solid">Danger solid</Button>
        </div>
        <div className="btn-row">
          <Button className="is-hover">Hover</Button>
          <Button variant="secondary" className="is-hover">
            Hover
          </Button>
          <Button loading={loading} onClick={() => { setLoading(true); window.setTimeout(() => setLoading(false), 1500) }}>
            Loading (click)
          </Button>
          <Button loading>Loading</Button>
          <Button disabled>Disabled</Button>
          <Button disabled disabledReason={t('Top up your wallet first')}>
            Disabled + reason
          </Button>
        </div>
        <div className="btn-row">
          <Button size="sm">Small</Button>
          <Button size="sm" variant="secondary">
            Small
          </Button>
          <IconButton icon={Trash2} label="Delete" variant="secondary" />
          <IconButton icon={Trash2} label="Delete" variant="ghost" size="sm" />
          <IconButton icon={Trash2} label="Delete" variant="danger" />
          <LinkButton to="/" variant="secondary" icon={BotIcon}>
            LinkButton
          </LinkButton>
          <Button id="kit-focus" variant="secondary" autoFocus={false}>
            Focus me (Tab)
          </Button>
        </div>
      </Block>

      <Block title="Chips, badges">
        <div className="chips">
          <StatusChip tone="neutral">Neutral</StatusChip>
          <StatusChip tone="info">Info</StatusChip>
          <StatusChip tone="ok">{t('Healthy')}</StatusChip>
          <StatusChip tone="warn">{t('Starting')}</StatusChip>
          <StatusChip tone="danger">{t('Unhealthy')}</StatusChip>
        </div>
        <div className="chips">
          <Badge>Info</Badge>
          <Badge tone="neutral">Neutral</Badge>
          <Badge tone="ok">Ok</Badge>
          <Badge tone="warn">Warn</Badge>
          <Badge tone="danger">Danger</Badge>
        </div>
      </Block>

      <Block title="Fields">
        <div className="grid">
          <div className="span-6">
            <Field label={t('Name')} hint={t('Shown only to you.')} required>
              <TextInput placeholder={t('Name')} />
            </Field>
            <Field label="Domain" hint="LTR input" optional>
              <TextInput ltr placeholder="bot.example.com" />
            </Field>
            <Field label={t('Plan')}>
              <Select defaultValue="b">
                <option value="a">Free</option>
                <option value="b">Pro</option>
              </Select>
            </Field>
          </div>
          <div className="span-6">
            <Field label={t('Name')} error={t('This field is required')}>
              <TextInput defaultValue="x" />
            </Field>
            <Field label={t('Name')}>
              <TextInput disabled defaultValue="Disabled" />
            </Field>
            <Field label="Focus state">
              <TextInput id="kit-input-focus" defaultValue="Tab here" />
            </Field>
            <Switch checked={sw} onChange={setSw} label={t('Automatic renewal')} hint={t('Renews while your wallet has enough.')} />
            <Switch checked={false} onChange={() => {}} label="Off" />
            <Switch checked disabled onChange={() => {}} label="Disabled" />
          </div>
        </div>
      </Block>

      <Block title="Copy, money, numbers, dates">
        <div className="grid">
          <div className="span-6">
            <CopyField label="ID" value="inst_9f2c1a77d0b3" />
          </div>
          <div className="span-6">
            <CopyField label="TON" value="UQBvW8Z5huBkMJYdnfAEM5JqTNkuWX3diqYENkWsIL0XggGG" />
          </div>
        </div>
        <div className="tiles">
          <Stat label={t('Spendable')} value={<MoneyText minor={4_000_000_000} asset="TON" />} note={t('Available now')} />
          <Stat label={t('Plan')} value="Uploader dev" text />
          <Stat label={t('Members')} value={<NumberText value={12480} />} to="/" />
          <Stat label="<0.0001" value={<MoneyText minor={30} asset="TON" />} />
        </div>
        <p>
          <MoneyText minor={2_500_000_000} asset="TON" /> · <MoneyText minor={1_234_567_890} asset="TON" /> · <DateText iso={rows[0]!.exp} /> · <DateText iso={rows[1]!.exp} /> ·{' '}
          <DateText iso={new Date(Date.now() - 400 * day).toISOString()} />
        </p>
      </Block>

      <Block title="Notices">
        <Notice tone="info" title="Info">
          {t('Renews while your wallet has enough.')}
        </Notice>
        <Notice tone="ok">{t('Saved')}</Notice>
        <Notice tone="warn" title={t('Starting')}>
          {t('This bot is still starting; it usually takes under a minute.')}
        </Notice>
        <Notice tone="error" action={<Button size="sm" variant="secondary">{t('Try again')}</Button>} onDismiss={() => {}}>
          {t('Could not reach the server')}
        </Notice>
      </Block>

      <Block title="Tabs, search, toasts">
        <Tabs label="Kit" value={tab} onChange={setTab} items={[{ id: 'a', label: 'Overview' }, { id: 'b', label: 'Campaigns' }, { id: 'c', label: 'Categories' }, { id: 'd', label: 'Pricing' }, { id: 'e', label: 'Settlements' }]} />
        <SearchBox value={q} onSearch={setQ} />
        <div className="btn-row">
          <Button variant="secondary" onClick={() => toast('ok', t('Saved'))}>
            Toast ok
          </Button>
          <Button variant="secondary" onClick={() => toast('error', t('Could not reach the server'))}>
            Toast error
          </Button>
          <Button variant="secondary" onClick={() => toast('info', t('Saved'), { label: t('Back'), onClick: () => {} })}>
            Toast + action
          </Button>
        </div>
      </Block>

      <Block title="Dialogs">
        <div className="btn-row">
          <Button variant="secondary" onClick={() => setConfirm(true)}>
            Destructive confirm
          </Button>
          <Button variant="secondary" onClick={() => setTyped(true)}>
            Typed confirm
          </Button>
          <Button variant="secondary" onClick={() => setPrompt(true)}>
            Prompt
          </Button>
        </div>
        <Confirm open={confirm} title={t('Stop this bot?')} consequence={t('The bot stops right now.')} body={t('This action cannot be undone.')} confirmLabel={t('Stop bot')} onConfirm={() => setConfirm(false)} onClose={() => setConfirm(false)} />
        <Confirm open={typed} title={t('Delete this bot?')} body={t('This action cannot be undone.')} confirmLabel={t('Delete bot')} typeToConfirm="DELETE" onConfirm={() => setTyped(false)} onClose={() => setTyped(false)} />
        <Prompt open={prompt} title={t('Top up')} label={t('Amount')} type="text" inputMode="decimal" ltr validate={(v) => (/^\d*(\.\d+)?$/.test(v) && v ? null : t('Use English digits and letters only'))} confirmLabel={t('Save')} onConfirm={() => setPrompt(false)} onClose={() => setPrompt(false)} />
      </Block>

      <Block title="Empty, error, skeleton">
        <div className="grid">
          <div className="span-6">
            <Card>
              <EmptyState icon={Inbox} title={t('You have no bots yet')} action={<LinkButton to="/new" icon={Plus}>{t('Create a bot')}</LinkButton>}>
                {t('Create one in a minute: pick a product, paste the bot token from @BotFather, done.')}
              </EmptyState>
            </Card>
          </div>
          <div className="span-6">
            <ErrorState error="nobody is serving svc.v1.ads.stats" onRetry={() => {}} />
          </div>
        </div>
        <Skeleton.Tiles />
        <Skeleton.List rows={2} />
        <Skeleton.Form fields={2} />
      </Block>

      <Block title="DataTable (table at 960px and up, cards below)">
        <DataTable
          caption="Bots"
          columns={cols}
          rows={rows}
          rowKey={(r) => r.id}
          href={(r) => '/bots/' + r.id}
          toolbar={<SearchBox value={q} onSearch={setQ} />}
          actions={() => <IconButton icon={Trash2} label="Delete" size="sm" variant="ghost" />}
          footer={<Pagination page={page} pageSize={3} total={11} onPage={setPage} />}
        />
        <DataTable caption="Empty" columns={cols} rows={[]} rowKey={(r) => r.id} empty={<EmptyState title={t('No results')}>{t('Nothing matches your search. Clear it to see everything.')}</EmptyState>} />
        <Section title="Section">
          <p className="muted">Section = heading + content, no nested box.</p>
        </Section>
      </Block>
    </>
  )
}
