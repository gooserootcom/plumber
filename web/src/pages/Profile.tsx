import { useCallback, useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { api, type User } from '../api'
import { PageHead, useAuth } from '../App'
import { Alert, Avatar, Badge, Button, Card, CodeBlock, Field, Input, Loading, ago, useToast } from '../ui'

interface Token { id: number; name: string; created_at: string; last_used: string | null }

export default function Profile() {
  const { user, setUser } = useAuth()
  const [f, setF] = useState({ display_name: user?.display_name || '', email: user?.email || '', current_password: '', new_password: '' })
  const [busy, setBusy] = useState(false)
  const toast = useToast()
  const nav = useNavigate()
  const save = async () => {
    setBusy(true)
    try {
      const u = await api.put<User>('/auth/me', f)
      setUser(u)
      setF({ ...f, current_password: '', new_password: '' })
      toast('Profile updated')
    } catch (e) { toast((e as Error).message, 'err') } finally { setBusy(false) }
  }
  return (
    <>
      <PageHead overline="Account" title="Your profile" actions={<Button variant="soft" pill icon="palette" onClick={() => nav('/appearance')}>Appearance</Button>}>
        <Badge tone="solid">{user?.role}</Badge>
      </PageHead>
      <div className="g-split">
        <div className="gr-stack" style={{ gap: 20 }}>
          <Card title="Profile">
            <div className="gr-row" style={{ marginBottom: 18 }}><Avatar name={user?.display_name || user?.username || ''} /><div><div className="gr-label">@{user?.username}</div><div className="gr-caption">Member since {new Date(user?.created_at || '').toLocaleDateString()}</div></div></div>
            <div className="g-form">
              <Field label="Display name"><Input value={f.display_name} onChange={(e) => setF({ ...f, display_name: e.target.value })} /></Field>
              <Field label="Email"><Input type="email" value={f.email} onChange={(e) => setF({ ...f, email: e.target.value })} /></Field>
            </div>
          </Card>
          <Card title="Change password">
            <div className="g-form">
              <Field label="Current password"><Input type="password" value={f.current_password} onChange={(e) => setF({ ...f, current_password: e.target.value })} autoComplete="current-password" /></Field>
              <Field label="New password" help="At least 8 characters"><Input type="password" value={f.new_password} onChange={(e) => setF({ ...f, new_password: e.target.value })} autoComplete="new-password" /></Field>
            </div>
          </Card>
          <div><Button variant="primary" pill icon="check" loading={busy} onClick={save}>Save changes</Button></div>
        </div>
        <Tokens />
      </div>
    </>
  )
}

function Tokens() {
  const [list, setList] = useState<Token[] | null>(null)
  const [name, setName] = useState('')
  const [fresh, setFresh] = useState('')
  const toast = useToast()
  const load = useCallback(() => api.get<Token[]>('/tokens').then(setList), [])
  useEffect(() => { load() }, [load])
  const create = async () => {
    const r = await api.post<{ token: string }>('/tokens', { name })
    setFresh(r.token); setName(''); load()
  }
  return (
    <Card title="API tokens">
      <div className="gr-stack" style={{ gap: 14 }}>
        <p className="gr-muted" style={{ fontSize: 13 }}>For scripts and the API. Tokens act with your role.</p>
        <div className="gr-row" style={{ flexWrap: 'nowrap' }}>
          <Input placeholder="Token name, e.g. deploy-script" value={name} onChange={(e) => setName(e.target.value)} />
          <Button variant="primary" pill disabled={!name} onClick={create}>Create</Button>
        </div>
        {fresh && <Alert tone="success" title="Copy your token now; it won't be shown again"><div style={{ marginTop: 8 }}><CodeBlock>{fresh}</CodeBlock></div></Alert>}
        {!list ? <Loading /> : list.length === 0 ? <p className="gr-caption">No tokens yet.</p> : list.map((t) => (
          <div key={t.id} className="gr-row" style={{ borderTop: '1px solid var(--line)', paddingTop: 10 }}>
            <div style={{ flex: 1 }}><div className="gr-label">{t.name}</div><div className="gr-caption">created {ago(t.created_at)} · {t.last_used ? `used ${ago(t.last_used)}` : 'never used'}</div></div>
            <button className="gr-card__action" onClick={async () => { await api.del(`/tokens/${t.id}`); toast('Token revoked'); load() }}>Revoke</button>
          </div>
        ))}
        <CodeBlock>{`curl -X POST ${location.origin}/api/pipelines/<id>/run \\\n  -H "Authorization: Bearer $GOOSE_TOKEN" \\\n  -H 'Content-Type: application/json' \\\n  -d '{"branch":"main","params":{"target":"staging"}}'`}</CodeBlock>
      </div>
    </Card>
  )
}
