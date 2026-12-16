import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { api } from '../api'

// A project without a display of its own gets its initial on a color picked from its name.
const palette = ['#2f6fed', '#0e9a76', '#c2561f', '#7a5af0', '#c43d6b', '#2a8aa6']

function fallbackColor(name: string): string {
  let h = 0
  for (const ch of name) h = (h * 31 + ch.charCodeAt(0)) >>> 0
  return palette[h % palette.length]
}

export function ProjectIcon({ name, size = 28 }: { name: string; size?: number }) {
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects, staleTime: 60_000 })
  const [broken, setBroken] = useState(false)
  const display = projects.data?.find((p) => p.metadata.name === name)?.spec.display
  const color = display?.color ?? fallbackColor(name)
  const image = display?.iconURL && !broken ? display.iconURL : undefined
  return (
    <span
      className="pico"
      aria-hidden="true"
      style={{
        width: size, height: size, fontSize: size * (display?.icon ? 0.55 : 0.5), color,
        background: `color-mix(in srgb, ${color} 16%, var(--surface))`,
        borderColor: `color-mix(in srgb, ${color} 30%, transparent)`,
      }}
    >
      {image ? (
        // Loaded by the browser of each user, without telling the image host where from.
        <img src={image} alt="" referrerPolicy="no-referrer" loading="lazy" onError={() => setBroken(true)} />
      ) : (
        display?.icon ?? name.slice(0, 1).toUpperCase()
      )}
    </span>
  )
}
