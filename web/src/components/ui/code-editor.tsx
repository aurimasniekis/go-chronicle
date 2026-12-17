import * as React from 'react'
import { defaultKeymap, history, historyKeymap, indentWithTab } from '@codemirror/commands'
import { json, jsonParseLinter } from '@codemirror/lang-json'
import { markdown, markdownLanguage } from '@codemirror/lang-markdown'
import { bracketMatching, HighlightStyle, indentUnit, syntaxHighlighting } from '@codemirror/language'
import { lintGutter, linter } from '@codemirror/lint'
import { Compartment, EditorState, type Extension } from '@codemirror/state'
import { drawSelection, EditorView, highlightActiveLine, keymap, lineNumbers, placeholder as cmPlaceholder } from '@codemirror/view'
import { tags as t } from '@lezer/highlight'
import { cspNonce } from '@/lib/csp'
import { cn } from '@/lib/utils'

const theme = EditorView.theme({
  '&': { color: 'var(--text-primary)', backgroundColor: 'transparent', fontSize: '13px', maxHeight: 'inherit' },
  '&.cm-focused': { outline: 'none' },
  '.cm-scroller': { fontFamily: 'var(--font-mono)', lineHeight: '20px', overflow: 'auto' },
  '.cm-content': { padding: '8px 0', caretColor: 'var(--accent-primary-fg)' },
  '.cm-line': { padding: '0 12px' },
  '.cm-gutters': { backgroundColor: 'transparent', color: 'var(--text-muted)', border: 'none', fontSize: '11px' },
  '.cm-gutter-lint': { width: '12px' },
  '.cm-activeLine': { backgroundColor: 'transparent' },
  '&.cm-focused .cm-activeLine': { backgroundColor: 'var(--border-subtle)' },
  '.cm-cursor, .cm-dropCursor': { borderLeftColor: 'var(--accent-primary-fg)', borderLeftWidth: '1.5px' },
  '&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground, .cm-content ::selection': { backgroundColor: 'var(--accent-primary-bg)' },
  '&.cm-focused .cm-matchingBracket': { backgroundColor: 'var(--accent-primary-bg)', outline: 'none' },
  '.cm-placeholder': { color: 'var(--text-muted)' },
  '.cm-tooltip': { backgroundColor: 'var(--bg-elevated)', border: '1px solid var(--border-default)', borderRadius: '6px', color: 'var(--text-primary)' },
  '.cm-diagnostic-error': { borderLeft: '3px solid var(--accent-danger)' },
})

const highlight = HighlightStyle.define([
  { tag: [t.heading, t.strong], fontWeight: '600' },
  { tag: t.emphasis, fontStyle: 'italic' },
  { tag: t.strikethrough, textDecoration: 'line-through' },
  { tag: [t.link, t.url], color: 'var(--syntax-link)' },
  { tag: [t.monospace, t.string], color: 'var(--syntax-string)' },
  { tag: [t.number, t.bool, t.null], color: 'var(--syntax-number)' },
  { tag: [t.propertyName, t.labelName], color: 'var(--syntax-property)' },
  { tag: [t.keyword, t.heading], color: 'var(--syntax-keyword)' },
  { tag: [t.comment, t.quote, t.processingInstruction, t.contentSeparator], color: 'var(--syntax-comment)' },
])

const languages: Record<CodeLanguage, () => Extension> = {
  json: () => [json(), lintGutter(), linter(jsonParseLinter(), { delay: 400 })],
  markdown: () => markdown({ base: markdownLanguage }),
  text: () => [],
}

export type CodeLanguage = 'json' | 'markdown' | 'text'

