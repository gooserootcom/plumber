// React wrappers around the Gooseroot UI kit (gr-* classes + icon/logo runtime).
import React, { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react'
import type { Status } from './api'
import { plumberLogo } from './brand/plumber-logo'
import { fmtAbsolute, getAppearance } from './appearance'

declare global {
  interface Window {
    Gooseroot: { icon(name: string, cls?: string): string; logo(kind: string): string; lens(white?: boolean): string; icons: string[] }
  }
}

export const cx = (...c: (string | false | null | undefined)[]) => c.filter(Boolean).join(' ')

// ---- brand primitives ----

const iconCache = new Map<string, string>()
function iconPaths(name: string): string {
  let p = iconCache.get(name)
  if (p === undefined) {
    const svg = window.Gooseroot.icon(name) || window.Gooseroot.icon('info')
    p = svg.replace(/^<svg[^>]*>/, '').replace(/<\/svg>$/, '')
    iconCache.set(name, p)
  }
  return p
}

// Icon renders the kit's icon paths in a real <svg class="gr-i"> so kit selectors apply.
export function Icon({ name, sm, className, style }: { name: string; sm?: boolean; className?: string; style?: React.CSSProperties }) {
  return (
    <svg className={cx('gr-i', sm && 'sm', className)} style={style} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={1.8}
      strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" dangerouslySetInnerHTML={{ __html: iconPaths(name) }} />
  )
}

type LogoKind = 'plumber' | 'plumber-white' | 'plumber-wine' | 'wordmark' | 'wordmark-white' | 'wordmark-wine' | 'symbol' | 'symbol-white'

// plumber*: the product lockup (Plumber by Gooseroot). wordmark*/symbol*: the Gooseroot kit's own marks.
export function Logo({ kind = 'plumber', className, style }: { kind?: LogoKind; className?: string; style?: React.CSSProperties }) {
  const html = useMemo(() => {
    if (kind.startsWith('plumber')) return plumberLogo(kind === 'plumber' ? 'color' : kind === 'plumber-white' ? 'white' : 'wine')
    return window.Gooseroot.logo(kind)
  }, [kind])
  return <span className={className} style={style} dangerouslySetInnerHTML={{ __html: html }} />
}

export function Lens({ size = 64, white }: { size?: number; white?: boolean }) {
  const html = useMemo(() => window.Gooseroot.lens(white), [white])
  return <span style={{ ['--size' as string]: size + 'px', display: 'inline-flex' }} dangerouslySetInnerHTML={{ __html: html.replace('class="gr-lens"', `class="gr-lens" style="--size:${size}px"`) }} />
}

export function Loading({ label = 'Loading…' }: { label?: string }) {
  return (
    <div className="g-loading">
      <Lens size={72} />
      <span className="gr-caption">{label}</span>
    </div>
  )
}

export function Spin({ size = 16 }: { size?: number }) {
  return <span className="gr-spin" style={{ width: size, height: size, borderWidth: 2 }} />
}

type BtnVariant = 'primary' | 'secondary' | 'soft' | 'ghost' | 'ink' | 'danger'

export function Button({ variant = 'secondary', size, pill, icon, loading, children, className, block, ...rest }:
  React.ButtonHTMLAttributes<HTMLButtonElement> & { variant?: BtnVariant; size?: 'sm' | 'lg'; pill?: boolean; icon?: string; loading?: boolean; block?: boolean }) {
  return (
    <button className={cx('gr-btn', `gr-btn--${variant}`, size && `gr-btn--${size}`, pill && 'gr-btn--pill', block && 'gr-btn--block', className)}
      disabled={loading || rest.disabled} {...rest}>
      {loading ? <Spin /> : icon ? <Icon name={icon} /> : null}
      {children}
    </button>
  )
}

export function IconButton({ icon, label, variant, size, className, ...rest }: React.ButtonHTMLAttributes<HTMLButtonElement> & { icon: string; label: string; variant?: 'outline' | 'filled'; size?: 'sm' }) {
  return (
    <button type="button" className={cx('gr-iconbtn', variant && `gr-iconbtn--${variant}`, size && 'gr-iconbtn--sm', className)} aria-label={label} title={label} {...rest}>
      <Icon name={icon} />
    </button>
  )
}

export function Badge({ tone = 'neutral', children, lg, title }: { tone?: 'red' | 'solid' | 'ink' | 'neutral' | 'outline' | 'success'; children: React.ReactNode; lg?: boolean; title?: string }) {
  return <span className={cx('gr-badge', `gr-badge--${tone}`, lg && 'gr-badge--lg')} title={title}>{children}</span>
}

const statusMeta: Record<string, { label: string; cls: string; icon: string }> = {
  success: { label: 'Success', cls: 'success', icon: 'check' },
  failed: { label: 'Failed', cls: 'failed', icon: 'x' },
  running: { label: 'Running', cls: 'running', icon: 'refresh' },
  queued: { label: 'Queued', cls: 'queued', icon: 'clock' },
  pending: { label: 'Pending', cls: 'queued', icon: 'clock' },
  waiting: { label: 'Awaiting approval', cls: 'waiting', icon: 'lock' },
  cancelled: { label: 'Cancelled', cls: 'muted', icon: 'minus' },
  skipped: { label: 'Skipped', cls: 'muted', icon: 'arrow-right' },
}

export function StatusBadge({ status, short }: { status: Status | string; short?: boolean }) {
  const m = statusMeta[status] || { label: status, cls: 'muted', icon: 'info' }
  return (
    <span className={cx('g-status', `g-status--${m.cls}`)} title={m.label}>
      {status === 'running' ? <span className="g-status__pulse" /> : <span className="gr-dot" />}
      {!short && m.label}
    </span>
  )
}

export function StatusIcon({ status, size = 22 }: { status: Status | string; size?: number }) {
  const m = statusMeta[status] || statusMeta.pending
  return (
    <span className={cx('g-sicon', `g-sicon--${m.cls}`)} style={{ width: size, height: size }} title={m.label}>
      {status === 'running' ? <Spin size={size - 8} /> : <Icon name={m.icon} sm />}
    </span>
  )
}

export function Card({ title, action, children, className, flat, style, id }: { title?: React.ReactNode; action?: React.ReactNode; children: React.ReactNode; className?: string; flat?: boolean; style?: React.CSSProperties; id?: string }) {
  return (
    <section id={id} className={cx('gr-card', flat && 'gr-card--flat', className)} style={style}>
      {(title || action) && (
        <div className="gr-card__head">
          {typeof title === 'string' ? <h3 className="gr-h3">{title}</h3> : <div style={{ flex: 1 }}>{title}</div>}
          {action}
        </div>
      )}
      {children}
    </section>
  )
}

export function Empty({ title, children, action, art = true }: { title: string; children?: React.ReactNode; action?: React.ReactNode; art?: boolean }) {
  return (
    <div className="gr-empty">
      {art && <Logo kind="symbol" className="gr-empty__art" />}
      <h3 className="gr-h3">{title}</h3>
      {children && <p className="gr-muted" style={{ maxWidth: 420 }}>{children}</p>}
      {action}
    </div>
  )
}

export function Alert({ tone = 'info', title, children, icon }: { tone?: 'info' | 'success' | 'danger'; title?: string; children?: React.ReactNode; icon?: string }) {
  return (
    <div className={cx('gr-alert', `gr-alert--${tone}`)}>
      <Icon name={icon || (tone === 'danger' ? 'alert' : tone === 'success' ? 'check' : 'info')} />
      <div style={{ minWidth: 0 }}>{title && <b>{title}</b>}{children}</div>
    </div>
  )
}

export function Progress({ value, tone }: { value: number; tone?: 'success' | 'live' }) {
  return <div className={cx('gr-progress', tone && `gr-progress--${tone}`)}><span style={{ width: `${Math.max(0, Math.min(100, value))}%` }} /></div>
}

export function Ring({ value, success, size = 56 }: { value: number; success?: boolean; size?: number }) {
  return (
    <span className={cx('gr-ring', success && 'gr-ring--success', 'is-in')} style={{ ['--p' as string]: Math.round(value), ['--size' as string]: size + 'px' }}>
      <b>{Math.round(value)}%</b>
    </span>
  )
}

export function Avatar({ name, sm, tone }: { name: string; sm?: boolean; tone?: 'wine' | 'tint' }) {
  const initials = (name || '?').split(/[\s._-]+/).map((p) => p[0]).join('').slice(0, 2).toUpperCase()
  return <span className={cx('gr-avatar', sm && 'gr-avatar--sm', tone && `gr-avatar--${tone}`)} title={name}>{initials}</span>
}

// ---- forms ----

export function Field({ label, help, error, children, style }: { label?: string; help?: React.ReactNode; error?: string; children: React.ReactNode; style?: React.CSSProperties }) {
  return (
    <div className={cx('gr-field', error && 'is-invalid')} style={style}>
      {label && <label>{label}</label>}
      {children}
      {error ? <span className="gr-field__error">{error}</span> : help ? <span className="gr-field__help">{help}</span> : null}
    </div>
  )
}

export const Input = React.forwardRef<HTMLInputElement, React.InputHTMLAttributes<HTMLInputElement> & { icon?: string }>(
  function Input({ icon, className, ...rest }, ref) {
    if (!icon) return <input ref={ref} className={cx('gr-input', className)} {...rest} />
    return <div className="gr-inputwrap"><Icon name={icon} /><input ref={ref} className={cx('gr-input', className)} {...rest} /></div>
  })

export function Select({ options, ...rest }: React.SelectHTMLAttributes<HTMLSelectElement> & { options: (string | { value: string; label: string })[] }) {
  return (
    <select className="gr-select" {...rest}>
      {options.map((o) => typeof o === 'string' ? <option key={o} value={o}>{o}</option> : <option key={o.value} value={o.value}>{o.label}</option>)}
    </select>
  )
}

export function Textarea(props: React.TextareaHTMLAttributes<HTMLTextAreaElement>) {
  return <textarea className={cx('gr-textarea', props.className)} {...props} />
}

export function Switch({ checked, onChange, label, disabled }: { checked: boolean; onChange: (v: boolean) => void; label?: React.ReactNode; disabled?: boolean }) {
  return (
    <label className="gr-switch">
      <input type="checkbox" checked={checked} disabled={disabled} onChange={(e) => onChange(e.target.checked)} /> {label}
    </label>
  )
}

export function Search({ value, onChange, placeholder = 'Search', autoFocus }: { value: string; onChange: (v: string) => void; placeholder?: string; autoFocus?: boolean }) {
  return (
    <label className="gr-search">
      <Icon name="search" />
      <input placeholder={placeholder} value={value} autoFocus={autoFocus} onChange={(e) => onChange(e.target.value)} aria-label={placeholder} />
      {value && <button className="gr-iconbtn gr-iconbtn--sm" aria-label="Clear" onClick={() => onChange('')}><Icon name="x" sm /></button>}
    </label>
  )
}

export function Tabs<T extends string>({ tabs, value, onChange, variant = 'line' }: { tabs: { id: T; label: React.ReactNode; icon?: string; count?: number }[]; value: T; onChange: (v: T) => void; variant?: 'line' | 'pill' | 'plain' }) {
  return (
    <nav className={cx('gr-tabs', variant !== 'plain' && `gr-tabs--${variant}`)} role="tablist">
      {tabs.map((t) => (
        <button key={t.id} role="tab" aria-selected={value === t.id} className={cx('gr-tab', value === t.id && 'is-active')} onClick={() => onChange(t.id)}>
          {t.icon && <Icon name={t.icon} />}{t.label}
          {t.count !== undefined && t.count > 0 && <span className="g-tabcount">{t.count}</span>}
        </button>
      ))}
    </nav>
  )
}

export function Seg<T extends string>({ options, value, onChange }: { options: { value: T; label: React.ReactNode; icon?: string }[]; value: T; onChange: (v: T) => void }) {
  return (
    <div className="gr-seg">
      {options.map((o) => (
        <button key={o.value} aria-pressed={value === o.value} onClick={() => onChange(o.value)}>
          {o.icon && <Icon name={o.icon} />}{o.label}
        </button>
      ))}
    </div>
  )
}

// ---- overlays ----

export function Modal({ open, onClose, title, subtitle, icon, children, footer, wide }: {
  open: boolean; onClose: () => void; title: string; subtitle?: React.ReactNode; icon?: string; children: React.ReactNode; footer?: React.ReactNode; wide?: boolean | number
}) {
  const [shown, setShown] = useState(false)
  useEffect(() => {
    if (!open) { setShown(false); return }
    const t = requestAnimationFrame(() => setShown(true))
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && onClose()
    window.addEventListener('keydown', onKey)
    return () => { cancelAnimationFrame(t); window.removeEventListener('keydown', onKey) }
  }, [open, onClose])
  if (!open) return null
  const maxWidth = typeof wide === 'number' ? wide : wide ? 760 : 520
  return (
    <div className={cx('gr-modal-live', shown && 'is-open')} onMouseDown={(e) => e.target === e.currentTarget && onClose()}>
      <div className="gr-modal" role="dialog" aria-modal="true" aria-label={title} style={{ maxWidth, maxHeight: 'calc(100 * var(--vh) - 40px)', overflow: 'auto' }}>
        <div className="gr-modal__head">
          {icon && <span className="gr-well"><Icon name={icon} /></span>}
          <div style={{ flex: 1, minWidth: 0 }}>
            <h2 className="gr-h3">{title}</h2>
            {subtitle && <p className="gr-caption">{subtitle}</p>}
          </div>
          <IconButton icon="x" label="Close" size="sm" onClick={onClose} />
        </div>
        {children}
        {footer && <div className="gr-modal__foot">{footer}</div>}
      </div>
    </div>
  )
}

export function Confirm({ open, title, message, confirm = 'Confirm', danger, onConfirm, onClose }: {
  open: boolean; title: string; message: React.ReactNode; confirm?: string; danger?: boolean; onConfirm: () => Promise<unknown> | void; onClose: () => void
}) {
  const [busy, setBusy] = useState(false)
  return (
    <Modal open={open} onClose={onClose} title={title} icon={danger ? 'alert' : 'info'}
      footer={<>
        <Button variant="soft" pill onClick={onClose}>Cancel</Button>
        <Button variant={danger ? 'danger' : 'primary'} pill loading={busy} onClick={async () => {
          setBusy(true)
          try { await onConfirm(); onClose() } finally { setBusy(false) }
        }}>{confirm}</Button>
      </>}>
      <div className="gr-muted">{message}</div>
    </Modal>
  )
}

export function Drawer({ open, onClose, title, children, footer }: { open: boolean; onClose: () => void; title: string; children: React.ReactNode; footer?: React.ReactNode }) {
  useEffect(() => {
    if (!open) return
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && onClose()
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [open, onClose])
  return (
    <div className={cx('g-drawer', open && 'is-open')} aria-hidden={!open}>
      <div className="g-drawer__scrim" onClick={onClose} />
      <aside className="g-drawer__panel" role="dialog" aria-label={title}>
        <div className="gr-drawer__head"><h3 className="gr-h3" style={{ flex: 1 }}>{title}</h3><IconButton icon="x" label="Close" size="sm" onClick={onClose} /></div>
        <div className="gr-drawer__body">{open && children}</div>
        {footer && <div className="gr-drawer__foot">{footer}</div>}
      </aside>
    </div>
  )
}

export function Menu({ trigger, items, align = 'right' }: { trigger: React.ReactNode; items: ({ label: string; icon?: string; danger?: boolean; onClick: () => void; hidden?: boolean } | 'sep')[]; align?: 'left' | 'right' }) {
  const [open, setOpen] = useState(false)
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!open) return
    const close = (e: MouseEvent) => { if (!ref.current?.contains(e.target as Node)) setOpen(false) }
    document.addEventListener('mousedown', close)
    return () => document.removeEventListener('mousedown', close)
  }, [open])
  return (
    <div ref={ref} className={cx('gr-dropdown', align === 'right' && 'gr-dropdown--right', open && 'is-open')}>
      <span onClick={() => setOpen(!open)}>{trigger}</span>
      <div className="gr-menu" role="menu">
        {items.filter((i) => i === 'sep' || !i.hidden).map((it, i) => it === 'sep' ? <div key={i} className="gr-menu__sep" /> : (
          <button key={i} role="menuitem" className={cx('gr-menu__item', it.danger && 'gr-menu__item--danger')} onClick={() => { setOpen(false); it.onClick() }}>
            {it.icon && <Icon name={it.icon} />} {it.label}
          </button>
        ))}
      </div>
    </div>
  )
}

