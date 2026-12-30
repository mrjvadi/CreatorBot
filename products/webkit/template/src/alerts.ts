// Rows for the alert centre. Add one per thing the owner must act on; a source
// that fails to load simply leaves its row out.
import type { ShellAlert } from '@kit/shell'
import type { Me } from './api'

export function useAlerts(_me: Me | undefined): { alerts: ShellAlert[]; badges: Record<string, number> } {
  return { alerts: [], badges: {} }
}
