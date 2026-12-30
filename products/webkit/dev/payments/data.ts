// Realistic made-up data.
const field = (name: string, label: string, help = '', extra: Record<string, unknown> = {}) => ({ name, label, help, kind: 'text', secret: false, required: false, max: 0, ...extra })
const kind = (k: string, label: string, note: string, extra: Record<string, unknown> = {}) => ({ kind: k, label, note, online: false, currency: '', min: 0, max: 0, public_address: false, docs: '', can_test: false, unproven: false, warning: '', fields: [], ...extra })
const gateway = (k: string, label: string, extra: Record<string, unknown> = {}) =>
  kind(k, label, 'پرداخت آنلاین با کارت بانکی.', { online: true, public_address: true, can_test: true, docs: 'https://example.ir/docs', fields: [field('merchant', 'کد پذیرنده', 'از پنل درگاه بردارید.', { secret: true, required: true }), field('sandbox', 'حالت آزمایشی', 'برای امتحان؛ پول واقعی جابه‌جا نمی‌شود.', { kind: 'switch' })], ...extra })

export const kinds = [
  kind('wallet', 'کیف پول', 'پرداخت از موجودی همین ربات.'),
  kind('card', 'کارت به کارت', 'تا 20 کارت اضافه کنید.', {
    fields: [
      field('sms', 'تأیید با پیامک بانک', 'مبلغ دقیق خودش تأیید می‌شود.', { kind: 'switch' }),
      field('deadline_minutes', 'مهلت واریز (دقیقه)', 'خالی یعنی 60.', { kind: 'number', max: 1440 }),
      field('forapp_key', 'کلید ForApp', 'همین کلید را در برنامهٔ ForApp بگذارید.', { secret: true, max: 128 }),
      field('rikhtam_key', 'کلید ریختم', 'کلید امنیتی درگاه در پنل ریختم.', { secret: true, max: 128 }),
    ],
  }),
  kind('stars', 'ستارهٔ تلگرام', 'پرداخت داخل خود تلگرام.', { currency: 'XTR', fields: [field('rate', 'ارزش هر ستاره', '', { kind: 'number' })] }),
  kind('ton', 'TON', 'مشتری هش تراکنش را می‌فرستد و مدیر تأیید می‌کند.', { currency: 'TON', fields: [field('address', 'آدرس TON', 'آدرسی که پول به آن فرستاده می‌شود.', { required: true })] }),
  gateway('zarinpal', 'زرین‌پال'),
  gateway('zibal', 'زیبال'),
  gateway('nextpay', 'نکست‌پی', { unproven: true, warning: 'سند رسمی این درگاه خوانده نشد. پیش از روشن کردن برای مشتری، خودتان یک پرداخت کوچک انجام دهید.' }),
]

const method = (k: string, position: number, extra: Record<string, unknown> = {}) => ({
  kind: k, label: '', note: '', enabled: true, position, min: 0, max: 0, min_account_days: 0, auto_approve_minutes: 0, version: 3,
  ready: true, reason: '', reason_text: '', problem: '', values: {} as Record<string, string>, secrets_set: [] as string[], webhook_url: `https://shop.example.ir/pay/h/${k}/Qm3x9LpTr2aKd8WfNb5Yc7Hs`, deposit_url: '', ...extra,
})

export const methods = [
  method('card', 1, { values: { sms: '1', deadline_minutes: '60' }, secrets_set: ['forapp_key'], min: 20000, max: 5000000, note: 'بعد از واریز، عکس رسید را بفرستید.', webhook_url: '', deposit_url: 'https://shop.example.ir/pay/deposit/Vb7nK2pQx9LmD4rTa8SyE6Hw' }),
  method('zarinpal', 2, { secrets_set: ['merchant'], problem: 'کد پذیرنده پذیرفته نشد' }),
  method('wallet', 3),
  method('zibal', 4, { enabled: false, ready: false, reason: 'pay.not_ready.no_key', reason_text: 'کلید یا آدرس ندارد' }),
  method('stars', 5, { enabled: false, ready: false, reason: 'pay.not_ready.off', reason_text: 'خاموش است' }),
]

