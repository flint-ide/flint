import { Suspense, useEffect, useState } from 'react'
import { Button, FormActions, IconButton } from '@flint-ide/ui'
import { X } from '@flint-ide/ui/icons'
import { useGit } from '../../store/git'
import { PullProjectPopup } from '../git/PullProjectPopup'
import { lazyPreload } from '../../lib/lazyPreload'
import { useCodePeek } from '../../store/codePeek'
import { Modal } from './Modal'
import { AgentPeek } from '../agents/AgentPeek'
import { ContextMenu } from '../ui/ContextMenu'
import { closeSignInDialog, useAccounts } from '../../store/accounts'
import { SignInWithGitHub } from '../accounts/SignInWithGitHub'
import { dismissNotice, showNeed, useAlerts } from '../../store/alerts'
import { useEditor } from '../../store/editor'
import { inAppNotice } from '../../lib/attention'
import { ConfirmDialog } from './ConfirmDialog'
import { Toasts } from './Toasts'
import * as SettingsAPI from '../../../bindings/flint/settingsapi'
import { useRewind } from '../../features/rewind/store'
import { AGENT_SANDBOX_TEXT } from '../../lib/agentSandbox'

const CodePeek = lazyPreload(() => import('../editor/CodePeek').then((m) => ({ default: m.CodePeek })))

const RewindDialog = lazyPreload(() => import('../../features/rewind/RewindDialog').then((m) => ({ default: m.RewindDialog })))

/** Global confirm dialog, Sign in with GitHub, the Update Repository picker, context menu, toasts, the peeks, Go Back to Here and the agent attention notice. */
export function Overlays() {
  const signIn = useAccounts((s) => s.dialog)
  const pullPicker = useGit((s) => s.pullPicker)
  const peek = useCodePeek((s) => s.peek)
  const rewinding = useRewind((s) => s.open !== null)

  return (
    <>
      <ConfirmDialog />
      {signIn && (
        <Modal title="Sign in to GitHub" onClose={closeSignInDialog} className="signin-dialog">
          <SignInWithGitHub intro="This needs a GitHub account. Flint keeps its token in the system keyring and sends it only to GitHub's API." />
          <FormActions>
            <Button variant="plain" onClick={closeSignInDialog}>Close</Button>
          </FormActions>
        </Modal>
      )}
      {pullPicker && <PullProjectPopup />}
      <AgentPeek />
      <Suspense fallback={null}>{peek && <CodePeek key={peek.id} peek={peek} />}</Suspense>
      <Suspense fallback={null}>{rewinding && <RewindDialog />}</Suspense>
      <ContextMenu />
      <Toasts />
      <div className="toast-stack">
        <AttentionNotice />
        <SandboxNotice />
      </div>
    </>
  )
}

/**
 * An agent waits for an answer in a tab that is not the active one: a notice that stays until the
 * request is answered, shown or closed (passing toasts stack above it and never replace it). From the
 * keyboard: the command "Show Agent Waiting for You" does what Show does.
 */
function AttentionNotice() {
  const attention = useAlerts((s) => s.attention)
  const dismissed = useAlerts((s) => s.dismissed)
  const active = useEditor((s) => s.activeId)
  const need = inAppNotice(attention, active, dismissed)
  if (!need) return null
  return (
    <div className="toast attention" role="alert" title="From the keyboard: Show Agent Waiting for You in the command palette">
      <span>{need.inApp}</span>
      <span className="spacer" />
      <Button variant="primary" size="sm" aria-label={`Show: ${need.inApp}`} onClick={() => showNeed(need)}>Show</Button>
      <IconButton
        variant="ghost"
        size="sm"
        aria-label="Close this notice (the request stays open)"
        title="Close this notice (the request stays open)"
        onClick={() => dismissNotice(need.key)}
      >
        <X />
      </IconButton>
    </div>
  )
}

/**
 * The one-time offer to turn on the agent sandbox, for an installation from before it was on by default and a system
 * that can do it properly. Either answer is remembered by Flint, so it never comes back.
 */
function SandboxNotice() {
  const [shown, setShown] = useState(false)
  useEffect(() => {
    let live = true
    SettingsAPI.AgentSandboxNotice()
      .then((v) => live && setShown(v))
      .catch(() => {})
    return () => {
      live = false
    }
  }, [])
  if (!shown) return null
  const answer = (turnOn: boolean) => {
    setShown(false)
    SettingsAPI.AnswerAgentSandboxNotice(turnOn).catch(() => {})
  }
  return (
    <div className="toast attention" role="alert">
      <span>
        <strong>{AGENT_SANDBOX_TEXT.noticeTitle}</strong> {AGENT_SANDBOX_TEXT.noticeBody}
      </span>
      <span className="spacer" />
      <Button variant="primary" size="sm" onClick={() => answer(true)}>{AGENT_SANDBOX_TEXT.noticeTurnOn}</Button>
      <Button variant="plain" size="sm" onClick={() => answer(false)}>{AGENT_SANDBOX_TEXT.noticeNotNow}</Button>
    </div>
  )
}
