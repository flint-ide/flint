import { StatusItem } from '@flint-ide/ui'
import { X } from '@flint-ide/ui/icons'
import { dismissUpdate, installUpdate, openReleasePage, skipUpdate, useUpdate } from './store'
import { offerText } from './update'

/** A newer Flint release (found by the daily check or "Check for Updates…"). */
export function UpdateWidget() {
  const offer = useUpdate((s) => s.offer)
  const install = useUpdate((s) => s.install)
  if (!offer) return null
  const title = offer.latest.name && offer.latest.name !== offer.latest.tag ? `${offer.latest.name} — ` : ''
  const phase = install?.tag === offer.latest.tag ? install.phase : null
  const installLabel = {
    downloading: 'Downloading…', ready: 'Install and Restart', failed: 'Retry Download', restarting: 'Restarting…',
  }
  return (
    <span className="status-update" role="status">
      <span className="truncate" title={`${title}${offerText(offer)}`}>Flint {offer.latest.tag} available</span>
      {offer.inApp ? (
        phase === 'downloading' || phase === 'restarting' ? <span>{installLabel[phase]}</span> : (
          <StatusItem className="on" tip={phase === 'ready' ? 'Apply the update and reopen Flint' : 'Download the signed update from GitHub'} onClick={() => void installUpdate()}>
            {phase ? installLabel[phase] : 'Download Update'}
          </StatusItem>
        )
      ) : (
        <StatusItem className="on" tip="Open the release page in your browser" onClick={openReleasePage}>Download</StatusItem>
      )}
      {offer.inApp && phase === 'failed' && <StatusItem tip="Open the release page in your browser" onClick={openReleasePage}>Release Page</StatusItem>}
      <StatusItem tip="Don't tell me about this version again" onClick={() => void skipUpdate()}>
        Skip This Version
      </StatusItem>
      <StatusItem tip="Hide until Flint restarts" onClick={dismissUpdate}>
        <X aria-label="Dismiss" />
      </StatusItem>
    </span>
  )
}
