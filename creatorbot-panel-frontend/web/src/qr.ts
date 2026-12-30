// A small QR Code encoder: byte mode, error correction M, versions 1-10 (up
// to 213 bytes), all eight masks tried and the best chosen. It exists so the
// Telegram login QR can be drawn in the browser without sending the login
// token to any third-party service. Written from the ISO/IEC 18004 tables;
// the algorithm is the standard one (data + Reed-Solomon over GF(256)/0x11D,
// interleaved blocks, zig-zag placement, mask penalty rules N1-N4).
//
// qrMatrix(text) -> a square grid of booleans (true = dark), no quiet zone.

const ECC_PER_BLOCK_M = [10, 16, 26, 18, 24, 16, 18, 22, 22, 26] // versions 1..10
const BLOCKS_M = [1, 1, 1, 2, 2, 4, 4, 4, 5, 5]
const MAX_VERSION = 10

function rawModules(ver: number): number {
  let r = (16 * ver + 128) * ver + 64
  if (ver >= 2) {
    const na = Math.floor(ver / 7) + 2
    r -= (25 * na - 10) * na - 55
    if (ver >= 7) r -= 36
  }
  return r
}

function dataCodewords(ver: number): number {
  return Math.floor(rawModules(ver) / 8) - ECC_PER_BLOCK_M[ver - 1]! * BLOCKS_M[ver - 1]!
}

function gfMul(x: number, y: number): number {
  let z = 0
  for (let i = 7; i >= 0; i--) {
    z = (z << 1) ^ ((z >>> 7) * 0x11d)
    z ^= ((y >>> i) & 1) * x
  }
  return z
}

function rsDivisor(degree: number): number[] {
  const r: number[] = new Array(degree).fill(0)
  r[degree - 1] = 1
  let root = 1
  for (let i = 0; i < degree; i++) {
    for (let j = 0; j < degree; j++) {
      r[j] = gfMul(r[j]!, root)
      if (j + 1 < degree) r[j] = r[j]! ^ r[j + 1]!
    }
    root = gfMul(root, 2)
  }
  return r
}

function rsRemainder(data: number[], divisor: number[]): number[] {
  const r: number[] = new Array(divisor.length).fill(0)
  for (const b of data) {
    const factor = b ^ r.shift()!
    r.push(0)
    divisor.forEach((c, i) => {
      r[i] = r[i]! ^ gfMul(c, factor)
    })
  }
  return r
}

function utf8(s: string): number[] {
  return Array.from(new TextEncoder().encode(s))
}

function bit(x: number, i: number): boolean {
  return ((x >>> i) & 1) !== 0
}

