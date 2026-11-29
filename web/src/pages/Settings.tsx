import { useCallback, useEffect, useState } from 'react'
import { Link, useLocation, useNavigate } from 'react-router-dom'
import { api, type CleanRequest, type StorageOverview, type AgentStorage, type NotifyChannel, type NotifyConfig, type NotifyEvent, type NotifyRule, type Role, type User } from '../api'
import { PageHead, useAuth } from '../App'
import { Alert, Avatar, Badge, Button, Card, Confirm, Field, Input, Loading, Modal, Select, Switch, Tabs, ago, bytes, useToast } from '../ui'

type Tab = 'general' | 'storage' | 'notifications' | 'users' | 'audit'

export default function Settings() {
  const loc = useLocation()
  const nav = useNavigate()
  const tab = (loc.pathname.split('/')[2] || 'general') as Tab
  return (
    <>
      <PageHead overline="Administration" title="Settings" />
      <Tabs value={tab} onChange={(t) => nav(t === 'general' ? '/settings' : `/settings/${t}`)} tabs={[
        { id: 'general', label: 'General', icon: 'settings' },
        { id: 'storage', label: 'Storage', icon: 'box' },
        { id: 'notifications', label: 'Notifications', icon: 'bell' },
        { id: 'users', label: 'Users & roles', icon: 'users' },
        { id: 'audit', label: 'Audit log', icon: 'list' },
      ]} />
      {tab === 'general' && <General />}
      {tab === 'storage' && <Storage />}
      {tab === 'notifications' && <Notifications />}
      {tab === 'users' && <Users />}
      {tab === 'audit' && <Audit />}
    </>
  )
}

function General() {
  const [s, setS] = useState<Record<string, string | boolean> | null>(null)
  const [pw, setPw] = useState('')
  const [busy, setBusy] = useState(false)
  const toast = useToast()
  useEffect(() => { api.get<Record<string, string | boolean>>('/settings').then(setS) }, [])
  if (!s) return <Loading />
  const v = (k: string) => String(s[k] ?? '')
  const set = (k: string, val: string) => setS({ ...s, [k]: val })
  const save = async () => {
    setBusy(true)
    try {
      const body: Record<string, string> = {}
      for (const k of ['server.url', 'smtp.host', 'smtp.port', 'smtp.user', 'smtp.from']) body[k] = v(k)
      if (pw) body['smtp.password'] = pw
      setS(await api.put('/settings', body))
      setPw('')
      toast('Settings saved')
    } catch (e) { toast((e as Error).message, 'err') } finally { setBusy(false) }
  }
  return (
    <div className="gr-stack" style={{ gap: 20 }}>
      <Card title="Server">
        <div className="g-form">
          <Field label="External URL" help={`Used in notifications, webhooks and agent setup. Effective: ${v('server.url_effective')}`}><Input icon="globe" value={v('server.url')} onChange={(e) => set('server.url', e.target.value)} placeholder="https://ci.example.com" /></Field>
          <p className="gr-caption">Retention of runs, artifacts, caches and Docker images is under <Link className="g-link" to="/settings/storage">Storage</Link>.</p>
        </div>
      </Card>
      <Card title="Email (SMTP)" action={<span className="gr-caption">For email notifications</span>}>
        <div className="g-form">
          <Field label="Host"><Input value={v('smtp.host')} onChange={(e) => set('smtp.host', e.target.value)} placeholder="smtp.example.com" /></Field>
          <Field label="Port"><Input value={v('smtp.port')} onChange={(e) => set('smtp.port', e.target.value)} placeholder="587" /></Field>
          <Field label="Username"><Input value={v('smtp.user')} onChange={(e) => set('smtp.user', e.target.value)} /></Field>
          <Field label="Password" help={s['smtp.password_set'] ? 'Saved. Leave empty to keep it.' : undefined}><Input type="password" value={pw} onChange={(e) => setPw(e.target.value)} /></Field>
          <Field label="From address"><Input value={v('smtp.from')} onChange={(e) => set('smtp.from', e.target.value)} placeholder="ci@example.com" /></Field>
        </div>
      </Card>
      <div><Button variant="primary" pill icon="check" loading={busy} onClick={save}>Save settings</Button></div>
    </div>
  )
}