// ---- toasts ----

interface ToastItem { id: number; text: string; tone: 'ok' | 'err' | 'info'; leaving?: boolean }
const ToastCtx = createContext<(text: string, tone?: ToastItem['tone']) => void>(() => {})

export function ToastProvider({ children }: { children: React.ReactNode }) {
  const [items, setItems] = useState<ToastItem[]>([])
  const push = useCallback((text: string, tone: ToastItem['tone'] = 'ok') => {
    const id = Date.now() + Math.random()
    setItems((x) => [...x.slice(-3), { id, text, tone }])
    setTimeout(() => setItems((x) => x.map((t) => (t.id === id ? { ...t, leaving: true } : t))), tone === 'err' ? 6000 : 3500)
    setTimeout(() => setItems((x) => x.filter((t) => t.id !== id)), tone === 'err' ? 6400 : 3900)
  }, [])
  return (
    <ToastCtx.Provider value={push}>
      {children}
      <div className="gr-toaststack" aria-live="polite">
        {items.map((t) => (
          <div key={t.id} className={cx('gr-toast', t.leaving && 'is-leaving', t.tone === 'err' && 'g-toast--err')} role="status">
            <span className="gr-toast__icon"><Icon name={t.tone === 'err' ? 'alert' : t.tone === 'info' ? 'info' : 'check'} /></span>
            {t.text}
            <button aria-label="Dismiss" onClick={() => setItems((x) => x.filter((y) => y.id !== t.id))}><Icon name="x" sm /></button>
          </div>
        ))}
      </div>
    </ToastCtx.Provider>
  )
}

