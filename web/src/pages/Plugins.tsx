import { useCallback, useEffect, useMemo, useState } from 'react'
import { useLocation, useNavigate } from 'react-router-dom'
import { api, type CatalogPlugin, type CustomPlugin, type JenkinsPlugin, type PluginInfo } from '../api'
import { PageHead, useCan } from '../App'
import { YamlEditor } from '../components/Editor'
import { Alert, Badge, Button, Card, CodeBlock, Confirm, Drawer, Empty, Field, Icon, Input, Loading, Search, Seg, Spin, Tabs, useToast } from '../ui'

type Tab = 'native' | 'jenkins'

export default function Plugins() {
  const loc = useLocation()
  const nav = useNavigate()
  const tab: Tab = loc.pathname.includes('/jenkins') ? 'jenkins' : 'native'
  return (
    <>
      <PageHead overline="Extend" title="Plugins" subtitle="Steps you can use with uses: in goose.yml. Native plugins run on agents; Jenkins plugins run through the Jenkins bridge." />
      <Tabs value={tab} onChange={(t) => nav(t === 'native' ? '/plugins' : '/plugins/jenkins')} tabs={[
        { id: 'native', label: 'Plumber plugins', icon: 'layers' },
        { id: 'jenkins', label: 'Jenkins bridge', icon: 'link' },
      ]} />
      {tab === 'native' ? <Native /> : <Jenkins />}
    </>
  )
}

// ---------------- native ----------------

const manifestTemplate = `name: hello
description: Greets someone (example manifest plugin)
category: Examples
inputs:
  who:
    description: Who to greet
    default: world
# image: alpine:3.20      # optional: run in its own container
run: |
  echo "Hello, $INPUT_WHO! Building $GOOSE_PIPELINE #$GOOSE_RUN_NUMBER"

# Alternatively, package a Jenkins plugin step:
# jenkins: |
#   recordIssues tools: [checkStyle(pattern: '\${{ inputs.pattern }}')]
`

function Native() {
  const [d, setD] = useState<{ builtin: PluginInfo[]; custom: CustomPlugin[] } | null>(null)
  const [q, setQ] = useState('')
  const [open, setOpen] = useState<PluginInfo | null>(null)
  const [edit, setEdit] = useState<string | null>(null)
  const [del, setDel] = useState<string | null>(null)
  const canEdit = useCan('maintainer')
  const toast = useToast()
  const load = useCallback(() => api.get<{ builtin: PluginInfo[]; custom: CustomPlugin[] }>('/plugins').then(setD), [])
  useEffect(() => { load() }, [load])
  if (!d) return <Loading />
  const all = [...d.builtin, ...d.custom.filter((c) => c.info).map((c) => c.info!)]
  const shown = all.filter((p) => !q || (p.name + p.description + p.category).toLowerCase().includes(q.toLowerCase()))
  const cats = [...new Set(shown.map((p) => p.category))]
  const customOf = (name: string) => d.custom.find((c) => c.name === name)

  return (
    <>
      <div className="gr-row" style={{ justifyContent: 'space-between' }}>
        <Search value={q} onChange={setQ} placeholder="Search plugins" />
        {canEdit && <Button variant="primary" pill icon="plus" onClick={() => setEdit(manifestTemplate)}>New plugin</Button>}
      </div>
      {d.custom.filter((c) => c.error).map((c) => <Alert key={c.id} tone="danger" title={`Plugin ${c.name} is invalid`}>{c.error}</Alert>)}
      {cats.map((cat) => (
        <div key={cat} className="gr-stack" style={{ gap: 12 }}>
          <div className="g-folder"><Icon name="layers" sm /> {cat}</div>
          <div className="g-cardgrid">
            {shown.filter((p) => p.category === cat).map((p) => (
              <button key={p.name} className="gr-card g-plugincard g-plcard" style={{ textAlign: 'left', border: 0, cursor: 'pointer', font: 'inherit', color: 'inherit' }} onClick={() => setOpen(p)}>
                <h4><span className="gr-well gr-well--sm"><Icon name={p.kind === 'jenkins' ? 'link' : p.kind === 'manifest' ? 'box' : 'zap'} sm /></span>{p.name}
                  <Badge tone={p.kind === 'builtin' ? 'neutral' : p.kind === 'jenkins' ? 'red' : 'outline'}>{p.kind}</Badge></h4>
                <p className="gr-muted" style={{ fontSize: 13, lineHeight: '20px' }}>{p.description}</p>
              </button>
            ))}
          </div>
        </div>
      ))}
      <Drawer open={!!open} onClose={() => setOpen(null)} title={open?.name || ''}
        footer={open && customOf(open.name) && canEdit && <div className="gr-row">
          <Button variant="soft" pill icon="edit" onClick={() => { setEdit(customOf(open.name)!.manifest); setOpen(null) }}>Edit manifest</Button>
          <Button variant="ghost" pill icon="trash" onClick={() => { setDel(open.name); setOpen(null) }}>Delete</Button>
        </div>}>
        {open && (
          <div className="gr-stack" style={{ gap: 18 }}>
            <p className="gr-muted">{open.description}</p>
            <div><div className="gr-overline" style={{ marginBottom: 8 }}>Usage</div><CodeBlock>{open.example}</CodeBlock></div>
            {open.inputs.length > 0 && (
              <div>
                <div className="gr-overline" style={{ marginBottom: 8 }}>Inputs (with:)</div>
                <div className="gr-tablewrap"><table className="gr-table"><tbody>
                  {open.inputs.map((i) => <tr key={i.name}><td className="mono is-strong" style={{ whiteSpace: 'nowrap' }}>{i.name}{i.required && <span style={{ color: 'var(--primary)' }}> *</span>}</td><td className="gr-muted">{i.description}{i.default && <> · default <span className="gr-code">{i.default}</span></>}</td></tr>)}
                </tbody></table></div>
              </div>
            )}
          </div>
        )}
      </Drawer>
      {edit !== null && <ManifestEditor initial={edit} onClose={() => setEdit(null)} onSaved={() => { load(); toast('Plugin saved') }} />}
      <Confirm open={!!del} danger title={`Delete plugin ${del}?`} confirm="Delete" onClose={() => setDel(null)} message="Pipelines using it will fail with “unknown plugin”."
        onConfirm={async () => { await api.del(`/plugins/${encodeURIComponent(del!)}`); toast('Plugin deleted'); load() }} />
    </>
  )
}

