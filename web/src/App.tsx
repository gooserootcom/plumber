import React, { createContext, lazy, Suspense, useCallback, useContext, useEffect, useState } from 'react'
import { BrowserRouter, Link, NavLink, Navigate, Route, Routes, useLocation, useNavigate } from 'react-router-dom'
import { api, can, subscribe, type Role, type User } from './api'
import { Avatar, Icon, IconButton, Loading, Logo, Seg, ToastProvider, cx } from './ui'
import { Login } from './pages/Login'
import { resolvedTheme, setAppearance, signedOut, syncFromServer, useAppearance } from './appearance'

const Dashboard = lazy(() => import('./pages/Dashboard'))
const Pipelines = lazy(() => import('./pages/Pipelines'))
const PipelineNew = lazy(() => import('./pages/PipelineNew'))
const PipelineDetail = lazy(() => import('./pages/PipelineDetail'))
const RunDetail = lazy(() => import('./pages/RunDetail'))
const Runs = lazy(() => import('./pages/Runs'))
const Agents = lazy(() => import('./pages/Agents'))
const Secrets = lazy(() => import('./pages/Secrets'))
const Variables = lazy(() => import('./pages/Variables'))
const Plugins = lazy(() => import('./pages/Plugins'))
const Settings = lazy(() => import('./pages/Settings'))
const Profile = lazy(() => import('./pages/Profile'))
const Docs = lazy(() => import('./pages/Docs'))
const Appearance = lazy(() => import('./pages/Appearance'))

interface AuthCtx { user: User | null; setUser: (u: User | null) => void; logout: () => void }
const Auth = createContext<AuthCtx>({ user: null, setUser: () => {}, logout: () => {} })
export const useAuth = () => useContext(Auth)
export const useCan = (r: Role) => can(useAuth().user, r)

// useTheme exposes the resolved light/dark theme; setting it pins an explicit choice.
export function useTheme() {
  const a = useAppearance()
  const set = (t: string) => setAppearance({ theme: t === 'dark' ? 'dark' : 'light' })
  return [resolvedTheme(a), set] as const
}

export default function App() {
  const [user, setUser] = useState<User | null>(null)
  const [state, setState] = useState<'loading' | 'setup' | 'login' | 'ready'>('loading')

  const load = useCallback(async () => {
    try {
      const s = await api.get<{ needs_setup: boolean }>('/setup')
      if (s.needs_setup) { setState('setup'); return }
      const u = await api.get<User>('/auth/me')
      setUser(u)
      setState('ready')
    } catch {
      setState('login')
    }
  }, [])

  useEffect(() => { load() }, [load])
  useEffect(() => { if (state === 'ready') syncFromServer(); else if (state === 'login') signedOut() }, [state])
  useEffect(() => {
    const h = () => { setUser(null); setState('login') }
    window.addEventListener('goose:unauthorized', h)
    return () => window.removeEventListener('goose:unauthorized', h)
  }, [])

  const logout = async () => {
    await api.post('/auth/logout').catch(() => {})
    setUser(null)
    setState('login')
  }

  if (state === 'loading') return <div className="g-full"><Loading label="Starting Plumber…" /></div>
  if (state !== 'ready') return <ToastProvider><Login setup={state === 'setup'} onDone={(u) => { setUser(u); setState('ready') }} /></ToastProvider>

  return (
    <Auth.Provider value={{ user, setUser, logout }}>
      <ToastProvider>
        <BrowserRouter future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
          <Shell>
            <Suspense fallback={<Loading />}>
              <Routes>
                <Route path="/" element={<Dashboard />} />
                <Route path="/pipelines" element={<Pipelines />} />
                <Route path="/pipelines/new" element={<PipelineNew />} />
                <Route path="/pipelines/:id/*" element={<PipelineDetail />} />
                <Route path="/runs" element={<Runs />} />
                <Route path="/runs/:id" element={<RunDetail />} />
                <Route path="/agents" element={<Agents />} />
                <Route path="/secrets" element={<Secrets />} />
                <Route path="/variables" element={<Variables />} />
                <Route path="/plugins/*" element={<Plugins />} />
                <Route path="/settings/*" element={<Settings />} />
                <Route path="/profile" element={<Profile />} />
                <Route path="/docs/*" element={<Docs />} />
                <Route path="/appearance" element={<Appearance />} />
                <Route path="*" element={<Navigate to="/" replace />} />
              </Routes>
            </Suspense>
          </Shell>
        </BrowserRouter>
      </ToastProvider>
    </Auth.Provider>
  )
}

