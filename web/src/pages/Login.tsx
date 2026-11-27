import { useState } from 'react'
import { api, type User } from '../api'
import { Alert, Button, Field, Input, Logo } from '../ui'

// Login doubles as the first-run setup screen (creates the first admin).
export function Login({ setup, onDone }: { setup: boolean; onDone: (u: User) => void }) {
  const [username, setUsername] = useState(setup ? 'admin' : '')
  const [password, setPassword] = useState('')
  const [confirm, setConfirm] = useState('')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    setErr('')
    if (setup && password !== confirm) { setErr('Passwords do not match'); return }
    setBusy(true)
    try {
      const u = await api.post<User>(setup ? '/setup' : '/auth/login', { username, password, display_name: username })
      onDone(u)
    } catch (e) {
      setErr((e as Error).message)
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="gr-signin">
      <div className="gr-signin__brand">
        <Logo kind="symbol-white" className="gr-signin__mark" />
        <Logo kind="plumber-white" className="gr-logo" style={{ width: 200, position: 'relative' }} />
        <div style={{ marginTop: 'auto', position: 'relative', maxWidth: 520 }}>
          <div className="gr-overline" style={{ color: 'rgba(255,255,255,.8)' }}>Continuous delivery</div>
          <h1 className="gr-signin__title">Pipelines as simple as a list of steps.</h1>
          <p style={{ fontSize: 16, lineHeight: '26px', color: 'rgba(255,255,255,.88)' }}>
            One small YAML file, live logs, approvals, matrix builds, remote agents, and the whole Jenkins plugin ecosystem through the built-in bridge.
          </p>
        </div>
        <div style={{ marginTop: 48, position: 'relative', fontSize: 13, color: 'rgba(255,255,255,.8)' }}>© {new Date().getFullYear()} Gooseroot</div>
      </div>
      <div className="gr-signin__form">
        <form className="gr-card gr-signin__card" onSubmit={submit}>
          <h2 className="gr-h2">{setup ? 'Set up Plumber' : 'Welcome back'}</h2>
          <p className="gr-muted" style={{ margin: '6px 0 28px' }}>
            {setup ? 'Create the first administrator account for this server.' : 'Sign in to your Plumber workspace.'}
          </p>
          <div className="gr-stack" style={{ gap: 18 }}>
            <Field label="Username">
              <Input icon="user" value={username} onChange={(e) => setUsername(e.target.value)} autoFocus autoComplete="username" required />
            </Field>
            <Field label="Password" help={setup ? 'At least 8 characters.' : undefined}>
              <Input icon="lock" type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete={setup ? 'new-password' : 'current-password'} required />
            </Field>
            {setup && (
              <Field label="Confirm password">
                <Input icon="lock" type="password" value={confirm} onChange={(e) => setConfirm(e.target.value)} autoComplete="new-password" required />
              </Field>
            )}
            {err && <Alert tone="danger" title={setup ? 'Setup failed' : 'Sign-in failed'}>{err}</Alert>}
            <Button variant="primary" size="lg" block type="submit" loading={busy}>
              {setup ? 'Create admin account' : 'Sign in'}
            </Button>
          </div>
          <p className="gr-caption" style={{ textAlign: 'center', marginTop: 26 }}>
            {setup ? 'You can invite more people from Settings → Users.' : 'Need access? Ask an administrator to create an account.'}
          </p>
        </form>
      </div>
    </div>
  )
}
