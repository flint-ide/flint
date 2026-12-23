// The desktop conventions Flint follows: macOS (⌘ is the primary modifier,
// shortcuts are shown as glyphs, Finder, Keychain) or Linux / Windows (Ctrl is
// the primary modifier, shortcuts are spelled out). Read from the web view's
// user agent, which also makes server mode in a browser follow the browser's
// system. Framework-free, so it is testable with node:test; outside a browser
// (tests) it says macOS until a test switches it with setMac.

const navigator = () => (globalThis as { navigator?: { platform?: string; userAgent?: string } }).navigator

let mac = detectMac()
let windows = detectWindows()

function detectMac(): boolean {
  const nav = navigator()
  const ua = nav?.userAgent ?? ''
  if (!nav || ua.startsWith('Node.js')) return true
  return /Mac|iPhone|iPad/.test(nav.platform || ua)
}

function detectWindows(): boolean {
  return !mac && /Windows/.test(navigator()?.userAgent ?? '')
}

/** Whether Flint follows the macOS conventions. */
export function isMac(): boolean {
  return mac
}

/** Whether Flint runs on Windows, where some things have other names. */
export function isWindows(): boolean {
  return windows
}

/** Switches the conventions (tests only). */
export function setMac(value: boolean): void {
  mac = value
  windows = false
}

/** Switches to Windows (tests only; setMac switches back). */
export function setWindows(): void {
  mac = false
  windows = true
}

/** The platform's primary modifier is held: ⌘ on macOS, Ctrl elsewhere. */
export function modKey(e: { metaKey: boolean; ctrlKey: boolean }): boolean {
  return mac ? e.metaKey : e.ctrlKey
}

/** How a modifier is shown on its own, e.g. in "⌥-click" / "Alt-click". */
export function modifierName(mod: 'Mod' | 'Alt' | 'Shift' | 'Ctrl'): string {
  if (mac) return { Mod: '⌘', Alt: '⌥', Shift: '⇧', Ctrl: '⌃' }[mod]
  return mod === 'Mod' ? 'Ctrl' : mod
}

/** The file manager "Reveal in …" opens. */
export function fileManagerName(): string {
  if (windows) return 'File Explorer'
  return mac ? 'Finder' : 'File Manager'
}

/** Where deleted files go. */
export function trashName(): string {
  return windows ? 'Recycle Bin' : 'Trash'
}

/** Where a program is looked up by its name. */
export function pathName(): string {
  return windows ? 'your PATH' : "your login shell's PATH"
}

/** Where secrets are stored (database passwords, API keys). */
export function keyringName(): string {
  if (windows) return 'Windows Credential Manager'
  return mac ? 'Keychain' : 'system keyring'
}
