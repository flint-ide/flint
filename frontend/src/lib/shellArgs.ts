// Argument lists edited as one line in the run configuration dialog.

/** Splits a line like a POSIX shell would: quotes group, backslash escapes. */
export function splitArgs(line: string): string[] {
  const out: string[] = []
  let cur = ''
  let has = false
  let quote: '"' | "'" | null = null
  for (let i = 0; i < line.length; i++) {
    const c = line[i]
    if (quote) {
      if (c === quote) quote = null
      else if (c === '\\' && quote === '"' && i + 1 < line.length) cur += line[++i]
      else cur += c
    } else if (c === '"' || c === "'") {
      quote = c
      has = true
    } else if (c === '\\' && i + 1 < line.length) {
      cur += line[++i]
      has = true
    } else if (/\s/.test(c)) {
      if (has || cur) out.push(cur)
      cur = ''
      has = false
    } else {
      cur += c
    }
  }
  if (has || cur) out.push(cur)
  return out
}

/** Joins arguments back into a line splitArgs reads the same way. */
export function joinArgs(args: string[] | undefined): string {
  return (args ?? []).map((a) => (a !== '' && /^[\w@%+=:,./-]+$/.test(a) ? a : `'${a.replace(/'/g, `'\\''`)}'`)).join(' ')
}

/** KEY=VALUE lines → map; blank lines and # comments are skipped. */
export function parseEnv(text: string): Record<string, string> {
  const env: Record<string, string> = {}
  for (const raw of text.split('\n')) {
    const line = raw.trim()
    if (!line || line.startsWith('#')) continue
    const eq = line.indexOf('=')
    if (eq <= 0) continue
    env[line.slice(0, eq).trim()] = line.slice(eq + 1)
  }
  return env
}

export function formatEnv(env: Record<string, string | undefined> | undefined): string {
  return Object.entries(env ?? {})
    .map(([k, v]) => `${k}=${v}`)
    .join('\n')
}

/**
 * Sets (or, with null, removes) one KEY=VALUE line of an env text, keeping the other lines and
 * comments. The first line of KEY is replaced and later ones dropped: parseEnv lets the last win.
 */
export function setEnvVar(text: string, key: string, value: string | null): string {
  const out: string[] = []
  let placed = false
  for (const raw of text.split('\n')) {
    const line = raw.trim()
    const eq = line.indexOf('=')
    if (line.startsWith('#') || eq <= 0 || line.slice(0, eq).trim() !== key) {
      out.push(raw)
    } else if (value !== null && !placed) {
      out.push(`${key}=${value}`)
      placed = true
    }
  }
  if (value === null || placed) return out.join('\n')
  if (!text.trim()) return `${key}=${value}`
  // Before the final newline, if the text has one.
  out.splice(out[out.length - 1] === '' ? out.length - 1 : out.length, 0, `${key}=${value}`)
  return out.join('\n')
}

/** A command line for a shell, single-quoting what needs it. */
export function shellCommand(argv: readonly string[]): string {
  return argv.map((a) => (/^[A-Za-z0-9_./:=@+,-]+$/.test(a) ? a : `'${a.replace(/'/g, `'\\''`)}'`)).join(' ')
}
