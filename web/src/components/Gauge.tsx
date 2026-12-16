export interface Slice {
  label: string
  value: number
  tone: 'good' | 'warn' | 'bad' | 'move' | 'muted'
}

/** One number, and how it divides. */
export function Gauge({ label, value, of, slices }: { label: string; value: number; of?: number; slices: Slice[] }) {
  const total = slices.reduce((n, s) => n + s.value, 0)
  return (
    <section className="panel gauge" aria-label={label}>
      <div className="gauge__label">{label}</div>
      <div className="gauge__value">
        <span className="gauge__num">{value}</span>
        {of !== undefined && <span className="gauge__of">/ {of}</span>}
      </div>
      <div className="gauge__bar" aria-hidden="true">
        {slices.filter((s) => s.value > 0).map((s) => (
          <span key={s.label} className={`tone-${s.tone}`} style={{ width: `${(s.value / Math.max(total, 1)) * 100}%` }} />
        ))}
      </div>
      <div className="gauge__legend">
        {slices.map((s) => (
          <span key={s.label}><i className={`tone-${s.tone}`} />{s.value} {s.label}</span>
        ))}
      </div>
    </section>
  )
}
