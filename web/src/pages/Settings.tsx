import { useCallback, useEffect, useState } from 'react'
import { useLocation, useNavigate } from 'react-router-dom'
import { api, type Role, type User } from '../api'
import { PageHead, useAuth } from '../App'
import { Alert, Avatar, Badge, Button, Card, Confirm, Field, Input, Loading, Modal, Select, Switch, Tabs, ago, useToast } from '../ui'

type Tab = 'general' | 'users' | 'audit'

export default function Settings() {
  const loc = useLocation()
  const nav = useNavigate()
  const tab = (loc.pathname.split('/')[2] || 'general') as Tab
  return (
    <>
      <PageHead overline="Administration" title="Settings" />
      <Tabs value={tab} onChange={(t) => nav(t === 'general' ? '/settings' : `/settings/${t}`)} tabs={[
        { id: 'general', label: 'General', icon: 'settings' },
        { id: 'users', label: 'Users & roles', icon: 'users' },
        { id: 'audit', label: 'Audit log', icon: 'list' },
      ]} />
      {tab === 'general' && <General />}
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
      for (const k of ['server.url', 'retention.runs', 'smtp.host', 'smtp.port', 'smtp.user', 'smtp.from']) body[k] = v(k)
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
          <Field label="Runs to keep per pipeline" help="Older finished runs, logs and artifacts are pruned hourly. 0 keeps everything."><Input type="number" min={0} value={v('retention.runs') || '200'} onChange={(e) => set('retention.runs', e.target.value)} /></Field>
        </div>
      </Card>
      <Card title="Email (SMTP)" action={<span className="gr-caption">For <span className="gr-code">notify: - email: [...]</span></span>}>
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
