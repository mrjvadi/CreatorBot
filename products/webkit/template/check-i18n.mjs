// Run by `npm run build` and by the Go test internal/web TestI18nNoConflictingKeys.
import { checkI18n } from '../../webkit/check-i18n.mjs'

checkI18n(import.meta.url)