const channels: Record<NotifyChannel, { label: string; icon: string; target: string; placeholder: string }> = {
  slack: { label: 'Slack', icon: 'message', target: 'Incoming webhook URL', placeholder: 'https://hooks.slack.com/services/… or ${{ secrets.SLACK_WEBHOOK }}' },
  discord: { label: 'Discord', icon: 'message', target: 'Channel webhook URL', placeholder: 'https://discord.com/api/webhooks/…' },
  teams: { label: 'Microsoft Teams', icon: 'message', target: 'Incoming webhook URL', placeholder: 'https://….webhook.office.com/…' },
  webhook: { label: 'Webhook (JSON)', icon: 'globe', target: 'URL', placeholder: 'https://example.com/plumber-events' },
  email: { label: 'Email', icon: 'mail', target: 'Recipients', placeholder: 'ops@example.com, lead@example.com' },
}

const eventInfo: Record<NotifyEvent, { label: string; help: string }> = {
  started: { label: 'Started', help: 'A run begins executing' },
  approval: { label: 'Approval needed', help: 'A job is waiting at an approval gate' },
  success: { label: 'Succeeded', help: 'A run finished successfully' },
  failure: { label: 'Failed', help: 'A run failed' },
  fixed: { label: 'Fixed', help: 'A run succeeded after the previous one failed' },
  changed: { label: 'Status changed', help: 'Success ↔ failure compared with the previous run' },
  cancelled: { label: 'Cancelled', help: 'A run was cancelled' },
  always: { label: 'Any finish', help: 'Every finished run, whatever the result' },
}

const splitList = (s: string) => s.split(/[,\n]/).map((x) => x.trim()).filter(Boolean)

function Notifications() {
  const [cfg, setCfg] = useState<NotifyConfig | null>(null)
  const [edit, setEdit] = useState<NotifyRule | null>(null)
  const [del, setDel] = useState<NotifyRule | null>(null)
  const [err, setErr] = useState('')
  const toast = useToast()
  const load = useCallback(() => api.get<NotifyConfig>('/notifications').then(setCfg).catch((e) => setErr((e as Error).message)), [])
  useEffect(() => { load() }, [load])
  const save = async (rules: NotifyRule[], msg: string) => {
    const c = await api.put<NotifyConfig>('/notifications', { rules })
    setCfg(c); toast(msg)
  }
  if (err) return <Alert tone="danger" title="Could not load notifications">{err}</Alert>
  if (!cfg) return <Loading />
  const rules = cfg.rules
  const blank: NotifyRule = { id: '', name: '', enabled: true, channel: 'slack', target: '', events: [...cfg.default_events], pipelines: [], branches: [] }
  return (
    <div className="gr-stack" style={{ gap: 20 }}>
      <Card title={`${rules.length} notification rule${rules.length === 1 ? '' : 's'}`} action={<Button variant="primary" size="sm" pill icon="plus" onClick={() => setEdit(blank)}>Add rule</Button>}>
        {rules.length === 0 ? (
          <p className="gr-muted">No rules yet. A rule sends events from all pipelines (or the ones you pick) to Slack, Discord, Teams, a webhook or email.</p>
        ) : (
          <div className="gr-tablewrap"><table className="gr-table"><thead><tr><th>Rule</th><th>Events</th><th>Scope</th><th>Enabled</th><th /></tr></thead><tbody>
            {rules.map((r) => (
              <tr key={r.id}>
                <td><div className="is-strong">{r.name}</div><div className="gr-caption">{channels[r.channel]?.label || r.channel}</div></td>
                <td><div className="gr-row" style={{ gap: 4 }}>{r.events.map((e) => <Badge key={e} tone={e === 'failure' ? 'red' : e === 'success' || e === 'fixed' ? 'success' : 'outline'}>{eventInfo[e]?.label || e}</Badge>)}</div></td>
                <td className="gr-muted">{r.pipelines.length ? r.pipelines.join(', ') : 'All pipelines'}{r.branches.length ? ` · ${r.branches.join(', ')}` : ''}</td>
                <td><Switch checked={r.enabled} onChange={(v) => save(rules.map((x) => x.id === r.id ? { ...x, enabled: v } : x), v ? 'Rule enabled' : 'Rule paused').catch((e) => toast((e as Error).message, 'err'))} /></td>
                <td style={{ textAlign: 'right', whiteSpace: 'nowrap' }}>
                  <button className="gr-card__action" onClick={() => setEdit(r)}>Edit</button>{' '}
                  <button className="gr-card__action" onClick={() => setDel(r)}>Delete</button>
                </td>
              </tr>
            ))}
          </tbody></table></div>
        )}
      </Card>
      <Card title="Events" flat>
        <div className="gr-stack" style={{ gap: 8 }}>{cfg.events.map((e) => <div key={e} className="gr-row"><span className="gr-code">{e}</span><span className="gr-muted">{eventInfo[e]?.help}</span></div>)}</div>
        <p className="gr-caption" style={{ marginTop: 12 }}>Pipelines can also notify on their own with <span className="gr-code">notify: [{'{'} slack: …, on: [failure, approval] {'}'}]</span> in goose.yml. Failed deliveries are recorded in the audit log.</p>
      </Card>
      {edit && <RuleModal initial={edit} smtpReady={cfg.smtp_ready} events={cfg.events} onClose={() => setEdit(null)}
        onSave={async (r) => { await save(edit.id ? rules.map((x) => x.id === edit.id ? r : x) : [...rules, r], 'Notification rule saved'); setEdit(null) }} />}
      <Confirm open={!!del} danger title={`Delete ${del?.name}?`} confirm="Delete" onClose={() => setDel(null)} message="This rule stops sending notifications immediately."
        onConfirm={() => save(rules.filter((x) => x.id !== del!.id), 'Rule deleted')} />
    </div>
  )
}