interface NavItem { to: string; label: string; icon: string; role?: Role; end?: boolean; count?: number }

function useLiveCounts() {
  const [counts, setCounts] = useState({ active: 0, approvals: 0, offline: 0 })
  useEffect(() => {
    let t: ReturnType<typeof setTimeout> | undefined
    const load = () => api.get<{ active: unknown[]; approvals: unknown[]; agents: { total: number; online: number } }>('/dashboard')
      .then((d) => setCounts({ active: d.active.length, approvals: d.approvals.length, offline: d.agents.total - d.agents.online })).catch(() => {})
    load()
    const unsub = subscribe((e) => { if (e.type === 'run' || e.type === 'job') { clearTimeout(t); t = setTimeout(load, 600) } })
    const iv = setInterval(load, 30000)
    return () => { unsub(); clearInterval(iv); clearTimeout(t) }
  }, [])
  return counts
}

function Shell({ children }: { children: React.ReactNode }) {
  const { user, logout } = useAuth()
  const [theme, setTheme] = useTheme()
  const counts = useLiveCounts()
  const [menu, setMenu] = useState(false)
  const loc = useLocation()
  const nav = useNavigate()
  useEffect(() => { setMenu(false); window.scrollTo(0, 0) }, [loc.pathname])

  const main: NavItem[] = [
    { to: '/', label: 'Dashboard', icon: 'grid', end: true },
    { to: '/pipelines', label: 'Pipelines', icon: 'workflow' },
    { to: '/runs', label: 'Runs', icon: 'list', count: counts.active },
    { to: '/agents', label: 'Agents', icon: 'monitor' },
  ]
  const manage: NavItem[] = [
    { to: '/plugins', label: 'Plugins', icon: 'layers', role: 'maintainer' },
    { to: '/secrets', label: 'Secrets', icon: 'lock', role: 'maintainer' },
    { to: '/variables', label: 'Variables', icon: 'box', role: 'maintainer' },
    { to: '/settings', label: 'Settings', icon: 'settings', role: 'admin' },
    { to: '/docs', label: 'Docs', icon: 'file' },
    { to: '/appearance', label: 'Appearance', icon: 'palette' },
  ]
  const item = (n: NavItem) => (!n.role || can(user, n.role)) && (
    <NavLink key={n.to} to={n.to} end={n.end} className={({ isActive }) => cx('gr-sidebar__item', isActive && 'is-active')} title={n.label}>
      <Icon name={n.icon} /><span className="g-label">{n.label}</span>
      {!!n.count && <span className="g-side-count">{n.count}</span>}
    </NavLink>
  )

  return (
    <div className="g-shell">
      <nav className="gr-sidebar gr-sidebar--wide" aria-label="Main">
        <Link to="/" aria-label="Plumber home"><Logo kind="plumber-white" className="gr-sidebar__logo g-logo-full" /><span className="gr-sidebar__logo g-logo-mark" aria-hidden="true">pb</span></Link>
        {main.map(item)}
        <div className="g-side-section">Manage</div>
        {manage.map(item)}
        <span className="gr-sidebar__spacer" />
        <Link to="/profile" className="g-side-user" style={{ textDecoration: 'none' }} title="Profile">
          <Avatar name={user?.display_name || user?.username || '?'} sm />
          <div style={{ minWidth: 0 }}><b className="g-ellipsis" style={{ display: 'block', fontSize: 13 }}>{user?.display_name || user?.username}</b><small>{user?.role}</small></div>
        </Link>
        <button className="gr-sidebar__item" onClick={logout} title="Sign out"><Icon name="logout" /><span className="g-label">Sign out</span></button>
      </nav>

      <main className="g-main">
        <div className="g-mobilebar">
          <Logo kind="plumber-white" style={{ width: 120, display: 'block' }} />
          <span style={{ flex: 1 }} />
          <IconButton icon={theme === 'dark' ? 'sun' : 'moon'} label="Toggle theme" onClick={() => setTheme(theme === 'dark' ? 'light' : 'dark')} />
          <IconButton icon={menu ? 'x' : 'menu'} label="Menu" onClick={() => setMenu(!menu)} />
        </div>
        {menu && (
          <div className="g-mobilenav">
            {[...main, ...manage].filter((n) => !n.role || can(user, n.role)).map((n) => (
              <Link key={n.to} to={n.to}><Icon name={n.icon} />{n.label}</Link>
            ))}
            <Link to="/profile"><Icon name="user" />Profile</Link>
            <a href="#" onClick={(e) => { e.preventDefault(); logout() }}><Icon name="logout" />Sign out</a>
          </div>
        )}
        <header className="g-topbar">
          <GlobalSearch />
          <span className="gr-spacer" />
          {counts.approvals > 0 && (
            <button className="gr-btn gr-btn--soft gr-btn--sm gr-btn--pill" onClick={() => nav('/?focus=approvals')}>
              <Icon name="lock" sm /> {counts.approvals} awaiting approval
            </button>
          )}
          <div className="gr-hide-sm">
            <Seg value={theme} onChange={setTheme} options={[{ value: 'light', label: 'Light', icon: 'sun' }, { value: 'dark', label: 'Dark', icon: 'moon' }]} />
          </div>
          {can(user, 'maintainer') && (
            <button className="gr-btn gr-btn--ink gr-btn--pill gr-topnav__cta" onClick={() => nav('/pipelines/new')}>
              <Icon name="plus" /><span className="gr-hide-sm">New pipeline</span>
            </button>
          )}
        </header>
        {children}
      </main>
    </div>
  )
}

