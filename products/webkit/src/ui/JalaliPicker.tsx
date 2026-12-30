import { JALALI_MONTHS, jalaliMonthLength, toGregorian, toJalali } from '../jalali'

// A moment picked as a Jalali date and two plain numbers. The value is
// "YYYY-MM-DDTHH:mm" in local time, the same string a datetime-local input
// uses. It needs only React and ../jalali, so an app that does not carry the
// kit's dictionary (the platform panel) imports this very file: the words come
// from the caller.

export interface JalaliWords {
  year: string
  month: string
  day: string
  hour: string
  minute: string
}

const pad2 = (n: number) => String(n).padStart(2, '0')
const two = (n: number) => n.toLocaleString('fa-IR', { minimumIntegerDigits: 2 })

/** value must be set; an empty one renders nothing. */
export function JalaliPicker({ value, onChange, words }: { value: string; onChange: (v: string) => void; words: JalaliWords }) {
  const [dp, tp] = value.split('T')
  const [gy, gm, gd] = (dp ?? '').split('-').map(Number)
  const [hh = 0, mm = 0] = (tp ?? '00:00').split(':').map(Number)
  if (!gy || !gm || !gd) return null
  const [jy, jm, jd] = toJalali(gy, gm, gd)
  const now = new Date()
  const thisYear = toJalali(now.getFullYear(), now.getMonth() + 1, now.getDate())[0]
  const years = Array.from({ length: 12 }, (_, i) => thisYear - 1 + i)
  if (!years.includes(jy)) years.push(jy)
  years.sort((a, b) => a - b)

  function set(y: number, m: number, d: number, h: number, mi: number) {
    const [ny, nm, nd] = toGregorian(y, m, Math.min(d, jalaliMonthLength(y, m)))
    onChange(`${ny}-${pad2(nm)}-${pad2(nd)}T${pad2(h)}:${pad2(mi)}`)
  }
  const select = (label: string, chosen: number, options: [number, string][], pick: (v: number) => void, className?: string) => (
    <label className={className}>
      <span>{label}</span>
      <select value={chosen} onChange={(e) => pick(Number(e.target.value))}>
        {options.map(([v, text]) => (
          <option key={v} value={v}>
            {text}
          </option>
        ))}
      </select>
    </label>
  )
  const range = (n: number, from: number, text: (v: number) => string) => Array.from({ length: n }, (_, i): [number, string] => [i + from, text(i + from)])
  return (
    <div className="dtf-pick">
      {select(words.year, jy, years.map((y): [number, string] => [y, y.toLocaleString('fa-IR', { useGrouping: false })]), (v) => set(v, jm, jd, hh, mm))}
      {select(words.month, jm, JALALI_MONTHS.map((m, i): [number, string] => [i + 1, m]), (v) => set(jy, v, jd, hh, mm))}
      {select(words.day, jd, range(jalaliMonthLength(jy, jm), 1, (v) => v.toLocaleString('fa-IR')), (v) => set(jy, jm, v, hh, mm))}
      {select(words.hour, hh, range(24, 0, two), (v) => set(jy, jm, jd, v, mm), 'dtf-time')}
      {select(words.minute, mm, range(60, 0, two), (v) => set(jy, jm, jd, hh, v), 'dtf-time')}
    </div>
  )
}