function RuleModal({ initial, events, smtpReady, onClose, onSave }: { initial: NotifyRule; events: NotifyEvent[]; smtpReady: boolean; onClose: () => void; onSave: (r: NotifyRule) => Promise<void> }) {
  const [f, setF] = useState(initial)
  const [pipelines, setPipelines] = useState(initial.pipelines.join(', '))
  const [branches, setBranches] = useState(initial.branches.join(', '))
  const [known, setKnown] = useState<string[]>([])
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState<'' | 'save' | 'test'>('')
  const toast = useToast()
  useEffect(() => { api.get<{ name: string }[]>('/pipelines').then((l) => setKnown(l.map((p) => p.name))).catch(() => {}) }, [])
  const rule = (): NotifyRule => ({ ...f, pipelines: splitList(pipelines), branches: splitList(branches) })
  const toggle = (e: NotifyEvent, on: boolean) => setF({ ...f, events: on ? [...f.events, e] : f.events.filter((x) => x !== e) })
  const run = async (kind: 'save' | 'test') => {
    setBusy(kind); setErr('')
    try {
      if (kind === 'test') { await api.post('/notifications/test', rule()); toast('Test notification sent') }
      else await onSave(rule())
    } catch (e) { setErr((e as Error).message) } finally { setBusy('') }
  }
  const ch = channels[f.channel]
  return (
    <Modal open wide onClose={onClose} title={initial.id ? `Edit ${initial.name}` : 'Add notification rule'} icon="bell"
      footer={<><Button variant="soft" pill onClick={onClose}>Cancel</Button><Button variant="soft" pill icon="zap" loading={busy === 'test'} disabled={!f.target} onClick={() => run('test')}>Send test</Button><Button variant="primary" pill loading={busy === 'save'} onClick={() => run('save')}>Save</Button></>}>
      <div className="g-form">
        <Field label="Name"><Input value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} placeholder="Production failures to #ops" /></Field>
        <Field label="Channel"><Select value={f.channel} onChange={(e) => setF({ ...f, channel: e.target.value as NotifyChannel })} options={(Object.keys(channels) as NotifyChannel[]).map((c) => ({ value: c, label: channels[c].label }))} /></Field>
        <Field label={ch.target} style={{ gridColumn: '1/-1' }}
          help={f.channel === 'email'
            ? (smtpReady ? 'Comma-separated addresses.' : 'Configure SMTP under General first.')
            : <>Can reference a global secret, e.g. <span className="gr-code">{'${{ secrets.SLACK_WEBHOOK }}'}</span>.</>}>
          <Input value={f.target} onChange={(e) => setF({ ...f, target: e.target.value })} placeholder={ch.placeholder} />
        </Field>
        <Field label="Events" style={{ gridColumn: '1/-1' }} help={f.events.length ? undefined : 'None selected: defaults to Failed and Fixed.'}>
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(190px, 1fr))', gap: 8 }}>
            {events.map((e) => <span key={e} title={eventInfo[e]?.help}><Switch checked={f.events.includes(e)} onChange={(v) => toggle(e, v)} label={eventInfo[e]?.label || e} /></span>)}
          </div>
        </Field>
        <Field label="Pipelines" help="Names or globs, comma-separated; prefix ! to exclude. Empty = all pipelines.">
          <Input value={pipelines} onChange={(e) => setPipelines(e.target.value)} placeholder="All pipelines" list="notify-pipelines" />
          <datalist id="notify-pipelines">{known.map((n) => <option key={n} value={n} />)}</datalist>
        </Field>
        <Field label="Branches" help="Globs such as main, release/*, !feature/**. Empty = all branches.">
          <Input value={branches} onChange={(e) => setBranches(e.target.value)} placeholder="All branches" />
        </Field>
        <div style={{ gridColumn: '1/-1' }}><Switch checked={f.enabled} onChange={(v) => setF({ ...f, enabled: v })} label={f.enabled ? 'Enabled' : 'Paused'} /></div>
        {err && <div style={{ gridColumn: '1/-1' }}><Alert tone="danger" title="Something went wrong">{err}</Alert></div>}
      </div>
    </Modal>
  )
}