// GlobalSearch jumps to pipelines by name (⌘K / Ctrl+K).
function GlobalSearch() {
  const [q, setQ] = useState('')
  const [items, setItems] = useState<{ id: number; name: string; folder: string }[]>([])
  const [open, setOpen] = useState(false)
  const nav = useNavigate()
  const ref = React.useRef<HTMLInputElement>(null)
  useEffect(() => {
    const k = (e: KeyboardEvent) => { if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') { e.preventDefault(); ref.current?.focus() } }
    window.addEventListener('keydown', k)
    return () => window.removeEventListener('keydown', k)
  }, [])
  useEffect(() => {
    if (!open) return
    api.get<{ id: number; name: string; folder: string }[]>('/pipelines').then(setItems).catch(() => {})
  }, [open])
  const hits = items.filter((p) => !q || (p.folder + '/' + p.name).toLowerCase().includes(q.toLowerCase())).slice(0, 8)
  return (
    <div style={{ position: 'relative', flex: '1 1 260px', maxWidth: 420 }}>
      <label className="gr-search" style={{ width: '100%' }}>
        <Icon name="search" />
        <input ref={ref} placeholder="Jump to pipeline…" value={q} onChange={(e) => setQ(e.target.value)} onFocus={() => setOpen(true)}
          onBlur={() => setTimeout(() => setOpen(false), 150)} aria-label="Search pipelines"
          onKeyDown={(e) => { if (e.key === 'Enter' && hits[0]) { nav(`/pipelines/${hits[0].id}`); setQ(''); ref.current?.blur() } }} />
        <span className="gr-kbd gr-hide-sm">⌘ K</span>
      </label>
      {open && hits.length > 0 && (
        <div className="gr-menu" style={{ position: 'absolute', top: 'calc(100% + 8px)', left: 0, right: 0, zIndex: 50 }}>
          {hits.map((p) => (
            <button key={p.id} className="gr-menu__item" onMouseDown={() => { nav(`/pipelines/${p.id}`); setQ('') }}>
              <Icon name="workflow" /> <span className="g-ellipsis">{p.folder ? <span className="gr-muted">{p.folder} / </span> : null}{p.name}</span>
            </button>
          ))}
        </div>
      )}
    </div>
  )
}

// useLive re-runs `load` (debounced) when matching live events arrive.
export function useLive(load: () => void, match: (e: { type: string; run_id?: number; job_id?: number }) => boolean = () => true, deps: unknown[] = []) {
  useEffect(() => {
    let t: ReturnType<typeof setTimeout> | undefined
    const unsub = subscribe((e) => { if (match(e)) { clearTimeout(t); t = setTimeout(load, 250) } })
    return () => { unsub(); clearTimeout(t) }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, deps)
}

export function PageHead({ title, overline, subtitle, actions, children }: { title: React.ReactNode; overline?: React.ReactNode; subtitle?: React.ReactNode; actions?: React.ReactNode; children?: React.ReactNode }) {
  return (
    <div className="g-pagehead">
      <div className="g-pagehead__text">
        {overline && <div className="gr-overline">{overline}</div>}
        <div className="g-title-row"><h1 className="gr-h1" style={{ fontSize: 30, lineHeight: '36px' }}>{title}</h1>{children}</div>
        {subtitle && <div className="gr-muted">{subtitle}</div>}
      </div>
      {actions && <div className="g-pagehead__actions">{actions}</div>}
    </div>
  )
}