function ManifestEditor({ initial, onClose, onSaved }: { initial: string; onClose: () => void; onSaved: () => void }) {
  const [src, setSrc] = useState(initial)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  return (
    <Drawer open onClose={onClose} title="Plugin manifest" footer={<div className="gr-row"><Button variant="primary" pill loading={busy} onClick={async () => {
      setBusy(true); setErr('')
      try { await api.post('/plugins', { manifest: src }); onSaved(); onClose() } catch (e) { setErr((e as Error).message) } finally { setBusy(false) }
    }}>Save plugin</Button><Button variant="ghost" pill onClick={onClose}>Cancel</Button></div>}>
      <div className="gr-stack" style={{ gap: 14 }}>
        <p className="gr-muted" style={{ fontSize: 13 }}>Inputs arrive as <span className="gr-code">INPUT_NAME</span> environment variables and as <span className="gr-code">{'${{ inputs.name }}'}</span>. Use exactly one of <span className="gr-code">run</span> or <span className="gr-code">jenkins</span>.</p>
        <YamlEditor value={src} onChange={setSrc} height="440px" />
        {err && <Alert tone="danger" title="Invalid manifest">{err}</Alert>}
      </div>
    </Drawer>
  )
}

// ---------------- Jenkins bridge ----------------

interface BridgeStatus {
  mode: 'disabled' | 'managed' | 'external'; url: string; user: string; path_map: string; node: string; port: string; image: string; plugins: string
  has_token: boolean; container?: string; reachable?: boolean; error?: string; pending_installs?: number; restart_required?: boolean
  info?: { version: string; executors: number; plugins: number; pipeline: boolean }
}

