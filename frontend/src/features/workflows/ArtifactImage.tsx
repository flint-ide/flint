import { useEffect, useState } from 'react'
import { Button } from '@flint-ide/ui'
import { Modal } from '../../components/layout/Modal'
import { showsAtOnce } from './evidence'
import { readArtifact } from './store'

const nameOf = (path: string) => path.slice(path.lastIndexOf('/') + 1)

/** The image a criterion names, small under its row: at once when Go checked its size (showsAtOnce), else on a click. */
export function EvidenceImage({ runId, step, path }: { runId: string; step: string; path: string }) {
  const [asked, setAsked] = useState(showsAtOnce(path))
  const [shown, setShown] = useState<{ url: string; note: string } | null>(null)
  useEffect(() => {
    if (!asked) return
    let gone = false
    void readArtifact(runId, step, path).then((r) => !gone && setShown({ url: r.image ?? '', note: r.note }))
    return () => {
      gone = true
    }
  }, [asked, runId, step, path])
  if (!asked) return <Button variant="plain" size="sm" className="wf-shot-ask" onClick={() => setAsked(true)}>Show {nameOf(path)}</Button>
  if (!shown) return null
  return shown.url ? <ArtifactImage path={path} url={shown.url} /> : <div className="wf-evidence-why">{shown.note}</div>
}

/** An image a step left (a data URL of Flint's copy; an <img> runs no script of an SVG): small, and large on a click. */
export function ArtifactImage({ path, url }: { path: string; url: string }) {
  const [large, setLarge] = useState(false)
  const [broken, setBroken] = useState(false)
  if (broken) return <div className="wf-evidence-why">{nameOf(path)} could not be shown.</div>
  return (
    <>
      <button type="button" className="wf-shot" title={`Show ${path} large`} onClick={() => setLarge(true)}>
        <img src={url} alt={nameOf(path)} onError={() => setBroken(true)} />
      </button>
      {large && <LargeImage path={path} url={url} onClose={() => setLarge(false)} />}
    </>
  )
}

/** The image in a dialog: fit to the window, or its own size after a click on it. */
function LargeImage({ path, url, onClose }: { path: string; url: string; onClose: () => void }) {
  const [full, setFull] = useState(false)
  return (
    <Modal title={path} onClose={onClose} className="wf-shot-large">
      <button type="button" className="wf-shot-stage" data-full={full || undefined} title={full ? 'Fit to the window' : 'Actual size'} onClick={() => setFull(!full)}>
        <img src={url} alt={nameOf(path)} />
      </button>
    </Modal>
  )
}