export interface CodeEditorProps {
  value: string
  onChange?: (text: string) => void
  onBlur?: () => void
  language?: CodeLanguage
  /** Accessible name; use `id` and `aria-*` from Field as well when there is a visible label. */
  label: string
  id?: string
  'aria-invalid'?: boolean
  'aria-describedby'?: string
  readOnly?: boolean
  placeholder?: string
  /** Wrap long lines (default for Markdown and text). */
  wrap?: boolean
  /** More CodeMirror extensions, such as completion. Keep the array stable. */
  extensions?: Extension
  className?: string
}

/**
 * CodeEditor is CodeMirror with Chronicle's theme, for JSON, Markdown and plain
 * text. It is controlled: a `value` from outside replaces the document.
 * Escape, then Tab, leaves the editor.
 *
 * It is a large module: import it lazily in pages that do not always show it.
 */
export function CodeEditor({ value, onChange, onBlur, language = 'text', label, id, readOnly = false, placeholder = '', wrap = language !== 'json', extensions, className, ...aria }: CodeEditorProps) {
  const host = React.useRef<HTMLDivElement>(null)
  const view = React.useRef<EditorView>(null)
  const callbacks = React.useRef({ onChange, onBlur })
  React.useEffect(() => {
    callbacks.current = { onChange, onBlur }
  })

  const settings = React.useMemo<Extension>(
    () => [
      languages[language](),
      wrap ? EditorView.lineWrapping : [],
      EditorState.readOnly.of(readOnly),
      cmPlaceholder(placeholder),
      extensions ?? [],
      EditorView.contentAttributes.of({
        'aria-label': label,
        'aria-multiline': 'true',
        // Already focusable; saying so lets checkers see that its scrolling area can be reached.
        tabindex: '0',
        ...(id ? { id } : {}),
        ...(aria['aria-invalid'] ? { 'aria-invalid': 'true' } : {}),
        ...(aria['aria-describedby'] ? { 'aria-describedby': aria['aria-describedby'] } : {}),
        ...(readOnly ? { 'aria-readonly': 'true' } : {}),
        spellcheck: language === 'markdown' ? 'true' : 'false',
      }),
    ],
    [language, wrap, readOnly, placeholder, extensions, label, id, aria['aria-invalid'], aria['aria-describedby']], // eslint-disable-line react-hooks/exhaustive-deps
  )
  const initial = React.useRef({ value, settings })
  const compartment = React.useRef(new Compartment())

  React.useEffect(() => {
    const v = new EditorView({
      parent: host.current!,
      state: EditorState.create({
        doc: initial.current.value,
        extensions: [
          cspNonce ? EditorView.cspNonce.of(cspNonce) : [],
          history(),
          lineNumbers(),
          drawSelection(),
          bracketMatching(),
          highlightActiveLine(),
          indentUnit.of('  '),
          EditorState.tabSize.of(2),
          keymap.of([...defaultKeymap, ...historyKeymap, indentWithTab]),
          syntaxHighlighting(highlight),
          theme,
          compartment.current.of(initial.current.settings),
          EditorView.updateListener.of((u) => {
            if (u.docChanged) callbacks.current.onChange?.(u.state.doc.toString())
            if (u.focusChanged && !u.view.hasFocus) callbacks.current.onBlur?.()
          }),
        ],
      }),
    })
    view.current = v
    return () => v.destroy()
  }, [])

  React.useEffect(() => {
    view.current?.dispatch({ effects: compartment.current.reconfigure(settings) })
  }, [settings])

  React.useEffect(() => {
    const v = view.current
    if (v && v.state.doc.toString() !== value) v.dispatch({ changes: { from: 0, to: v.state.doc.length, insert: value } })
  }, [value])

  return (
    <div
      ref={host}
      className={cn(
        'max-h-[480px] min-h-[96px] overflow-hidden rounded-md border border-default bg-canvas transition-[border-color,box-shadow] duration-150 ease-standard',
        !readOnly && 'focus-within:border-accent focus-within:ring-[3px] focus-within:ring-accent/25 hover:border-strong',
        aria['aria-invalid'] && 'border-danger/70',
        className,
      )}
    />
  )
}
