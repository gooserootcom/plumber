// ConfigEditor edits goose.yml either visually (no-code designer) or as YAML.
// Both modes edit the same text, so switching is lossless apart from YAML comments.
import React, { useEffect, useState } from 'react'
import { Designer } from '../designer/Designer'
import { Card, Icon, IconButton, Seg } from '../ui'
import { ValidationPanel, YamlEditor, type Validation } from './Editor'

export type EditMode = 'visual' | 'yaml'
const KEY = 'goose.editMode'

function useEditMode(): [EditMode, (m: EditMode) => void] {
  const [mode, setMode] = useState<EditMode>(() => {
    try { return (localStorage.getItem(KEY) as EditMode) || 'visual' } catch { return 'visual' }
  })
  return [mode, (m) => { setMode(m); try { localStorage.setItem(KEY, m) } catch { /* ignore */ } }]
}

export function ConfigEditor({ config, onChange, v, readOnly, title = 'goose.yml', actions, height = '520px' }: {
  config: string; onChange: (c: string) => void; v: Validation | null; readOnly?: boolean; title?: string; actions?: React.ReactNode; height?: string
}) {
  const [mode, setMode] = useEditMode()
  const [full, setFull] = useState(false)

  // Fullscreen: Esc exits, and the page behind stops scrolling.
  useEffect(() => {
    if (!full) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || e.defaultPrevented) return
      // Leave Esc to any open drawer/dialog first.
      if (document.querySelector('.g-drawer.is-open, .gr-modal-live')) return
      setFull(false)
    }
    window.addEventListener('keydown', onKey)
    const prev = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    return () => { window.removeEventListener('keydown', onKey); document.body.style.overflow = prev }
  }, [full])

  return (
    <Card className={full ? 'g-cfg is-full' : 'g-cfg'} title={
      <div className="gr-row" style={{ gap: 14 }}>
        <h3 className="gr-h3">{mode === 'visual' ? 'Pipeline designer' : title}</h3>
        <Seg value={mode} onChange={setMode} options={[{ value: 'visual', label: 'Visual', icon: 'workflow' }, { value: 'yaml', label: 'YAML', icon: 'code' }]} />
      </div>
    } action={<div className="gr-row">
      {mode === 'visual' && v && (v.valid
        ? <span className="g-dz-valid"><Icon name="check" sm /> Valid</span>
        : <span className="g-dz-valid is-bad"><Icon name="alert" sm /> {v.problems.length} problem{v.problems.length === 1 ? '' : 's'}</span>)}
      {actions}
      <IconButton icon={full ? 'minimize' : 'maximize'} label={full ? 'Exit fullscreen (Esc)' : 'Expand to fullscreen'} size="sm" variant="outline" onClick={() => setFull(!full)} />
    </div>}>
      {mode === 'visual' ? (
        <>
          <Designer config={config} onChange={onChange} readOnly={readOnly} problems={v && !v.valid ? v.problems : []} onEditYaml={() => setMode('yaml')} />
          <p className="gr-caption" style={{ marginTop: 10 }}>
            <Icon name="info" sm style={{ verticalAlign: '-3px' }} /> Visual edits are saved as goose.yml in a tidy, canonical layout (YAML comments aren't kept). Switch to YAML at any time.
          </p>
        </>
      ) : (
        <div className="g-split">
          <YamlEditor value={config} onChange={readOnly ? undefined : onChange} readOnly={readOnly} height={full ? 'calc(100 * var(--vh) - 140px)' : height} />
          <div style={{ position: 'sticky', top: 20 }}><ValidationPanel v={v} /></div>
        </div>
      )}
    </Card>
  )
}
