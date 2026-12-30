// Undo and redo. The browser's own stack does not survive a redraw.

export type Snapshot = { source: string; start: number; end: number }

const JOIN_MS = 600
const KEPT = 100

export class History {
  private stack: Snapshot[]
  private at = 0
  private typedAt = 0

  constructor(first: Snapshot) {
    this.stack = [first]
  }

  /** Records a state; keystrokes close together count as one step. */
  push(s: Snapshot, typing: boolean, now = Date.now()) {
    if (s.source === this.stack[this.at]?.source) return
    const join = typing && this.at > 0 && this.at === this.stack.length - 1 && now - this.typedAt < JOIN_MS
    this.typedAt = typing ? now : 0
    this.stack = [...this.stack.slice(0, join ? this.at : this.at + 1), s].slice(-KEPT)
    this.at = this.stack.length - 1
  }

  move(step: -1 | 1): Snapshot | undefined {
    const next = this.stack[this.at + step]
    if (next) this.at += step
    this.typedAt = 0
    return next
  }
}