const roleHelp: Record<Role, string> = {
  viewer: 'Read pipelines, runs and logs',
  developer: 'Viewer + run, cancel, re-run and approve (when allowed)',
  maintainer: 'Developer + create/edit pipelines, secrets and plugins',
  admin: 'Everything, including users, agents and settings',
}

function Users() {
  const [list, setList] = useState<User[] | null>(null)
  const [edit, setEdit] = useState<Partial<User> | null>(null)
  const [del, setDel] = useState<User | null>(null)
  const { user: me } = useAuth()
  const toast = useToast()
  const load = useCallback(() => api.get<User[]>('/users').then(setList), [])
  useEffect(() => { load() }, [load])
  if (!list) return <Loading />
  return (
    <>
      <Card title={`${list.length} user${list.length === 1 ? '' : 's'}`} action={<Button variant="primary" size="sm" pill icon="plus" onClick={() => setEdit({ role: 'developer' })}>Add user</Button>}>
        <div className="gr-tablewrap"><table className="gr-table"><thead><tr><th>User</th><th>Role</th><th>Status</th><th>Created</th><th /></tr></thead><tbody>
          {list.map((u) => (
            <tr key={u.id}>
              <td><div className="gr-row" style={{ flexWrap: 'nowrap' }}><Avatar name={u.display_name || u.username} sm /><div><div className="is-strong">{u.display_name || u.username}</div><div className="gr-caption">@{u.username}{u.email && ` · ${u.email}`}</div></div></div></td>
              <td><Badge tone={u.role === 'admin' ? 'solid' : u.role === 'maintainer' ? 'red' : 'neutral'}>{u.role}</Badge></td>
              <td>{u.disabled ? <Badge tone="outline">Disabled</Badge> : <Badge tone="success">Active</Badge>}</td>
              <td className="gr-muted">{ago(u.created_at)}</td>
              <td style={{ textAlign: 'right', whiteSpace: 'nowrap' }}>
                <button className="gr-card__action" onClick={() => setEdit(u)}>Edit</button>{' '}
                {u.id !== me?.id && <button className="gr-card__action" onClick={() => setDel(u)}>Delete</button>}
              </td>
            </tr>
          ))}
        </tbody></table></div>
      </Card>
      <Card title="Roles" flat>
        <div className="gr-stack" style={{ gap: 8 }}>{(Object.keys(roleHelp) as Role[]).map((r) => <div key={r} className="gr-row"><Badge tone="outline">{r}</Badge><span className="gr-muted">{roleHelp[r]}</span></div>)}</div>
        <p className="gr-caption" style={{ marginTop: 12 }}>Approval gates can name users or a minimum role in <span className="gr-code">approval.approvers</span>.</p>
      </Card>
      {edit && <UserModal initial={edit} onClose={() => setEdit(null)} onSaved={() => { load(); toast('User saved') }} />}
      <Confirm open={!!del} danger title={`Delete ${del?.username}?`} confirm="Delete" onClose={() => setDel(null)} message="Their sessions and API tokens stop working immediately."
        onConfirm={async () => { await api.del(`/users/${del!.id}`); toast('User deleted'); load() }} />
    </>
  )
}

