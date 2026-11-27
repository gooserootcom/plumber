// Per-user appearance preferences: stored in localStorage for instant, flash-free
// startup (see the inline script in index.html) and synced to the account so they
// follow the user across browsers.
import { useSyncExternalStore } from 'react'

export type ThemePref = 'system' | 'light' | 'dark'
export type AccentId = 'plumber' | 'ocean' | 'forest' | 'violet' | 'amber' | 'graphite'

export interface Appearance {
  theme: ThemePref
  accent: AccentId
  contrast: 'standard' | 'high'
  scale: number
  density: 'comfortable' | 'compact'
  radius: 'rounded' | 'subtle' | 'square'
  font: 'brand' | 'system'
  motion: 'system' | 'reduce'
  sidebar: 'auto' | 'expanded' | 'collapsed'
  logSize: number
  logWrap: boolean
  logLineNumbers: boolean
  logFollow: boolean
  codeSize: number
  time: 'relative' | 'absolute'
  clock: 'auto' | '12h' | '24h'
}

export const DEFAULTS: Appearance = {
  theme: 'system', accent: 'plumber', contrast: 'standard', scale: 1, density: 'comfortable', radius: 'rounded', font: 'brand',
  motion: 'system', sidebar: 'auto', logSize: 12.5, logWrap: true, logLineNumbers: true, logFollow: true, codeSize: 13,
  time: 'relative', clock: 'auto',
}

export const ACCENTS: { id: AccentId; label: string; swatch: [string, string] }[] = [
  { id: 'plumber', label: 'Plumber', swatch: ['#f0140a', '#b8002e'] },
  { id: 'ocean', label: 'Ocean', swatch: ['#2b7bf0', '#1a3f9e'] },
  { id: 'forest', label: 'Forest', swatch: ['#14a067', '#0a5a3a'] },
  { id: 'violet', label: 'Violet', swatch: ['#8b5cf6', '#4c1d95'] },
  { id: 'amber', label: 'Amber', swatch: ['#f59e0b', '#b45309'] },
  { id: 'graphite', label: 'Graphite', swatch: ['#5b6472', '#22262d'] },
]

export const SCALES = [0.9, 1, 1.1, 1.25]
const KEY = 'goose-appearance'

const pick = <T,>(v: unknown, ok: readonly T[], d: T): T => (ok.includes(v as T) ? (v as T) : d)
const num = (v: unknown, lo: number, hi: number, d: number) => (typeof v === 'number' && isFinite(v) ? Math.min(hi, Math.max(lo, v)) : d)
const bool = (v: unknown, d: boolean) => (typeof v === 'boolean' ? v : d)

// normalize accepts anything (old localStorage, server JSON) and returns a valid Appearance.
export function normalize(raw: unknown): Appearance {
  const r = (raw && typeof raw === 'object' ? raw : {}) as Record<string, unknown>
  const d = DEFAULTS
  return {
    theme: pick(r.theme, ['system', 'light', 'dark'] as const, d.theme),
    accent: pick(r.accent, ACCENTS.map((a) => a.id), d.accent),
    contrast: pick(r.contrast, ['standard', 'high'] as const, d.contrast),
    scale: pick(r.scale, SCALES, d.scale),
    density: pick(r.density, ['comfortable', 'compact'] as const, d.density),
    radius: pick(r.radius, ['rounded', 'subtle', 'square'] as const, d.radius),
    font: pick(r.font, ['brand', 'system'] as const, d.font),
    motion: pick(r.motion, ['system', 'reduce'] as const, d.motion),
    sidebar: pick(r.sidebar, ['auto', 'expanded', 'collapsed'] as const, d.sidebar),
    logSize: num(r.logSize, 11, 16, d.logSize),
    logWrap: bool(r.logWrap, d.logWrap),
    logLineNumbers: bool(r.logLineNumbers, d.logLineNumbers),
    logFollow: bool(r.logFollow, d.logFollow),
    codeSize: num(r.codeSize, 11, 16, d.codeSize),
    time: pick(r.time, ['relative', 'absolute'] as const, d.time),
    clock: pick(r.clock, ['auto', '12h', '24h'] as const, d.clock),
  }
}

function readLocal(): Appearance {
  try {
    const s = localStorage.getItem(KEY)
    if (s) return normalize(JSON.parse(s))
    // Migrate the old light/dark-only preference.
    const t = localStorage.getItem('goose-theme')
    if (t === 'light' || t === 'dark') return { ...DEFAULTS, theme: t }
  } catch { /* storage unavailable */ }
  return DEFAULTS
}

