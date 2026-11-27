// Small form controls used by the designer's inspector.
import React, { useEffect, useState } from 'react'
import { Icon, IconButton, Input, cx } from '../ui'

// ListInput edits a list of strings as removable chips. Enter, comma or blur adds the typed value.
export function ListInput({ value, onChange, placeholder, mono }: { value?: string[]; onChange: (v: string[] | undefined) => void; placeholder?: string; mono?: boolean }) {
  const [text, setText] = useState('')
  const list = value || []
  const set = (v: string[]) => onChange(v.length ? v : undefined)
  const add = () => {
    const parts = text.split(',').map((s) => s.trim()).filter(Boolean)
    if (parts.length) set([...list, ...parts.filter((p) => !list.includes(p))])
    setText('')
  }
  return (
    <div className="g-dz-list">
      {list.map((v, i) => (
        <span key={v + i} className={cx('g-dz-chip', mono && 'mono')}>
          {v}
          <button type="button" aria-label={`Remove ${v}`} onClick={() => set(list.filter((_, j) => j !== i))}><Icon name="x" sm /></button>
        </span>
      ))}
      <input className={cx('g-dz-list__input', mono && 'mono')} value={text} placeholder={list.length ? '' : placeholder}
        onChange={(e) => setText(e.target.value)} onBlur={add}
        onKeyDown={(e) => {
          if (e.key === 'Enter' || e.key === ',') { e.preventDefault(); add() }
          if (e.key === 'Backspace' && !text && list.length) set(list.slice(0, -1))
        }} />
    </div>
  )
}

// KVEditor edits a string map as rows. Rows with an empty key are kept locally until named.
export function KVEditor({ value, onChange, keyPlaceholder = 'NAME', valuePlaceholder = 'value', addLabel = 'Add variable' }: {
  value?: Record<string, string>; onChange: (v: Record<string, string> | undefined) => void; keyPlaceholder?: string; valuePlaceholder?: string; addLabel?: string
}) {
  const [rows, setRows] = useState<[string, string][]>(() => Object.entries(value || {}).map(([k, v]) => [k, String(v ?? '')]))
  const push = (next: [string, string][]) => {
    setRows(next)
    const obj: Record<string, string> = {}
    next.forEach(([k, v]) => { if (k.trim()) obj[k.trim()] = v })
    onChange(Object.keys(obj).length ? obj : undefined)
  }
  return (
    <div className="gr-stack" style={{ gap: 8 }}>
      {rows.map(([k, v], i) => (
        <div key={i} className="g-dz-kv">
          <Input className="mono" value={k} placeholder={keyPlaceholder} onChange={(e) => push(rows.map((r, j) => (j === i ? [e.target.value, r[1]] : r)))} />
          <Input className="mono" value={v} placeholder={valuePlaceholder} onChange={(e) => push(rows.map((r, j) => (j === i ? [r[0], e.target.value] : r)))} />
          <IconButton icon="trash" label="Remove" size="sm" onClick={() => push(rows.filter((_, j) => j !== i))} />
        </div>
      ))}
      <button type="button" className="g-dz-add" onClick={() => setRows([...rows, ['', '']])}><Icon name="plus" sm /> {addLabel}</button>
    </div>
  )
}

// Section is a collapsible group in the inspector.
export function Section({ title, icon, children, open = false, badge }: { title: string; icon: string; children: React.ReactNode; open?: boolean; badge?: React.ReactNode }) {
  return (
    <details className="g-dz-section" open={open}>
      <summary><Icon name={icon} sm /><span className="g-grow">{title}</span>{badge}<Icon name="chevron-down" sm className="g-dz-section__caret" /></summary>
      <div className="g-dz-section__body">{children}</div>
    </details>
  )
}

// TextInput commits on every keystroke but keeps an undefined value for empty text.
export function TextInput({ value, onChange, ...rest }: Omit<React.InputHTMLAttributes<HTMLInputElement>, 'value' | 'onChange'> & { value?: string; onChange: (v: string | undefined) => void; icon?: string }) {
  return <Input value={value || ''} onChange={(e) => onChange(e.target.value || undefined)} {...rest} />
}

export function NumberInput({ value, onChange, min = 0, placeholder }: { value?: number; onChange: (v: number | undefined) => void; min?: number; placeholder?: string }) {
  return <Input type="number" min={min} value={value ?? ''} placeholder={placeholder} onChange={(e) => onChange(e.target.value === '' ? undefined : Math.max(min, Number(e.target.value)))} />
}

// Code is a monospace auto-growing textarea for shell scripts.
export function Code({ value, onChange, placeholder, rows = 4 }: { value: string; onChange: (v: string) => void; placeholder?: string; rows?: number }) {
  const [h, setH] = useState(rows)
  useEffect(() => { setH(Math.min(24, Math.max(rows, value.split('\n').length + 1))) }, [value, rows])
  return <textarea className="gr-textarea g-dz-code" rows={h} value={value} placeholder={placeholder} spellCheck={false} onChange={(e) => onChange(e.target.value)} />
}

// ChoiceOrCustom offers presets with a "Custom…" escape hatch (used for if: conditions).
export function ChoiceOrCustom({ value, onChange, presets, customPlaceholder }: { value?: string; onChange: (v: string | undefined) => void; presets: { value: string; label: string }[]; customPlaceholder?: string }) {
  const known = presets.some((p) => p.value === (value || ''))
  const [custom, setCustom] = useState(!known)
  return (
    <div className="gr-stack" style={{ gap: 8 }}>
      <select className="gr-select" value={custom ? '__custom' : value || ''} onChange={(e) => {
        if (e.target.value === '__custom') { setCustom(true); return }
        setCustom(false)
        onChange(e.target.value || undefined)
      }}>
        {presets.map((p) => <option key={p.value} value={p.value}>{p.label}</option>)}
        <option value="__custom">Custom expression…</option>
      </select>
      {custom && <Input className="mono" value={value || ''} placeholder={customPlaceholder} onChange={(e) => onChange(e.target.value || undefined)} />}
    </div>
  )
}