function UserModal({ initial, onClose, onSaved }: { initial: Partial<User>; onClose: () => void; onSaved: () => void }) {
  const [f, setF] = useState({ username: initial.username || '', display_name: initial.display_name || '', email: initial.email || '', role: initial.role || 'developer', disabled: !!initial.disabled, password: '' })
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const isNew = !initial.id
  const save = async () => {
    setBusy(true); setErr('')
    try {
      if (isNew) await api.post('/users', f)
      else await api.put(`/users/${initial.id}`, { display_name: f.display_name, email: f.email, role: f.role, disabled: f.disabled, password: f.password })
      onSaved(); onClose()
    } catch (e) { setErr((e as Error).message) } finally { setBusy(false) }
  }
  return (
    <Modal open onClose={onClose} title={isNew ? 'Add user' : `Edit ${initial.username}`} icon="user"
      footer={<><Button variant="soft" pill onClick={onClose}>Cancel</Button><Button variant="primary" pill loading={busy} onClick={save}>Save</Button></>}>
      <div className="g-form">
        <Field label="Username"><Input value={f.username} disabled={!isNew} onChange={(e) => setF({ ...f, username: e.target.value })} /></Field>
        <Field label="Display name"><Input value={f.display_name} onChange={(e) => setF({ ...f, display_name: e.target.value })} /></Field>
        <Field label="Email" style={{ gridColumn: '1/-1' }}><Input type="email" value={f.email} onChange={(e) => setF({ ...f, email: e.target.value })} /></Field>
        <Field label="Role" help={roleHelp[f.role as Role]} style={{ gridColumn: '1/-1' }}><Select value={f.role} onChange={(e) => setF({ ...f, role: e.target.value as Role })} options={Object.keys(roleHelp)} /></Field>
        <Field label={isNew ? 'Password' : 'New password'} help={isNew ? 'At least 8 characters' : 'Leave empty to keep the current password'} style={{ gridColumn: '1/-1' }}>
          <Input type="password" value={f.password} onChange={(e) => setF({ ...f, password: e.target.value })} autoComplete="new-password" />
        </Field>
        {!isNew && <div style={{ gridColumn: '1/-1' }}><Switch checked={!f.disabled} onChange={(v) => setF({ ...f, disabled: !v })} label={f.disabled ? 'Disabled' : 'Active'} /></div>}
        {err && <div style={{ gridColumn: '1/-1' }}><Alert tone="danger" title="Could not save">{err}</Alert></div>}
      </div>
    </Modal>
  )
}

const storageFields: { key: string; label: string; help: string; def: string; step?: string }[] = [
  { key: 'retention.runs', label: 'Runs to keep per pipeline', def: '200', help: 'Older finished runs are deleted with their logs and artifacts. 0 keeps every run.' },
  { key: 'retention.artifact_days', label: 'Delete artifacts after (days)', def: '0', help: 'Artifacts older than this are deleted; the run and its log stay. 0 keeps them as long as the run.' },
  { key: 'retention.artifacts_gb', label: 'Artifact storage limit (GB)', def: '0', step: '0.5', help: 'When artifacts exceed this total, the oldest ones are deleted first. 0 means no limit.' },
  { key: 'cache.max_age_days', label: 'Delete unused job caches after (days)', def: '14', help: 'A cache tarball not restored or saved for this long is deleted on each agent. 0 never deletes by age.' },
  { key: 'cache.max_gb', label: 'Job cache limit per agent (GB)', def: '0', step: '0.5', help: 'Least recently used caches are deleted until an agent is under the limit. 0 means no limit.' },
  { key: 'docker.image_days', label: 'Remove Docker images after (days)', def: '7', help: 'Images built by docker-build, dangling layers and build cache older than this are removed on each agent, along with stopped Plumber containers. 0 never removes them.' },
]

