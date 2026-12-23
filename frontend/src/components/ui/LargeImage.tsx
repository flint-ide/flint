import { useState } from 'react'
import { Modal } from '../layout/Modal'

/** An image in a dialog: fit to the window, or its own size after a click on it. */
export function LargeImage({ name, url, onClose }: { name: string; url: string; onClose: () => void }) {
  const [full, setFull] = useState(false)
  return (
    <Modal title={name} onClose={onClose} className="image-large">
      <button type="button" className="image-large-stage" data-full={full || undefined} title={full ? 'Fit to the window' : 'Actual size'} onClick={() => setFull(!full)}>
        <img src={url} alt={name.slice(name.lastIndexOf('/') + 1)} />
      </button>
    </Modal>
  )
}
