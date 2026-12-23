import { useEffect, useState } from 'react'
import { StatusBar as KitStatusBar, StatusItem, StatusSpacer } from '@flint-ide/ui'
import { useEditor } from '../../store/editor'
import { useAgentChat } from '../../store/agentChat'
import { inside } from '../../lib/sessionSnapshot'
import type { UsageTotals } from '../../lib/agentReducer'
import { formatCost, formatTokens, hasUsage, sumTotals, usageTooltip } from '../../lib/usage'
import { engineTitle, planLine } from '../../lib/planLimits'
import { useUsage } from '../../store/usage'
import { useWorkspace } from '../../store/workspace'
import { displayPath, rootLabels, rootOf } from '../../lib/workspaceRoots'
import { useTerminal } from '../../store/terminal'
import { explainNoServer, useLsp } from '../../store/lsp'
import { suggestionOf } from '../../lib/lspSuggestion'
import { showExtensionInSettings } from '../../store/extensionFocus'
import { fileTypeFor } from '../../lib/fileTypes'
import { showToast } from '../../store/dialog'
import { useGit } from '../../store/git'
import { showFileHistory, toggleBlame, useGitHistory } from '../../store/gitHistory'
import { useContributions } from '../../lib/contributions'
import { useSettings } from '../../store/settings'
import { useEditorAiStatus } from '../../store/editorAi'
import { useVimStatus } from '../../store/vimStatus'
import { CIWidget } from './CIWidget'
import { MachinesStatus } from './MachinesStatus'

export function StatusBar() {
  const root = useWorkspace((s) => s.root)
  const roots = useWorkspace((s) => s.roots)
  const files = useWorkspace((s) => s.fileCount)
  const active = useEditor((s) => s.tabs.find((t) => t.id === s.activeId))
  const terminals = useTerminal((s) => s.tabs.length)

  const location = active?.kind === 'file' && rootOf(roots, active.path) ? displayPath(roots, active.path) : active?.title

  return (
    <KitStatusBar className="status-bar">
      <span className="truncate">{location ?? ''}</span>
      <StatusSpacer />
      {(active?.kind === 'file' || active?.kind === 'scratch') && <VimModeWidget />}
      {active?.kind === 'file' && <GitFileActions path={active.path} />}
      {root && <span>{files.toLocaleString()} files</span>}
      <span>{terminals} {terminals === 1 ? 'terminal' : 'terminals'}</span>
      <MachinesStatus />
      <CIWidget />
      <AgentUsageWidget roots={roots} />
      <EditorAiWidget what="completions" label="Completions" does="Inline completions" />
      <EditorAiWidget what="predictions" label="Predictions" does="Next-edit predictions" />
      <LspWidget path={active?.kind === 'file' ? active.path : null} />
      <ContributedItems />
    </KitStatusBar>
  )
}

/** Vim's mode in the focused editor, while Vim mode is on. */
function VimModeWidget() {
  const on = useSettings((s) => s.settings.editor.vimMode)
  const mode = useVimStatus((s) => s.mode)
  if (!on || !mode) return null
  return <span className="status-vim" title="Vim mode (Settings ▸ Editor)">-- {mode} --</span>
}

/** Items of feature modules (lib/features.ts), after Flint's own; each renders nothing when it has nothing to show. */
function ContributedItems() {
  const items = useContributions((s) => s.statusItems)
  return (
    <>
      {items.map((item) => (
        <item.component key={item.id} />
      ))}
    </>
  )
}

/** Annotate (blame) toggle and history for the active file. */
function GitFileActions({ path }: { path: string }) {
  const isRepo = useGit((s) => s.isRepo)
  const annotated = useGitHistory((s) => !!s.blame[path])
  if (!isRepo) return null
  return (
    <>
      <StatusItem pressed={annotated} tip={annotated ? 'Close annotations' : 'Annotate with Git Blame'} onClick={() => toggleBlame(path)}>
        Blame
      </StatusItem>
      <StatusItem tip="Show History of this file" onClick={() => showFileHistory(path)}>
        History
      </StatusItem>
    </>
  )
}

/**
 * Tokens and cost of the agent chats in the open folder and its attached folders
 * (hidden until something was used); the tooltip splits it per folder when there are several and says what is
 * used of the engines' plans.
 */