export function qrMatrix(text: string): boolean[][] {
  const bytes = utf8(text)
  // smallest version that fits
  let ver = 1
  for (; ver <= MAX_VERSION; ver++) {
    const ccBits = ver < 10 ? 8 : 16
    if (4 + ccBits + bytes.length * 8 <= dataCodewords(ver) * 8) break
  }
  if (ver > MAX_VERSION) throw new Error('qr: text too long')

  // ── data bits
  const bits: number[] = []
  const put = (v: number, n: number) => {
    for (let i = n - 1; i >= 0; i--) bits.push((v >>> i) & 1)
  }
  put(0b0100, 4)
  put(bytes.length, ver < 10 ? 8 : 16)
  for (const b of bytes) put(b, 8)
  const cap = dataCodewords(ver) * 8
  put(0, Math.min(4, cap - bits.length))
  put(0, (8 - (bits.length % 8)) % 8)
  for (let pad = 0xec; bits.length < cap; pad ^= 0xec ^ 0x11) put(pad, 8)
  const data: number[] = []
  for (let i = 0; i < bits.length; i += 8) {
    let v = 0
    for (let j = 0; j < 8; j++) v = (v << 1) | bits[i + j]!
    data.push(v)
  }

  // ── error correction + interleave
  const nb = BLOCKS_M[ver - 1]!
  const eccLen = ECC_PER_BLOCK_M[ver - 1]!
  const raw = Math.floor(rawModules(ver) / 8)
  const shortCount = nb - (raw % nb)
  const shortLen = Math.floor(raw / nb)
  const div = rsDivisor(eccLen)
  const blocks: number[][] = []
  for (let i = 0, k = 0; i < nb; i++) {
    const dat = data.slice(k, k + shortLen - eccLen + (i < shortCount ? 0 : 1))
    k += dat.length
    const ecc = rsRemainder(dat, div)
    if (i < shortCount) dat.push(0)
    blocks.push(dat.concat(ecc))
  }
  const all: number[] = []
  for (let i = 0; i < blocks[0]!.length; i++) {
    blocks.forEach((b, j) => {
      if (i !== shortLen - eccLen || j >= shortCount) all.push(b[i]!)
    })
  }

  // ── matrix
  const size = ver * 4 + 17
  const mod: boolean[][] = Array.from({ length: size }, () => new Array<boolean>(size).fill(false))
  const fn: boolean[][] = Array.from({ length: size }, () => new Array<boolean>(size).fill(false))
  const setFn = (x: number, y: number, dark: boolean) => {
    mod[y]![x] = dark
    fn[y]![x] = true
  }
  for (let i = 0; i < size; i++) {
    setFn(6, i, i % 2 === 0)
    setFn(i, 6, i % 2 === 0)
  }
  const finder = (cx: number, cy: number) => {
    for (let dy = -4; dy <= 4; dy++)
      for (let dx = -4; dx <= 4; dx++) {
        const d = Math.max(Math.abs(dx), Math.abs(dy))
        const x = cx + dx
        const y = cy + dy
        if (x >= 0 && x < size && y >= 0 && y < size) setFn(x, y, d !== 2 && d !== 4)
      }
  }
  finder(3, 3)
  finder(size - 4, 3)
  finder(3, size - 4)
  const na = ver === 1 ? 0 : Math.floor(ver / 7) + 2
  const pos: number[] = []
  if (na > 0) {
    const step = Math.ceil((ver * 4 + 4) / (na * 2 - 2)) * 2
    pos.push(6)
    for (let p = size - 7; pos.length < na; p -= step) pos.splice(1, 0, p)
  }
  pos.forEach((px, i) =>
    pos.forEach((py, j) => {
      if ((i === 0 && j === 0) || (i === 0 && j === na - 1) || (i === na - 1 && j === 0)) return
      for (let dy = -2; dy <= 2; dy++) for (let dx = -2; dx <= 2; dx++) setFn(px + dx, py + dy, Math.max(Math.abs(dx), Math.abs(dy)) !== 1)
    }),
  )
  const formatBits = (mask: number) => {
    const d = (0 << 3) | mask // error correction M = 00
    let rem = d
    for (let i = 0; i < 10; i++) rem = (rem << 1) ^ ((rem >>> 9) * 0x537)
    const b = ((d << 10) | rem) ^ 0x5412
    for (let i = 0; i <= 5; i++) setFn(8, i, bit(b, i))
    setFn(8, 7, bit(b, 6))
    setFn(8, 8, bit(b, 7))
    setFn(7, 8, bit(b, 8))
    for (let i = 9; i < 15; i++) setFn(14 - i, 8, bit(b, i))
    for (let i = 0; i < 8; i++) setFn(size - 1 - i, 8, bit(b, i))
    for (let i = 8; i < 15; i++) setFn(8, size - 15 + i, bit(b, i))
    setFn(8, size - 8, true)
  }
  formatBits(0) // reserves the area; redrawn per mask below
  if (ver >= 7) {
    let rem = ver
    for (let i = 0; i < 12; i++) rem = (rem << 1) ^ ((rem >>> 11) * 0x1f25)
    const b = (ver << 12) | rem
    for (let i = 0; i < 18; i++) {
      const a = size - 11 + (i % 3)
      const c = Math.floor(i / 3)
      setFn(a, c, bit(b, i))
      setFn(c, a, bit(b, i))
    }
  }
  // data, zig-zag
  let n = 0
  for (let right = size - 1; right >= 1; right -= 2) {
    if (right === 6) right = 5
    for (let v = 0; v < size; v++)
      for (let j = 0; j < 2; j++) {
        const x = right - j
        const y = ((right + 1) & 2) === 0 ? size - 1 - v : v
        if (!fn[y]![x] && n < all.length * 8) {
          mod[y]![x] = bit(all[n >>> 3]!, 7 - (n & 7))
          n++
        }
      }
  }

  const masks: ((x: number, y: number) => boolean)[] = [
    (x, y) => (x + y) % 2 === 0,
    (_x, y) => y % 2 === 0,
    (x) => x % 3 === 0,
    (x, y) => (x + y) % 3 === 0,
    (x, y) => (Math.floor(x / 3) + Math.floor(y / 2)) % 2 === 0,
    (x, y) => ((x * y) % 2) + ((x * y) % 3) === 0,
    (x, y) => (((x * y) % 2) + ((x * y) % 3)) % 2 === 0,
    (x, y) => (((x + y) % 2) + ((x * y) % 3)) % 2 === 0,
  ]
  const apply = (m: number) => {
    for (let y = 0; y < size; y++) for (let x = 0; x < size; x++) if (!fn[y]![x] && masks[m]!(x, y)) mod[y]![x] = !mod[y]![x]
  }
  let best = 0
  let bestScore = Infinity
  for (let m = 0; m < 8; m++) {
    apply(m)
    formatBits(m)
    const s = penalty(mod)
    if (s < bestScore) {
      bestScore = s
      best = m
    }
    apply(m)
  }
  apply(best)
  formatBits(best)
  return mod
}