const noClean: CleanRequest = { artifacts: false, artifacts_older_than_days: 0, agent: { caches: false, tool_caches: false, workspaces: false, docker: false, docker_all: false }, agent_ids: [] }

function lastCleanup(a: AgentStorage) {
  const r = [a.last_clean, a.last_auto].filter(Boolean).sort((x, y) => (y!.finished_at > x!.finished_at ? 1 : -1))[0]
  if (!r) return <span className="gr-muted">—</span>
  const title = [...(r.details || []), ...(r.errors || []).map((e) => '! ' + e)].join('\n') || 'Nothing to remove'
  return <span title={title}>{ago(r.finished_at)} · {r.manual ? 'manual' : 'auto'} · freed {bytes(r.freed_bytes)}{r.errors?.length ? <> · <Badge tone="red">{r.errors.length} error{r.errors.length > 1 ? 's' : ''}</Badge></> : null}</span>
}

function dockerCell(rep: AgentStorage['report']) {
  if (!rep) return <span className="gr-muted">—</span>
  if (!rep.docker_available) return <span className="gr-muted">No Docker</span>
  const rows = (rep.docker || []).filter((d) => d.type === 'Images' || d.type === 'Build Cache')
  if (!rows.length) return <span className="gr-muted">—</span>
  return <div className="gr-stack" style={{ gap: 2 }}>{rows.map((d) => <span key={d.type}>{d.type === 'Images' ? 'Images' : 'Build cache'} {d.size} <span className="gr-caption">({d.reclaimable} reclaimable)</span></span>)}</div>
}

function diskCell(free: number, total: number) {
  if (!total) return <span className="gr-muted">—</span>
  const pct = Math.round((1 - free / total) * 100)
  return <span title={`${bytes(total - free)} used of ${bytes(total)}`}>{bytes(free)} free <span className="gr-caption">({pct}% used)</span></span>
}