function AgentUsageWidget({ roots }: { roots: string[] }) {
  // Selects a string, so streaming agent events (which replace sessions) don't
  // re-render the status bar; it changes only when a turn reports usage.
  const summary = useAgentChat((s) => {
    const chats = Object.values(s.sessions)
    const usedIn = (root: string) => chats.filter((c) => inside(c.cwd, root)).map((c) => c.chat)
    const total = sumTotals(roots.flatMap(usedIn))
    if (!hasUsage(total)) return ''
    const perRoot = roots.length > 1 ? rootLabels(roots).flatMap((label, i) => {
      const t = sumTotals(usedIn(roots[i]))
      return hasUsage(t) ? [`${label}: ${usageLabel(t)}`] : []
    }) : []
    return [usageLabel(total), usageTooltip(total), ...perRoot].join('\n')
  })
  const windows = useUsage((s) => s.plan.windows)
  if (!summary) return null
  const [label, ...details] = summary.split('\n')
  const now = new Date()
  details.push(...windows.map((w) => `${engineTitle(w.engine)}, ${planLine(w, now)}`))
  const scope = roots.length > 1 ? 'Agent chats in this workspace' : 'Agent chats in this folder'
  return <span title={`${scope}\n${details.join('\n')}`}>{label}</span>
}

function usageLabel(t: UsageTotals): string {
  const cost = t.costUsd > 0 ? ` · ${formatCost(t.costUsd)}` : ''
  return `${formatTokens(t.inputTokens + t.outputTokens)} tokens${cost}`
}

/** The models that help while typing: each shown while it is on, with its last error (e.g. Ollama not running). */
function EditorAiWidget({ what, label, does }: { what: 'completions' | 'predictions'; label: string; does: string }) {
  const { enabled, model } = useSettings((s) => s.settings[what])
  const error = useEditorAiStatus((s) => s[what])
  if (!enabled) return null
  return (
    <StatusItem
      className={error ? 'status-error' : undefined}
      tip={error ? `${label}: ${error}` : `${does} from ${model} (Tab accepts, Esc dismisses)`}
      onClick={() => error && showToast(`${label}: ${error}`, 'error')}
    >
      {error ? '⚠' : '✦'} {label}
    </StatusItem>
  )
}

/**
 * The extension to suggest for a file no language serves, from what Go has
 * cached of the default catalog. Asked only when the file has no language
 * server; clicking the item opens the extension in Settings ▸ Extensions, and
 * the install there asks for its permissions as usual.
 */
function useExtensionSuggestion(path: string | null, wanted: boolean) {
  const [found, setFound] = useState<{ path: string; st: Awaited<ReturnType<typeof explainNoServer>> } | null>(null)
  useEffect(() => {
    if (!path || !wanted) return
    let stale = false
    void explainNoServer(path).then((st) => !stale && setFound({ path, st }))
    return () => {
      stale = true
    }
  }, [path, wanted])
  return path && wanted && found?.path === path ? suggestionOf(found.st) : undefined
}

/** Language server state for the active file; click shows details / install hint. */
function LspWidget({ path }: { path: string | null }) {
  const statuses = useLsp((s) => s.statuses)
  useLsp((s) => s.fileTypesVersion) // the table behind fileTypeFor changed
  const kind = path ? fileTypeFor(path) : undefined
  const lang = kind?.server ? kind.language : undefined
  const st = lang ? statuses[lang] : undefined
  const suggestion = useExtensionSuggestion(path, !lang)
  if (suggestion) {
    return (
      <StatusItem className="status-lsp unavailable" tip={suggestion.message} onClick={() => showExtensionInSettings(suggestion.extension)}>
        ⓘ {suggestion.label}
      </StatusItem>
    )
  }
  if (!st) return null
  const icon = st.state === 'ready' ? '●' : st.state === 'starting' ? '◌' : '⚠'
  return (
    <StatusItem
      className={`status-lsp ${st.state}`}
      tip={st.message || `${st.language} language server: ${st.state}`}
      onClick={() => st.message && showToast(st.message, st.state === 'ready' ? 'info' : 'error')}
    >
      {icon} {st.language}
    </StatusItem>
  )
}
