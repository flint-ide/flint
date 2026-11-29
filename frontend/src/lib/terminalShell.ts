// The terminal.shell setting: the shell new terminal tabs start, and its
// arguments. Go validates the same rules (internal/settings/terminal.go); this
// is for the field to say why a value would not be saved.

const MAX_SHELL = 1024
const MAX_ARGS = 16
const MAX_ARG = 256
const NAME = /^[A-Za-z0-9._+-]{1,64}$/

/** Why a shell would not be saved; '' for an empty value (the default) and a valid one. */
export function checkShell(shell: string): string {
  if (shell === '') return ''
  if (shell.length > MAX_SHELL) return `At most ${MAX_SHELL} characters.`
  if (/[\0\r\n]/.test(shell)) return 'One line, please.'
  const absolute = shell.startsWith('/') || shell.startsWith('\\\\') || /^[A-Za-z]:[\\/]/.test(shell)
  if (!absolute && !NAME.test(shell)) return 'An absolute path, or a program name such as pwsh.'
  return ''
}

/** Why the arguments would not be saved; '' when they would. */
export function checkShellArgs(args: string[]): string {
  if (args.length > MAX_ARGS) return `At most ${MAX_ARGS} arguments.`
  if (args.some((a) => a.length > MAX_ARG || /[\0\r\n]/.test(a))) return `Arguments are single-line, at most ${MAX_ARG} characters.`
  return ''
}

/** Splits an arguments field into words; "double quotes" keep spaces together. */
/** Whether the Arguments field's text is acceptable for the configured shell: empty is always valid (the shell's usual arguments); anything else needs a shell. */
export function shellArgsFieldValid(shell: string, text: string): boolean {
  return text.trim() === '' || (shell !== '' && checkShellArgs(parseShellArgs(text)) === '')
}

export function parseShellArgs(text: string): string[] {
  const out: string[] = []
  const re = /"([^"]*)"|(\S+)/g
  for (const m of text.matchAll(re)) out.push(m[1] ?? m[2] ?? '')
  return out
}

/** The arguments as the field shows them: words with spaces in quotes. */
export function formatShellArgs(args: string[]): string {
  return args.map((a) => (a === '' || /\s/.test(a) ? `"${a}"` : a)).join(' ')
}
