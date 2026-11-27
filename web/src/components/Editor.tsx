import { useEffect, useState } from 'react'
import CodeMirror from '@uiw/react-codemirror'
import { yaml } from '@codemirror/lang-yaml'
import { EditorView } from '@codemirror/view'
import { api, type GraphNode, type Param } from '../api'
import { Alert, Badge, Icon } from '../ui'
import { Dag } from './Dag'

function useDark() {
  const get = () => document.documentElement.getAttribute('data-theme') === 'dark'
  const [dark, setDark] = useState(get)
  useEffect(() => {
    const mo = new MutationObserver(() => setDark(get()))
    mo.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] })
    return () => mo.disconnect()
  }, [])
  return dark
}

const brandTheme = EditorView.theme({
  '&': { backgroundColor: 'var(--surface)', color: 'var(--heading)' },
  '.cm-gutters': { backgroundColor: 'var(--surface-2)', color: 'var(--muted)', borderRight: '1px solid var(--line)' },
  '.cm-activeLine': { backgroundColor: 'color-mix(in srgb, var(--tint) 60%, transparent)' },
  '.cm-activeLineGutter': { backgroundColor: 'var(--tint)', color: 'var(--primary)' },
  '.cm-cursor': { borderLeftColor: 'var(--primary)' },
  '&.cm-focused .cm-selectionBackground, .cm-selectionBackground': { backgroundColor: 'color-mix(in srgb, var(--primary) 22%, transparent) !important' },
})

export function YamlEditor({ value, onChange, height = '460px', readOnly }: { value: string; onChange?: (v: string) => void; height?: string; readOnly?: boolean }) {
  const dark = useDark()
  return (
    <div className="g-editor">
      <CodeMirror value={value} height={height} theme={dark ? 'dark' : 'light'} extensions={[yaml(), brandTheme, EditorView.lineWrapping]}
        onChange={onChange} readOnly={readOnly} basicSetup={{ foldGutter: true, highlightActiveLine: !readOnly, tabSize: 2 }} />
    </div>
  )
}

export interface Validation { valid: boolean; problems: string[]; graph: GraphNode[]; triggers?: string[]; params?: Param[] }

// useValidation debounces server-side validation of goose.yml.
export function useValidation(config: string, enabled = true) {
  const [v, setV] = useState<Validation | null>(null)
  useEffect(() => {
    if (!enabled) return
    const t = setTimeout(() => {
      api.post<Validation>('/validate', { config }).then(setV).catch(() => {})
    }, 350)
    return () => clearTimeout(t)
  }, [config, enabled])
  return v
}

export function ValidationPanel({ v }: { v: Validation | null }) {
  if (!v) return <div className="gr-caption">Validating…</div>
  return (
    <div className="gr-stack" style={{ gap: 16 }}>
      {v.valid ? (
        <Alert tone="success" title="Configuration is valid">
          {v.graph.length} job{v.graph.length === 1 ? '' : 's'}
          {v.triggers && v.triggers.length > 0 && <> · triggers: {v.triggers.join(', ')}</>}
        </Alert>
      ) : (
        <Alert tone="danger" title={`${v.problems.length} problem${v.problems.length === 1 ? '' : 's'}`}>
          <ul className="gr-ul" style={{ marginTop: 6 }}>{v.problems.map((p, i) => <li key={i}>{p}</li>)}</ul>
        </Alert>
      )}
      {v.valid && v.graph.length > 0 && (
        <div>
          <div className="gr-overline" style={{ marginBottom: 10 }}>Pipeline graph</div>
          <Dag graph={v.graph} />
        </div>
      )}
      {v.valid && v.params && v.params.length > 0 && (
        <div>
          <div className="gr-overline" style={{ marginBottom: 8 }}>Parameters</div>
          <div className="g-labels">{v.params.map((p) => <Badge key={p.name} tone="outline">{p.name}: {p.type || 'string'}</Badge>)}</div>
        </div>
      )}
      <div className="gr-caption"><Icon name="info" sm style={{ verticalAlign: '-3px' }} /> Changes are validated as you type. See the <a className="g-link" href="/docs">goose.yml reference</a>.</div>
    </div>
  )
}