function Jenkins() {
  const [s, setS] = useState<BridgeStatus | null>(null)
  const [busy, setBusy] = useState('')
  const isAdmin = useCan('admin')
  const toast = useToast()
  const load = useCallback(() => api.get<BridgeStatus>('/jenkins').then(setS).catch((e) => toast(e.message, 'err')), [toast])
  useEffect(() => { load() }, [load])
  useEffect(() => {
    if (!s || s.mode === 'disabled' || (s.reachable && !s.pending_installs)) return
    const t = setInterval(load, 5000)
    return () => clearInterval(t)
  }, [s, load])
  if (!s) return <Loading />

  const managed = async (action: string) => {
    setBusy(action)
    try { await api.post(`/jenkins/managed/${action}`); toast(action === 'start' ? 'Starting Jenkins… first boot downloads plugins and takes a few minutes' : `Jenkins ${action}ed`, 'info'); load() }
    catch (e) { toast((e as Error).message, 'err') } finally { setBusy('') }
  }

  return (
    <div className="gr-stack" style={{ gap: 20 }}>
      <Card>
        <div className="gr-row" style={{ alignItems: 'flex-start', flexWrap: 'nowrap' }}>
          <span className="gr-well gr-well--brand gr-well--lg"><Icon name="link" /></span>
          <div style={{ flex: 1, minWidth: 0 }}>
            <h3 className="gr-h3">How the Jenkins bridge works</h3>
            <p className="gr-muted" style={{ marginTop: 6 }}>
              Jenkins plugins need the Jenkins runtime, so Plumber uses a Jenkins controller as a <b style={{ display: 'inline', color: 'var(--heading)' }}>plugin host</b>.
              A <span className="gr-code">uses: jenkins</span> step becomes a short-lived Pipeline job that runs on the Plumber job's own workspace.
              Its console streams into your Plumber log and its result decides the step. Run a <b style={{ display: 'inline', color: 'var(--heading)' }}>managed</b> controller in Docker, or connect an <b style={{ display: 'inline', color: 'var(--heading)' }}>existing</b> Jenkins.
            </p>
          </div>
        </div>
      </Card>
      <div className="g-split">
        <BridgeConfig s={s} onSaved={load} isAdmin={isAdmin} />
        <Card title="Status">
          {s.mode === 'disabled' ? <p className="gr-muted">The bridge is disabled. Jenkins steps fail with a hint to enable it.</p> : (
            <div className="gr-stack" style={{ gap: 14 }}>
              <div className="gr-row">
                {s.reachable ? <Badge tone="success"><span className="gr-dot" /> Connected</Badge> : <Badge tone="red">Not reachable</Badge>}
                {s.info?.version && <Badge tone="neutral">Jenkins {s.info.version}</Badge>}
                {s.info && <Badge tone="neutral">{s.info.plugins} plugins</Badge>}
                {s.mode === 'managed' && <Badge tone="outline">container: {s.container}</Badge>}
              </div>
              <div className="mono gr-muted" style={{ wordBreak: 'break-all' }}>{s.url}</div>
              {s.info && !s.info.pipeline && <Alert tone="danger" title="Pipeline plugin missing">Install <span className="gr-code">workflow-aggregator</span> on the controller. The bridge needs it to run steps.</Alert>}
              {!s.reachable && s.error && <Alert tone={s.mode === 'managed' && s.container === 'running' ? 'info' : 'danger'} title={s.mode === 'managed' && s.container === 'running' ? 'Jenkins is starting' : 'Connection failed'}>
                {s.mode === 'managed' && s.container === 'running' ? <span className="gr-row"><Spin /> First boot installs plugins; this page refreshes automatically.</span> : s.error}</Alert>}
              {s.restart_required && <Alert title="Restart required">Newly installed plugins activate after a restart.</Alert>}
              {s.mode === 'managed' && isAdmin && (
                <div className="gr-row">
                  {s.container !== 'running' ? <Button variant="primary" pill icon="zap" loading={busy === 'start'} onClick={() => managed('start')}>Start Jenkins</Button>
                    : <Button variant="soft" pill icon="x" loading={busy === 'stop'} onClick={() => managed('stop')}>Stop</Button>}
                  <Button variant="ghost" pill icon="refresh" loading={busy === 'recreate'} onClick={() => managed('recreate')}>Recreate</Button>
                  <a className="gr-btn gr-btn--ghost gr-btn--pill" href="/api/jenkins/managed/logs" target="_blank"><Icon name="file" /> Container logs</a>
                </div>
              )}
              {s.reachable && (s.restart_required || (s.pending_installs || 0) > 0) && (
                <Button variant="secondary" pill icon="refresh" onClick={async () => { await api.post('/jenkins/restart'); toast('Jenkins is restarting', 'info'); load() }}>Restart Jenkins</Button>
              )}
            </div>
          )}
        </Card>
      </div>
      {s.reachable && <><Installed /><Marketplace /></>}
      <Card title="Using Jenkins plugins in goose.yml" flat>
        <CodeBlock>{`steps:
  # 1. Call one plugin step with named arguments
  - uses: jenkins/junit
    with: { testResults: "target/surefire-reports/*.xml", allowEmptyResults: true }

  # 2. Positional argument: use "_"
  - uses: jenkins/archiveArtifacts
    with: { _: "dist/**" }

  # 3. Any Pipeline snippet (multiple steps, closures, credentials…)
  - uses: jenkins
    with:
      plugins: [warnings-ng, htmlpublisher]   # checked before running
      script: |
        recordIssues tools: [eslint(pattern: 'eslint.xml')]
        publishHTML target: [reportDir: 'coverage', reportFiles: 'index.html', reportName: 'Coverage']`}</CodeBlock>
      </Card>
    </div>
  )
}

