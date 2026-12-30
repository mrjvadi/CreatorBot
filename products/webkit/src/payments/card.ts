// Card numbers as they are typed.
import { digits } from '../discount/money'

export function luhn(number: string): boolean {
  const d = digits(number)
  if (d.length !== 16) return false
  let sum = 0
  for (let i = 0; i < 16; i++) {
    let v = Number(d[i]) * (i % 2 === 0 ? 2 : 1)
    if (v > 9) v -= 9
    sum += v
  }
  return sum % 10 === 0
}

/** «6037 9912 3456 7893». */
export const grouped = (number: string): string => digits(number).slice(0, 16).replace(/(.{4})(?=.)/g, '$1 ')
