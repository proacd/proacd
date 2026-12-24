export interface DiffLine {
  kind: 'same' | 'add' | 'del' | 'gap'
  text: string
}

/** The lines of two texts side by side as one list, by their longest common sequence. */
export function lineDiff(before: string, after: string): DiffLine[] {
  const a = before === '' ? [] : before.replace(/\n$/, '').split('\n')
  const b = after === '' ? [] : after.replace(/\n$/, '').split('\n')
  // common[i][j] is how many lines a from i and b from j still share.
  const common = Array.from({ length: a.length + 1 }, () => new Array<number>(b.length + 1).fill(0))
  for (let i = a.length - 1; i >= 0; i--) {
    for (let j = b.length - 1; j >= 0; j--) common[i][j] = a[i] === b[j] ? common[i + 1][j + 1] + 1 : Math.max(common[i + 1][j], common[i][j + 1])
  }
  const out: DiffLine[] = []
  let i = 0
  let j = 0
  while (i < a.length || j < b.length) {
    if (i < a.length && j < b.length && a[i] === b[j]) {
      out.push({ kind: 'same', text: a[i] })
      i++
      j++
    } else if (i < a.length && (j >= b.length || common[i + 1][j] >= common[i][j + 1])) out.push({ kind: 'del', text: a[i++] })
    else out.push({ kind: 'add', text: b[j++] })
  }
  return out
}

/** Only what changes, with some lines around it; what is left out becomes a gap. */
export function around(lines: DiffLine[], context = 3): DiffLine[] {
  const near = lines.map((_, i) => lines.slice(Math.max(0, i - context), i + context + 1).some((l) => l.kind !== 'same'))
  return lines.flatMap((l, i): DiffLine[] => (near[i] ? [l] : near[i - 1] || i === 0 ? [{ kind: 'gap', text: '⋯' }] : []))
}