function Storage() {
  const [o, setO] = useState<StorageOverview | null>(null)
  const [s, setS] = useState<Record<string, string>>({})
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const [req, setReq] = useState<CleanRequest>(noClean)
  const [artScope, setArtScope] = useState<'all' | 'older'>('older')
  const [olderDays, setOlderDays] = useState('30')
  const [target, setTarget] = useState('all')
  const [confirm, setConfirm] = useState(false)
  const toast = useToast()
  const load = useCallback(() => api.get<StorageOverview>('/storage').then(setO).catch((e) => setErr((e as Error).message)), [])
  useEffect(() => {
    load()
    api.get<Record<string, string | boolean>>('/settings').then((x) => {
      const out: Record<string, string> = {}
      for (const f of storageFields) out[f.key] = String(x[f.key] ?? '') || f.def
      setS(out)
    })
  }, [load])
  const working = !!o?.agents.some((a) => a.running || a.pending)
  useEffect(() => {
    if (!working) return
    const t = setInterval(load, 3000)
    return () => clearInterval(t)
  }, [working, load])

  if (err) return <Alert tone="danger" title="Could not load storage">{err}</Alert>
  if (!o) return <Loading />

  const savePolicy = async () => {
    setBusy(true)
    try {
      const body: Record<string, string> = {}
      for (const f of storageFields) body[f.key] = s[f.key] ?? ''
      await api.put('/settings', body)
      toast('Storage policy saved. It applies at the next hourly cleanup.')
      load()
    } catch (e) { toast((e as Error).message, 'err') } finally { setBusy(false) }
  }
  const ag = req.agent
  const setAg = (k: keyof CleanRequest['agent'], v: boolean) => setReq({ ...req, agent: { ...ag, [k]: v, ...(k === 'docker_all' && v ? { docker: true } : {}) } })
  const anyAgent = ag.caches || ag.tool_caches || ag.workspaces || ag.docker || ag.docker_all
  const chosen = req.artifacts || anyAgent
  const days = Math.max(0, parseInt(olderDays, 10) || 0)
  const targets = target === 'all' ? o.agents : o.agents.filter((a) => String(a.id) === target)
  const summary: string[] = []
  if (req.artifacts) summary.push(artScope === 'all' ? 'every artifact of finished runs' : `artifacts older than ${days} day${days === 1 ? '' : 's'}`)
  if (ag.caches) summary.push('all job caches')
  if (ag.tool_caches) summary.push('SonarQube and Trivy caches')
  if (ag.workspaces) summary.push('leftover workspaces')
  if (ag.docker) summary.push('Docker images built by Plumber, dangling layers, build cache and stopped Plumber containers')
  if (ag.docker_all) summary.push('every unused Docker image (pulled images will be downloaded again)')
  const runClean = async () => {
    const body: CleanRequest = { ...req, artifacts_older_than_days: artScope === 'all' ? 0 : days, agent_ids: target === 'all' ? [] : [Number(target)] }
    const r = await api.post<{ artifacts_removed: number; artifacts_freed: number; agents: string[] }>('/storage/clean', body)
    const parts: string[] = []
    if (req.artifacts) parts.push(`Deleted ${r.artifacts_removed} artifact file${r.artifacts_removed === 1 ? '' : 's'} (${bytes(r.artifacts_freed)})`)
    if (anyAgent) parts.push(r.agents.length ? `cleaning started on ${r.agents.join(', ')}` : 'no agent matched')
    toast(parts.join('; '))
    setReq(noClean)
    load()
  }

  return (
    <div className="gr-stack" style={{ gap: 20 }}>
      <Card title="Server" action={<span className="gr-caption">{o.server.data_dir}</span>}>
        <div className="gr-tablewrap"><table className="gr-table"><thead><tr><th>Artifacts</th><th>Logs</th><th>Database</th><th>Disk</th></tr></thead><tbody>
          <tr>
            <td>{bytes(o.server.artifacts_bytes)} <span className="gr-caption">({o.server.artifacts_count} files)</span></td>
            <td>{bytes(o.server.logs_bytes)}</td>
            <td>{bytes(o.server.database_bytes)}</td>
            <td>{diskCell(o.server.disk_free_bytes, o.server.disk_total_bytes)}</td>
          </tr>
        </tbody></table></div>
      </Card>

      <Card title="Agents" action={<Button size="sm" pill icon="refresh" onClick={load}>Refresh</Button>}>
        <div className="gr-tablewrap"><table className="gr-table"><thead><tr><th>Agent</th><th>Job caches</th><th>Scanner caches</th><th>Workspaces</th><th>Docker</th><th>Disk</th><th>Last cleanup</th></tr></thead><tbody>
          {o.agents.map((a) => {
            const r = a.report
            return (
              <tr key={a.id}>
                <td>
                  <div className="is-strong">{a.name}</div>
                  <div className="gr-row" style={{ gap: 4 }}>
                    {a.builtin && <Badge tone="outline">built-in</Badge>}
                    {!a.online && <Badge tone="neutral">offline</Badge>}
                    {a.running && <Badge tone="ink">cleaning…</Badge>}
                    {a.pending && <Badge tone="ink" title={a.pending_at ? `Requested ${ago(a.pending_at)}` : undefined}>{a.online ? 'clean requested' : 'clean waits for agent'}</Badge>}
                  </div>
                </td>
                {r ? <>
                  <td>{bytes(r.cache_bytes)} <span className="gr-caption">({r.cache_files})</span></td>
                  <td>{bytes(r.tool_cache_bytes)}</td>
                  <td>{bytes(r.workspace_bytes)} <span className="gr-caption">({r.workspaces})</span></td>
                  <td>{dockerCell(r)}</td>
                  <td>{diskCell(r.disk_free_bytes, r.disk_total_bytes)}</td>
                </> : <td colSpan={5} className="gr-muted">{a.online ? 'No report yet. Agents report every 15 minutes; older agents do not report.' : 'Not connected'}</td>}
                <td>{lastCleanup(a)}{r && <div className="gr-caption" title={r.at}>measured {ago(r.at)}</div>}</td>
              </tr>
            )
          })}
        </tbody></table></div>
      </Card>

      <Card title="Clean now">
        <div className="gr-stack" style={{ gap: 12 }}>
          <div className="gr-row" style={{ gap: 12, flexWrap: 'wrap', alignItems: 'center' }}>
            <Switch checked={req.artifacts} onChange={(v) => setReq({ ...req, artifacts: v })} label="Artifacts of finished runs" />
            {req.artifacts && <>
              <Select value={artScope} onChange={(e) => setArtScope(e.target.value as 'all' | 'older')} options={[{ value: 'older', label: 'Older than…' }, { value: 'all', label: 'All of them' }]} />
              {artScope === 'older' && <span className="gr-row" style={{ gap: 6, alignItems: 'center' }}><Input type="number" min={0} style={{ width: 90 }} value={olderDays} onChange={(e) => setOlderDays(e.target.value)} /> days</span>}
            </>}
          </div>
          <Switch checked={ag.caches} onChange={(v) => setAg('caches', v)} label="Job caches (cache: in goose.yml; the next run is a cache miss)" />
          <Switch checked={ag.tool_caches} onChange={(v) => setAg('tool_caches', v)} label="SonarQube and Trivy caches (downloaded again on next use)" />
          <Switch checked={ag.workspaces} onChange={(v) => setAg('workspaces', v)} label="Leftover workspaces of jobs that are not running" />
          <Switch checked={ag.docker} onChange={(v) => setAg('docker', v)} label="Docker: images built by Plumber, dangling layers, build cache, stopped Plumber containers" />
          <Switch checked={ag.docker_all} onChange={(v) => setAg('docker_all', v)} label="Docker: also every other unused image on the agent host" />
          {anyAgent && <Field label="On which agents" style={{ maxWidth: 360 }}>
            <Select value={target} onChange={(e) => setTarget(e.target.value)} options={[{ value: 'all', label: `All agents (${o.agents.length})` }, ...o.agents.map((a) => ({ value: String(a.id), label: a.name + (a.online ? '' : ' (offline)') }))]} />
          </Field>}
          {ag.docker_all && <Alert tone="danger" title="Removes images Plumber did not build">Every image not used by a container is deleted, including job and service images pulled from registries and images other tools on the same host keep. Jobs pull them again, so the next runs are slower.</Alert>}
          {anyAgent && targets.some((a) => !a.builtin) && <p className="gr-caption">Remote agents pick up the request on their next heartbeat, within about 20 seconds. An offline agent cleans when it reconnects, as long as the server has not restarted.</p>}
          <div><Button variant="danger" pill icon="trash" disabled={!chosen} onClick={() => setConfirm(true)}>Clean now…</Button></div>
        </div>
      </Card>

      <Card title="Automatic cleanup" action={<span className="gr-caption">Runs hourly on the server and on every agent</span>}>
        <div className="g-form">
          {storageFields.map((f) => (
            <Field key={f.key} label={f.label} help={f.help}>
              <Input type="number" min={0} step={f.step || '1'} value={s[f.key] ?? f.def} onChange={(e) => setS({ ...s, [f.key]: e.target.value })} />
            </Field>
          ))}
        </div>
        <div style={{ marginTop: 16 }}><Button variant="primary" pill icon="check" loading={busy} onClick={savePolicy}>Save policy</Button></div>
      </Card>

      <Confirm open={confirm} danger title="Clean storage now?" confirm="Delete" onClose={() => setConfirm(false)} onConfirm={runClean}
        message={<>
          <p>This permanently deletes:</p>
          <ul style={{ margin: '8px 0 8px 18px' }}>{summary.map((x) => <li key={x}>{x}</li>)}</ul>
          {anyAgent && <p>Agents: {targets.map((a) => a.name).join(', ') || 'none'}. Jobs running right now keep their workspaces.</p>}
        </>} />
    </div>
  )
}

function Audit() {
  const [list, setList] = useState<{ id: number; actor: string; action: string; target: string; detail: string; created_at: string }[] | null>(null)
  useEffect(() => { api.get<typeof list>('/audit?limit=300').then(setList) }, [])
  if (!list) return <Loading />
  return (
    <Card title="Recent activity">
      <div className="gr-tablewrap"><table className="gr-table"><thead><tr><th>When</th><th>Actor</th><th>Action</th><th>Target</th><th>Detail</th></tr></thead><tbody>
        {list.map((a) => <tr key={a.id}><td className="gr-muted" title={a.created_at}>{ago(a.created_at)}</td><td className="is-strong">{a.actor}</td><td><span className="gr-code">{a.action}</span></td><td>{a.target}</td><td className="gr-muted">{a.detail}</td></tr>)}
      </tbody></table></div>
    </Card>
  )
}