const card = (id: number, number: string, holder: string, bank: string, daily_cap: number, used_today: number, enabled = true) => ({ id, number, holder, bank, daily_cap, used_today, enabled, shown: id < 3 })
export const cards = [
  card(1, '603799******7893', 'مریم رضایی', 'ملی', 20000000, 7450000),
  card(2, '621986******5673', 'علی محمدی', 'سامان', 10000000, 10000000),
  card(3, '610433******7890', 'فروشگاه نیلوفر', 'ملت', 0, 1200000),
  card(4, '502229******1024', 'سارا احمدی', 'پاسارگاد', 5000000, 0, false),
]

const at = (h: number) => new Date(Date.UTC(2026, 11, 27, h, 12)).toISOString()
const payment = (id: number, code: string, state: string, title: string, price: number, extra: Record<string, unknown> = {}) => ({
  id, code, order: 'plan:7', user_id: 5120000000 + id, kind: 'card', kind_label: 'کارت به کارت', state, price, currency: 'IRT', asked: price + 473, asked_currency: 'IRT', title,
  reference: 'photo:abc', receipt_file_id: state === 'open' ? '' : 'AgAC', receipt_kind: state === 'open' ? '' : 'photo', card: cards[0], held_reason: '', held_text: '',
  money_in: false, late: false, lapsed: false, test: false, decided_by: 0, decided_at: null as string | null, created_at: at(9 + (id % 6)), ...extra,
})
export const payments = [
  payment(91, 'K7MQ4D', 'held', 'اشتراک ۳ ماهه', 450000, { kind: 'zarinpal', kind_label: 'زرین‌پال', card: null, receipt_file_id: '', receipt_kind: '', asked: 450000, reference: 'A00000000000000000000000000123456789', money_in: true, held_reason: 'pay.held.amount', held_text: 'مبلغ پرداخت‌شده با مبلغ سفارش یکی نیست؛ در پنل درگاه بررسی کنید.' }),
  payment(90, 'R2XH9B', 'review', 'اشتراک یک ماهه', 125000, { asked: 125047 }),
  payment(89, 'W5NC3T', 'review', 'شارژ کیف پول', 500000),
  payment(88, 'H8YD6P', 'paid', 'فایل آموزش عکاسی', 90000, { decided_at: at(11), decided_by: 111222333 }),
  payment(87, 'B4LF2Q', 'open', 'اشتراک ۶ ماهه', 800000),
  payment(86, 'M9GS7V', 'rejected', 'اشتراک یک ماهه', 125000, { decided_at: at(8) }),
  payment(85, 'C3TK8J', 'refunded', 'دورهٔ زبان', 320000, { kind: 'stars', kind_label: 'ستارهٔ تلگرام', asked: 160, asked_currency: 'XTR', card: null, receipt_file_id: '', receipt_kind: '' }),
]

export const detail = (p: (typeof payments)[number]) => ({
  payment: p,
  changed: true,
  events: [
    { kind: 'opened', actor: p.user_id, note: p.kind, at: p.created_at },
    ...(p.receipt_file_id ? [{ kind: 'receipt', actor: p.user_id, note: '', at: p.created_at }] : []),
    ...(p.state === 'held' ? [{ kind: 'asked', actor: 0, note: '', at: at(12) }, { kind: 'held', actor: 0, note: p.held_reason, at: at(12) }] : []),
    ...(p.state === 'paid' ? [{ kind: 'approved', actor: 111222333, note: 'admin', at: at(13) }] : []),
  ],
})

const dep = (id: number, status: string, rial: number, extra: Record<string, unknown> = {}) => ({
  id, source: 'forapp', amount_rial: rial, bank: 'ملی', sender: '+98200099', body: `بانک ملی ایران\nواریز: ${rial.toLocaleString('en')} ریال\nکارت: *7893\nمانده: 84,200,000`, received_at: at(10), status, note: '', note_text: '', payment_id: 0, payment_code: '', ...extra,
})
export const deposits = [
  dep(5, 'unmatched', 1250470, { note_text: 'پرداختی با این مبلغ در انتظار نیست' }),
  dep(4, 'ambiguous', 5000000, { bank: 'سامان', note_text: 'چند پرداخت همین مبلغ را دارند' }),
  dep(3, 'matched', 900730, { payment_id: 88, payment_code: 'H8YD6P' }),
  dep(2, 'ignored', 0, { note_text: 'واریز بانکی تشخیص داده نشد', body: 'رمز پویای شما: 48213' }),
]
