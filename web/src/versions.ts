/** The versions that may come after one, keeping how it is written: "v1.2.3" gives v1.2.4, v1.3.0 and v2.0.0. */
export function nextVersions(latest = ''): { kind: 'patch' | 'minor' | 'major'; tag: string }[] {
  const found = /^(v?)(\d+)\.(\d+)(?:\.(\d+))?/.exec(latest)
  if (!found) return []
  const [, v] = found
  const [major, minor, patch] = [found[2], found[3], found[4] ?? '0'].map(Number)
  return [
    { kind: 'patch', tag: `${v}${major}.${minor}.${patch + 1}` },
    { kind: 'minor', tag: `${v}${major}.${minor + 1}.0` },
    { kind: 'major', tag: `${v}${major + 1}.0.0` },
  ]
}
