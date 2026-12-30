import { useCallback } from 'react'
import { hasKey, useT } from '../../../i18n'
import { CHARACTER_MAX, type FieldErrors } from './rules'
import { n } from '../../../lib'

// useFieldText words a field's error; the service's own English is not shown.
export function useFieldText(fields: FieldErrors) {
  const { t } = useT()
  return useCallback(
    (name: string) => {
      const key = fields[name]
      if (!key) return null
      return t(hasKey(key) ? key : 'This value is not accepted.', { max: n(CHARACTER_MAX) })
    },
    [fields, t],
  )
}
