import { yaml } from '@codemirror/lang-yaml'
import { foldGutter, HighlightStyle, syntaxHighlighting } from '@codemirror/language'
import { highlightSelectionMatches, search, searchKeymap } from '@codemirror/search'
import { EditorState } from '@codemirror/state'
import { EditorView, keymap, lineNumbers } from '@codemirror/view'
import { tags as t } from '@lezer/highlight'
import { useEffect, useRef } from 'react'

// The colours are CSS variables (see .yamlview in styles.css), so the viewer follows the light and dark theme.
const highlight = HighlightStyle.define([
  { tag: [t.propertyName, t.definition(t.propertyName)], color: 'var(--y-key)' },
  { tag: [t.string, t.special(t.string)], color: 'var(--y-str)' },
  { tag: [t.number, t.bool, t.null, t.atom], color: 'var(--y-num)' },
  { tag: [t.labelName, t.typeName, t.meta, t.keyword], color: 'var(--y-kw)' },
  { tag: t.comment, color: 'var(--y-com)', fontStyle: 'italic' },
])

const theme = EditorView.theme({
  '&': { backgroundColor: 'transparent', color: 'var(--ink)', height: '100%', fontSize: '0.78rem' },
  '&.cm-focused': { outline: '2px solid var(--beacon)', outlineOffset: '-2px' },
  '.cm-scroller': { fontFamily: 'var(--font-mono)', lineHeight: '1.5', overflow: 'auto' },
  '.cm-gutters': { backgroundColor: 'transparent', color: 'var(--ink-3)', border: 'none' },
  '.cm-activeLine, .cm-activeLineGutter': { backgroundColor: 'transparent' },
  '.cm-selectionBackground, &.cm-focused .cm-selectionBackground': { backgroundColor: 'var(--line)' },
  '.cm-searchMatch': { backgroundColor: 'var(--warn-soft, rgb(242 184 75 / 0.35))' },
  '.cm-panels': { backgroundColor: 'var(--surface)', color: 'var(--ink)', borderTop: '1px solid var(--line)' },
  '.cm-panel input, .cm-panel button': { font: 'inherit', fontSize: '0.8rem' },
  '.cm-foldPlaceholder': { backgroundColor: 'var(--line)', border: 'none', color: 'var(--ink-2)' },
})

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