export const useToast = () => useContext(ToastCtx)

// ---- misc ----

export function Copy({ text, label = 'Copy' }: { text: string; label?: string }) {
  const [done, setDone] = useState(false)
  return (
    <button className="gr-card__action" onClick={() => {
      navigator.clipboard?.writeText(text).then(() => { setDone(true); setTimeout(() => setDone(false), 1500) })
    }}><Icon name={done ? 'check' : 'clip'} sm /> {done ? 'Copied' : label}</button>
  )
}

export function CodeBlock({ children, copy = true }: { children: string; copy?: boolean }) {
  return (
    <div className="g-codeblock">
      {copy && <div className="g-codeblock__copy"><Copy text={children} /></div>}
      <pre>{children}</pre>
    </div>
  )
}

export function Crumbs({ items }: { items: { label: string; to?: string; onClick?: () => void }[] }) {
  return (
    <nav className="gr-crumbs" aria-label="Breadcrumb">
      {items.map((it, i) => (
        <React.Fragment key={i}>
          {i > 0 && <Icon name="chevron-right" sm />}
          {i === items.length - 1 ? <span aria-current="page">{it.label}</span> : <a href={it.to} onClick={(e) => { if (it.onClick) { e.preventDefault(); it.onClick() } }}>{it.label}</a>}
        </React.Fragment>
      ))}
    </nav>
  )
}

