import { useEffect, useRef, useState } from 'react'
import { EditorState, type Extension } from '@codemirror/state'
import { EditorView } from '@codemirror/view'
import { baseExtensions } from '../../lib/editorSetup'
import { languageFor } from '../../lib/language'

/** A text shown as in the editor, without a file behind it. */
export function ReadOnlyText({ text, path }: { text: string; path: string }) {
  const host = useRef<HTMLDivElement>(null)
  const [language, setLanguage] = useState<Extension>([])
  useEffect(() => void languageFor(path).then(setLanguage), [path])
  useEffect(() => {
    if (!host.current) return
    const view = new EditorView({
      parent: host.current,
      doc: text,
      extensions: [baseExtensions(), language, EditorState.readOnly.of(true), EditorView.editable.of(false)],
    })
    return () => view.destroy()
  }, [text, language])
  return <div className="history-text" ref={host} />
}