function BridgeConfig({ s, onSaved, isAdmin }: { s: BridgeStatus; onSaved: () => void; isAdmin: boolean }) {
  const [f, setF] = useState({ mode: s.mode, url: s.url, user: s.user, token: '', path_map: s.path_map, node: s.node, port: s.port || '8099', image: s.image })
  const [busy, setBusy] = useState(false)
  const toast = useToast()
  const set = (k: string, v: string) => setF({ ...f, [k]: v })
  return (
    <Card title="Configuration">
      <div className="gr-stack" style={{ gap: 16 }}>
        <Seg value={f.mode} onChange={(v) => set('mode', v)} options={[{ value: 'disabled', label: 'Disabled' }, { value: 'managed', label: 'Managed', icon: 'box' }, { value: 'external', label: 'Existing Jenkins', icon: 'globe' }]} />
        {f.mode === 'managed' && (
          <div className="g-form">
            <Field label="Host port" help="Bound to 127.0.0.1 only"><Input value={f.port} onChange={(e) => set('port', e.target.value)} /></Field>
            <Field label="Image"><Input value={f.image} placeholder="jenkins/jenkins:lts-jdk21" onChange={(e) => set('image', e.target.value)} /></Field>
            <p className="gr-caption" style={{ gridColumn: '1/-1' }}>Plumber creates <span className="gr-code">goose-jenkins</span> with a persistent home volume, an admin account and the Pipeline plugins, and mounts the built-in agent's work directory at the same path so steps see the job workspace.</p>
          </div>
        )}
        {f.mode === 'external' && (
          <div className="g-form">
            <Field label="Jenkins URL" style={{ gridColumn: '1/-1' }}><Input icon="globe" value={f.url} onChange={(e) => set('url', e.target.value)} placeholder="https://jenkins.example.com" /></Field>
            <Field label="Username"><Input value={f.user} onChange={(e) => set('user', e.target.value)} /></Field>
            <Field label="API token" help={s.has_token ? 'Saved. Leave empty to keep it.' : 'User → Configure → API Token'}><Input type="password" value={f.token} onChange={(e) => set('token', e.target.value)} /></Field>
            <Field label="Node label" help="Where bridge steps run (default: built-in)"><Input value={f.node} onChange={(e) => set('node', e.target.value)} /></Field>
            <Field label="Path mapping" help="agentPath=jenkinsPath when the workspace is mounted elsewhere"><Input value={f.path_map} onChange={(e) => set('path_map', e.target.value)} placeholder="/data/work=/mnt/goose" /></Field>
          </div>
        )}
        {isAdmin ? <div><Button variant="primary" pill loading={busy} onClick={async () => {
          setBusy(true)
          try { await api.put('/jenkins', f); toast('Bridge settings saved'); onSaved() } catch (e) { toast((e as Error).message, 'err') } finally { setBusy(false) }
        }}>Save</Button></div> : <p className="gr-caption">Only administrators can change bridge settings.</p>}
      </div>
    </Card>
  )
}