// ---- formatting ----

// ago renders a timestamp in the user's preferred style (relative "5m ago" or absolute).
export function ago(iso?: string | null): string {
  if (!iso) return '—'
  if (getAppearance().time === 'absolute') return fmtAbsolute(iso)
  const s = (Date.now() - new Date(iso).getTime()) / 1000
  if (s < 45) return 'just now'
  if (s < 3600) return `${Math.round(s / 60)}m ago`
  if (s < 86400) return `${Math.round(s / 3600)}h ago`
  if (s < 86400 * 30) return `${Math.round(s / 86400)}d ago`
  return new Date(iso).toLocaleDateString()
}

export function duration(start?: string | null, end?: string | null): string {
  if (!start) return '—'
  const ms = (end ? new Date(end).getTime() : Date.now()) - new Date(start).getTime()
  return fmtSeconds(ms / 1000)
}

export function fmtSeconds(s: number): string {
  if (!isFinite(s) || s < 0) return '—'
  if (s < 1) return '<1s'
  if (s < 60) return `${Math.round(s)}s`
  const m = Math.floor(s / 60)
  if (m < 60) return `${m}m ${Math.round(s % 60)}s`
  return `${Math.floor(m / 60)}h ${m % 60}m`
}

export function bytes(n: number): string {
  if (n < 1024) return `${n} B`
  const u = ['KB', 'MB', 'GB', 'TB']
  let i = -1
  do { n /= 1024; i++ } while (n >= 1024 && i < u.length - 1)
  return `${n.toFixed(n < 10 ? 1 : 0)} ${u[i]}`
}

export const shortSha = (s: string) => (s ? s.slice(0, 7) : '')

// Re-render every `ms` (for live durations).
export function useTick(ms = 1000, enabled = true) {
  const [, set] = useState(0)
  useEffect(() => {
    if (!enabled) return
    const t = setInterval(() => set((x) => x + 1), ms)
    return () => clearInterval(t)
  }, [ms, enabled])
}
