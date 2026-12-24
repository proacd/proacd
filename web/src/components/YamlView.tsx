import { yaml } from '@codemirror/lang-yaml'
import { foldGutter, syntaxHighlighting } from '@codemirror/language'
import { highlightSelectionMatches, search, searchKeymap } from '@codemirror/search'
import { EditorState } from '@codemirror/state'
import { EditorView, keymap, lineNumbers } from '@codemirror/view'
import { useEffect, useRef } from 'react'
import { highlight, theme } from './codeTheme'

/**
 * A read-only YAML viewer: syntax colours, line numbers, folding of blocks and search (Ctrl/Cmd+F).
 * It is loaded on demand, so the editor engine is not part of the first load of the UI.
 */
export default function YamlView({ text, label }: { text: string; label: string }) {
  const host = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!host.current) return
    const view = new EditorView({
      parent: host.current,
      state: EditorState.create({
        doc: text,
        extensions: [
          EditorState.readOnly.of(true),
          EditorView.editable.of(false),
          EditorView.contentAttributes.of({ 'aria-label': label, tabindex: '0' }),
          lineNumbers(),
          foldGutter(),
          yaml(),
          syntaxHighlighting(highlight),
          search({ top: true }),
          highlightSelectionMatches(),
          keymap.of(searchKeymap),
          theme,
        ],
      }),
    })
    return () => view.destroy()
  }, [text, label])
  return <div ref={host} className="yamlview" />
}
