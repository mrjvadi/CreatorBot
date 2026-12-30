import type { ProductVersions, VersionInfo, VersionKind } from '../../api'

// Pure rules of automatic bug fixes for the operator's page. Creator enforces
// them; this decides what to offer and which numbers to say.

const fixLabel = /^\d+\.\d+\.\d+$/

// A zero time on the wire ("0001-01-01…") means "never".
const wasReleased = (at?: string) => !!at && !at.startsWith('0001')

/** The kind is open until the release has been released once. */
export function kindEditable(v: VersionInfo): boolean {
  return !!v.kind && !v.released && !wasReleased(v.released_at)
}

/** A fix names its line, so only an exact X.Y.Z can be one. */
export function kindAllowed(v: VersionInfo, kind: VersionKind): boolean {
  return kind !== 'fix' || fixLabel.test(v.version)
}

export function lineOf(version: string): string {
  const m = /^(\d+)\.(\d+)\.\d+/.exec(version)
  return m ? `${m[1]}.${m[2]}` : ''
}

/** Lines with running bots that no fix release covers. */
export function uncoveredLines(p: ProductVersions) {
  return (p.lines ?? []).filter((l) => !l.newest_fix)
}

/** Running bots of the other lines: releasing this fix leaves them alone. */
export function otherLines(p: ProductVersions, v: VersionInfo) {
  return (p.lines ?? []).filter((l) => l.line !== lineOf(v.version))
}
