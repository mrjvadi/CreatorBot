// Display/search only. Preserve original values for requests and exports.
export const latinDigits = (text: string) =>
  text.replace(/[۰-۹٠-٩]/g, digit => String(digit.charCodeAt(0) & 15))

export const searchKey = (text = '') => latinDigits(text ?? '')
  .trim().replace(/^@/, '').toLowerCase()
  .replace(/ي/g, 'ی').replace(/ك/g, 'ک').replace(/[\s\u200c]+/g, ' ')
