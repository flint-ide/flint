import { useEffect, useState } from 'react'
import { Button } from '@flint-ide/ui'
import { LargeImage } from '../../components/ui/LargeImage'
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
      {large && <LargeImage name={path} url={url} onClose={() => setLarge(false)} />}
    </>
  )
}