function writeLocal(a: Appearance) {
  try {
    localStorage.setItem(KEY, JSON.stringify(a))
    localStorage.removeItem('goose-theme')
  } catch { /* storage unavailable */ }
}

// ---- DOM application ----

const darkMQ = typeof matchMedia === 'function' ? matchMedia('(prefers-color-scheme: dark)') : null
export const resolvedTheme = (a: Appearance): 'light' | 'dark' => (a.theme === 'system' ? (darkMQ?.matches ? 'dark' : 'light') : a.theme)

// apply mirrors the inline bootstrap script in index.html; keep the two in step.
export function apply(a: Appearance) {
  const el = document.documentElement
  el.setAttribute('data-theme', resolvedTheme(a))
  el.style.colorScheme = resolvedTheme(a)
  const attrs: Record<string, string> = {
    'data-accent': a.accent, 'data-contrast': a.contrast, 'data-density': a.density, 'data-radius': a.radius, 'data-font': a.font,
    'data-motion': a.motion, 'data-sidebar': a.sidebar, 'data-log-lines': a.logLineNumbers ? 'on' : 'off',
  }
  for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v)
  el.style.setProperty('--ui-scale', String(a.scale))
  el.style.setProperty('--log-size', a.logSize + 'px')
  el.style.setProperty('--code-size', a.codeSize + 'px')
}

// ---- store ----

let state = readLocal()
const listeners = new Set<() => void>()
const emit = () => listeners.forEach((l) => l())

export const getAppearance = () => state
export const uiScale = () => state.scale

export function subscribeAppearance(l: () => void) {
  listeners.add(l)
  return () => { listeners.delete(l) }
}

export function useAppearance(): Appearance {
  return useSyncExternalStore(subscribeAppearance, getAppearance, getAppearance)
}

type SyncState = 'local' | 'saving' | 'synced' | 'error'
let sync: SyncState = 'local'
const setSync = (s: SyncState) => { sync = s; emit() }
export const useSyncState = () => useSyncExternalStore(subscribeAppearance, () => sync, () => sync)

let pushTimer: ReturnType<typeof setTimeout> | undefined
let signedIn = false

async function push(a: Appearance) {
  setSync('saving')
  try {
    const r = await fetch('/api/auth/me/appearance', { method: 'PUT', credentials: 'same-origin', headers: { 'Content-Type': 'application/json', 'X-Goose': '1' }, body: JSON.stringify(a) })
    setSync(r.ok ? 'synced' : 'error')
  } catch { setSync('error') }
}

export function setAppearance(patch: Partial<Appearance>) {
  state = normalize({ ...state, ...patch })
  writeLocal(state)
  apply(state)
  emit()
  if (signedIn) {
    clearTimeout(pushTimer)
    setSync('saving')
    pushTimer = setTimeout(() => push(state), 500)
  }
}

export const resetAppearance = () => setAppearance(DEFAULTS)

// syncFromServer runs after sign-in: the account copy wins when one exists.
export async function syncFromServer() {
  signedIn = true
  try {
    const r = await fetch('/api/auth/me/appearance', { credentials: 'same-origin', headers: { 'X-Goose': '1' } })
    if (!r.ok) { setSync('error'); return }
    const body = await r.json()
    if (body && typeof body === 'object' && Object.keys(body).length) {
      state = normalize(body)
      writeLocal(state)
      apply(state)
    }
    setSync('synced')
  } catch { setSync('error') }
}

export function signedOut() { signedIn = false; clearTimeout(pushTimer); setSync('local') }

// Follow OS theme changes while "system" is selected, and other tabs' edits.
darkMQ?.addEventListener('change', () => { if (state.theme === 'system') { apply(state); emit() } })
window.addEventListener('storage', (e) => {
  if (e.key !== KEY) return
  state = readLocal()
  apply(state)
  emit()
})
apply(state)

// ---- time formatting ----

export function fmtAbsolute(iso: string | Date, opts: { seconds?: boolean } = {}): string {
  const d = typeof iso === 'string' ? new Date(iso) : iso
  if (isNaN(d.getTime())) return '—'
  const c = state.clock
  return new Intl.DateTimeFormat(undefined, {
    month: 'short', day: 'numeric', year: d.getFullYear() === new Date().getFullYear() ? undefined : 'numeric',
    hour: 'numeric', minute: '2-digit', second: opts.seconds ? '2-digit' : undefined,
    hourCycle: c === '12h' ? 'h12' : c === '24h' ? 'h23' : undefined,
  }).format(d)
}