function penalty(g: boolean[][]): number {
  const size = g.length
  let score = 0
  const line = (get: (i: number) => boolean) => {
    let run = 1
    for (let i = 1; i < size; i++) {
      if (get(i) === get(i - 1)) {
        run++
        if (run === 5) score += 3
        else if (run > 5) score++
      } else run = 1
    }
    // finder-like 1011101 with 4 light modules on a side
    for (let i = 0; i + 7 <= size; i++) {
      if (get(i) && !get(i + 1) && get(i + 2) && get(i + 3) && get(i + 4) && !get(i + 5) && get(i + 6)) {
        let before = i >= 4
        for (let k = 1; before && k <= 4; k++) if (get(i - k)) before = false
        let after = i + 7 + 4 <= size
        for (let k = 0; after && k < 4; k++) if (get(i + 7 + k)) after = false
        if (before || after) score += 40
      }
    }
  }
  for (let y = 0; y < size; y++) line((i) => g[y]![i]!)
  for (let x = 0; x < size; x++) line((i) => g[i]![x]!)
  let dark = 0
  for (let y = 0; y < size; y++)
    for (let x = 0; x < size; x++) {
      if (g[y]![x]) dark++
      if (x + 1 < size && y + 1 < size && g[y]![x] === g[y]![x + 1] && g[y]![x] === g[y + 1]![x] && g[y]![x] === g[y + 1]![x + 1]) score += 3
    }
  const total = size * size
  score += (Math.ceil(Math.abs(dark * 20 - total * 10) / total) - 1) * 10
  return score
}

// qrSvgPath turns the grid into one SVG path of unit squares (run-length per
// row keeps it small), offset by the quiet zone. viewBox is size + 2*quiet.
export function qrSvgPath(grid: boolean[][], quiet = 4): { d: string; size: number } {
  const n = grid.length
  let d = ''
  for (let y = 0; y < n; y++) {
    for (let x = 0; x < n; ) {
      if (!grid[y]![x]) {
        x++
        continue
      }
      let x2 = x
      while (x2 < n && grid[y]![x2]) x2++
      d += `M${x + quiet} ${y + quiet}h${x2 - x}v1h${x - x2}z`
      x = x2
    }
  }
  return { d, size: n + quiet * 2 }
}
