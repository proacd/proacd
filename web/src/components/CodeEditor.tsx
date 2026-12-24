import { defaultKeymap, history, historyKeymap, indentWithTab } from '@codemirror/commands'
import { yaml } from '@codemirror/lang-yaml'
import { indentOnInput, syntaxHighlighting } from '@codemirror/language'
import { highlightSelectionMatches, search, searchKeymap } from '@codemirror/search'
import { EditorState } from '@codemirror/state'
import { EditorView, highlightActiveLine, highlightActiveLineGutter, keymap, lineNumbers, placeholder as placeholderText } from '@codemirror/view'
import { useEffect, useRef } from 'react'
import { highlight, theme } from './codeTheme'

/**
 * A YAML editor: syntax colours, line numbers, indentation, undo and search (Ctrl/Cmd+F). Tab indents; Escape and
 * then Tab leaves the editor. It is loaded on demand, like the viewer.
 */
export default function CodeEditor({ value, onChange, label, placeholder }: { value: string; onChange: (v: string) => void; label: string; placeholder?: string }) {
  const host = useRef<HTMLDivElement>(null)
  const view = useRef<EditorView | null>(null)
  // The editor outlives the renders, so it calls whatever the last one gave.
  const changed = useRef(onChange)
  changed.current = onChange

  useEffect(() => {
    if (!host.current) return
    view.current = new EditorView({
      parent: host.current,
      state: EditorState.create({
        doc: value,
        extensions: [
          EditorView.contentAttributes.of({ 'aria-label': label }),
          EditorState.tabSize.of(2),
          lineNumbers(),
          highlightActiveLine(),
          highlightActiveLineGutter(),
          history(),
          indentOnInput(),
          yaml(),
          syntaxHighlighting(highlight),
          search({ top: true }),
          highlightSelectionMatches(),
          keymap.of([...searchKeymap, ...historyKeymap, ...defaultKeymap, indentWithTab]),
          ...(placeholder ? [placeholderText(placeholder)] : []),
          EditorView.updateListener.of((u) => { if (u.docChanged) changed.current(u.state.doc.toString()) }),
          theme,
        ],
      }),
    })
    return () => view.current?.destroy()
    // The text is only the starting one: afterwards the editor is what holds it.
  }, [label, placeholder])

  return <div ref={host} className="yamlview yamlview--edit" onKeyDown={(e) => { if (e.key === 'Escape') e.stopPropagation() }} />
}