function Installed() {
  const [list, setList] = useState<JenkinsPlugin[] | null>(null)
  const [q, setQ] = useState('')
  const [all, setAll] = useState(false)
  useEffect(() => { api.get<JenkinsPlugin[]>('/jenkins/plugins').then(setList).catch(() => setList([])) }, [])
  const shown = useMemo(() => (list || []).filter((p) => !q || (p.name + p.title).toLowerCase().includes(q.toLowerCase())), [list, q])
  return (
    <Card title={`Installed on the bridge${list ? ` · ${list.length}` : ''}`} action={<Search value={q} onChange={setQ} placeholder="Filter installed" />}>
      {!list ? <Loading /> : (
        <>
          <div className="g-labels">
            {(all || q ? shown : shown.slice(0, 40)).map((p) => (
              <a key={p.name} href={`https://plugins.jenkins.io/${p.name}/`} target="_blank" rel="noreferrer" style={{ textDecoration: 'none' }}>
                <Badge tone={p.active ? 'neutral' : 'outline'} title={p.title}>{p.name} <span className="gr-muted">{p.version}</span>{p.has_update && <Icon name="arrow-up" sm />}</Badge>
              </a>
            ))}
          </div>
          {!q && shown.length > 40 && <button className="gr-card__action" style={{ marginTop: 12 }} onClick={() => setAll(!all)}>{all ? 'Show fewer' : `Show all ${shown.length}`}</button>}
        </>
      )}
    </Card>
  )
}

function Marketplace() {
  const [q, setQ] = useState('')
  const [res, setRes] = useState<{ plugins: CatalogPlugin[]; total: number } | null>(null)
  const [err, setErr] = useState('')
  const [queued, setQueued] = useState<Record<string, boolean>>({})
  const canEdit = useCan('maintainer')
  const toast = useToast()
  useEffect(() => {
    setErr('')
    const t = setTimeout(() => api.get<{ plugins: CatalogPlugin[]; total: number }>(`/jenkins/catalog?q=${encodeURIComponent(q)}&limit=36`).then(setRes).catch((e) => setErr(e.message)), 300)
    return () => clearTimeout(t)
  }, [q])
  const install = async (p: CatalogPlugin) => {
    try {
      await api.post('/jenkins/plugins/install', { names: [p.name] })
      setQueued({ ...queued, [p.name]: true })
      toast(`Installing ${p.title || p.name}${p.dependencies.length ? ` and ${p.dependencies.length} dependencies` : ''}`, 'info')
    } catch (e) { toast((e as Error).message, 'err') }
  }
  return (
    <Card title="Jenkins plugin marketplace" action={<Search value={q} onChange={setQ} placeholder="Search 1,900+ Jenkins plugins" />}>
      {err ? <Alert tone="danger" title="Update center unavailable">{err}</Alert> : !res ? <Loading label="Loading the Jenkins update center…" /> : res.plugins.length === 0 ? <Empty title="No plugins found" art={false} /> : (
        <>
          <div className="gr-row" style={{ marginBottom: 14, justifyContent: 'space-between' }}>
            <span className="gr-caption">{res.total} plugins{q ? ` matching “${q}”` : ', most popular first'}</span>
            <span className="gr-caption"><Icon name="info" sm style={{ verticalAlign: '-3px' }} /> Required dependencies are installed automatically</span>
          </div>
          <div className="g-cardgrid">
            {res.plugins.map((p) => (
              <div key={p.name} className="gr-card gr-card--flat g-plugincard">
                <h4 style={{ justifyContent: 'space-between' }}><span className="g-ellipsis">{p.title || p.name}</span><Badge tone="neutral">{p.version}</Badge></h4>
                <div className="mono gr-muted" style={{ fontSize: 12 }}>{p.name}</div>
                <p className="gr-muted" style={{ fontSize: 13, lineHeight: '20px', flex: 1 }}>{p.excerpt}</p>
                <div className="g-labels">{p.labels.slice(0, 3).map((l) => <Badge key={l} tone="outline">{l}</Badge>)}</div>
                <div className="gr-row" style={{ justifyContent: 'space-between' }}>
                  <a className="gr-card__action" href={p.url} target="_blank" rel="noreferrer"><Icon name="globe" sm /> Docs</a>
                  {canEdit && (queued[p.name] ? <Badge tone="success"><Icon name="check" sm /> Queued</Badge> :
                    <Button variant="soft" size="sm" pill icon="download" onClick={() => install(p)}>Install</Button>)}
                </div>
              </div>
            ))}
          </div>
        </>
      )}
    </Card>
  )
}
