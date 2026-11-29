import { useCallback, useEffect, useState } from 'react'
import { Link, useLocation, useNavigate, useParams } from 'react-router-dom'
import { api, type Pipeline, type Run, type Secret, type Stats } from '../api'
import { PageHead, useCan, useLive } from '../App'
import { useValidation } from '../components/Editor'
import { ConfigEditor } from '../components/ConfigEditor'
import { Dag } from '../components/Dag'
import { RunDialog } from '../components/RunDialog'
import { Alert, Badge, Button, Card, CodeBlock, Confirm, Copy, Crumbs, Empty, Field, Icon, IconButton, Input, Loading, Select, StatusBadge, Switch, Tabs, cx, fmtSeconds, useToast } from '../ui'
import { RunRow } from './Runs'
import { SecretsTable } from './Secrets'
import { VariablesTable } from './Variables'

interface Schedule { schedule: string; timezone: string; branch?: string; params?: Record<string, string>; catch_up: boolean; next: string[] | null; last_run?: string; tracking_since?: string; error?: string }
interface Detail { pipeline: Pipeline; favorite: boolean; last_run: Run | null; triggers: string[]; schedules?: Schedule[]; webhook_url: string; badge_url: string }

function fmtWhen(iso: string, tz: string): string {
  try {
    return new Date(iso).toLocaleString(undefined, { timeZone: tz, weekday: 'short', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', timeZoneName: 'short' })
  } catch { return new Date(iso).toLocaleString() }
}

function SchedulesCard({ items }: { items: Schedule[] }) {
  return (
    <Card title="Schedules" action={<Link className="g-link gr-caption" to="/docs/schedules">How schedules work</Link>}>
      <div className="gr-stack" style={{ gap: 14 }}>
        {items.map((s, i) => (
          <div key={i} className="gr-stack" style={{ gap: 4 }}>
            <div className="gr-row" style={{ gap: 8 }}>
              <span className="gr-code">{s.schedule}</span>
              <Badge tone="outline">{s.timezone}</Badge>
              {s.branch && <Badge tone="outline">branch {s.branch}</Badge>}
              {s.catch_up && <Badge tone="outline">catches up</Badge>}
            </div>
            {s.error ? <div className="gr-caption" style={{ color: 'var(--red, #c33)' }}>{s.error}</div> : (
              <div className="gr-caption">Next: {(s.next || []).map((n) => fmtWhen(n, s.timezone)).join(' · ') || 'never'}</div>
            )}
            <div className="gr-caption">{s.last_run ? `Last fired: ${fmtWhen(s.last_run, s.timezone)}` : s.tracking_since ? `Not fired yet · missed runs are caught up from ${fmtWhen(s.tracking_since, s.timezone)}` : 'Not fired yet'}{s.params && Object.keys(s.params).length ? ` · params ${Object.entries(s.params).map(([k, v]) => `${k}=${v}`).join(', ')}` : ''}</div>
          </div>
        ))}
      </div>
    </Card>
  )
}
type Tab = 'runs' | 'config' | 'triggers' | 'tests' | 'secrets' | 'variables' | 'settings'

export default function PipelineDetail() {
  const { id } = useParams()
  const loc = useLocation()
  const nav = useNavigate()
  const tab = (loc.pathname.split('/')[3] || 'runs') as Tab
  const [d, setD] = useState<Detail | null>(null)
  const [err, setErr] = useState('')
  const [run, setRun] = useState(false)
  const canRun = useCan('developer')
  const canEdit = useCan('maintainer')

  const load = useCallback(() => api.get<Detail>(`/pipelines/${id}`).then(setD).catch((e) => setErr(e.message)), [id])
  useEffect(() => { load() }, [load])

  if (err) return <Card><Empty title="Pipeline not found">{err}</Empty></Card>
  if (!d) return <Loading />
  const p = d.pipeline
  const setTab = (t: Tab) => nav(`/pipelines/${id}${t === 'runs' ? '' : '/' + t}`)

  return (
    <>
      <Crumbs items={[{ label: 'Pipelines', to: '/pipelines', onClick: () => nav('/pipelines') }, ...(p.folder ? [{ label: p.folder }] : []), { label: p.name }]} />
      <PageHead title={p.name} subtitle={p.description || (p.repo_url ? <span className="mono">{p.repo_url}</span> : 'Inline pipeline')}
        actions={<>
          <IconButton icon="star" label={d.favorite ? 'Unstar' : 'Star'} className={cx('g-star', d.favorite && 'is-on')}
            onClick={async () => { await api.post(`/pipelines/${p.id}/favorite`, { on: !d.favorite }); load() }} />
          {canRun && <Button variant="primary" pill icon="zap" disabled={p.paused} onClick={() => setRun(true)}>Run pipeline</Button>}
        </>}>
        {d.last_run && <StatusBadge status={d.last_run.status} />}
        {p.paused && <Badge tone="outline">Paused</Badge>}
      </PageHead>
      <Tabs value={tab} onChange={setTab} tabs={[
        { id: 'runs', label: 'Runs', icon: 'list' },
        { id: 'config', label: 'Configuration', icon: 'code' },
        { id: 'triggers', label: 'Triggers & webhooks', icon: 'zap' },
        { id: 'tests', label: 'Test health', icon: 'check' },
        ...(canEdit ? [{ id: 'secrets' as Tab, label: 'Secrets', icon: 'lock' }, { id: 'variables' as Tab, label: 'Variables', icon: 'box' }, { id: 'settings' as Tab, label: 'Settings', icon: 'settings' }] : []),
      ]} />
      {tab === 'runs' && <RunsTab p={p} />}
      {tab === 'config' && <ConfigTab p={p} onSaved={load} />}
      {tab === 'triggers' && <TriggersTab d={d} onChange={load} />}
      {tab === 'tests' && <TestHealthTab p={p} />}
      {tab === 'secrets' && canEdit && <Card title="Pipeline secrets" action={<span className="gr-caption">Override global secrets with the same name</span>}><SecretsTable pipelineId={p.id} /></Card>}
      {tab === 'variables' && canEdit && <Card title="Pipeline variables" action={<span className="gr-caption">Override global variables with the same name</span>}><VariablesTable pipelineId={p.id} /></Card>}
      {tab === 'settings' && canEdit && <SettingsTab p={p} onSaved={load} />}
      <RunDialog pipeline={p} open={run} onClose={() => setRun(false)} />
    </>
  )
}

interface FlakyTest { suite: string; name: string; runs: number; passed: number; failed: number; flips: number; same_commit: number; score: number; last_failed: string; last_run: number; last_run_id: number; last_message: string; quarantined: boolean }
interface QuarantinedTest { suite: string; name: string; reason: string; created_by: string; created_at: string }
interface TestHealth { window: number; analysed: number; flaky: FlakyTest[]; quarantined: QuarantinedTest[] }

function TestHealthTab({ p }: { p: Pipeline }) {
  const [h, setH] = useState<TestHealth | null>(null)
  const [err, setErr] = useState('')
  const [ask, setAsk] = useState<{ suite: string; name: string } | null>(null)
  const [reason, setReason] = useState('')
  const canEdit = useCan('maintainer')
  const toast = useToast()
  const load = useCallback(() => { api.get<TestHealth>(`/pipelines/${p.id}/test-health`).then(setH).catch((e) => setErr(String(e?.message || e))) }, [p.id])
  useEffect(load, [load])
  if (err) return <Alert tone="danger" title="Could not load test health">{err}</Alert>
  if (!h) return <Loading />
  const release = async (suite: string, name: string) => {
    await api.del(`/pipelines/${p.id}/quarantine?suite=${encodeURIComponent(suite)}&name=${encodeURIComponent(name)}`)
    toast(`${name} released from quarantine`); load()
  }
  const why = (f: FlakyTest) => [f.same_commit ? `passed and failed on the same commit ${f.same_commit === 1 ? 'once' : f.same_commit + ' times'}` : '', f.flips ? `${f.flips} pass/fail flips` : ''].filter(Boolean).join(' · ')
  return (
    <div className="gr-stack" style={{ gap: 20 }}>
      <Card title={`Flaky tests${h.flaky.length ? ` (${h.flaky.length})` : ''}`} action={<span className="gr-caption">Last {h.analysed} of up to {h.window} runs · <Link className="g-link" to="/docs/test-reports#flaky-tests">How detection works</Link></span>}>
        {!h.flaky.length ? <Empty title="No flaky tests found" art={false}>{h.analysed ? 'No test both passed and failed in the recent runs.' : <>No test results yet. Publish JUnit reports with <span className="gr-code">tests:</span> on a job.</>}</Empty> : (
          <div className="gr-tablewrap"><table className="gr-table"><thead><tr><th>Test</th><th>Why it looks flaky</th><th style={{ textAlign: 'right' }}>Failed</th><th>Last failure</th><th /></tr></thead><tbody>
            {h.flaky.map((f) => (
              <tr key={f.suite + f.name}>
                <td><div className="is-strong">{f.name}</div><div className="gr-caption">{f.suite}</div></td>
                <td className="gr-muted">{why(f)}</td>
                <td style={{ textAlign: 'right' }} className="mono">{f.failed}/{f.runs}</td>
                <td><Link className="g-link" to={`/runs/${f.last_run_id}?tab=tests`}>#{f.last_run}</Link>{f.last_message && <div className="gr-caption g-ellipsis" style={{ maxWidth: 280 }} title={f.last_message}>{f.last_message}</div>}</td>
                <td style={{ textAlign: 'right' }}>{f.quarantined ? <Badge tone="outline">Quarantined</Badge>
                  : canEdit && <Button size="sm" pill variant="soft" icon="lock" onClick={() => { setReason(''); setAsk({ suite: f.suite, name: f.name }) }}>Quarantine</Button>}</td>
              </tr>
            ))}
          </tbody></table></div>
        )}
      </Card>
      <Card title={`Quarantined (${h.quarantined.length})`} action={<span className="gr-caption">These tests still run, but their failures don't fail the job</span>}>
        {!h.quarantined.length ? <p className="gr-muted" style={{ margin: 0 }}>Nothing is quarantined.</p> : (
          <div className="gr-tablewrap"><table className="gr-table"><thead><tr><th>Test</th><th>Reason</th><th>By</th><th /></tr></thead><tbody>
            {h.quarantined.map((q) => (
              <tr key={q.suite + q.name}>
                <td><div className="is-strong">{q.name}</div><div className="gr-caption">{q.suite}</div></td>
                <td className="gr-muted">{q.reason || '—'}</td>
                <td className="gr-muted">{q.created_by} · {new Date(q.created_at).toLocaleDateString()}</td>
                <td style={{ textAlign: 'right' }}>{canEdit && <Button size="sm" pill variant="ghost" onClick={() => release(q.suite, q.name)}>Release</Button>}</td>
              </tr>
            ))}
          </tbody></table></div>
        )}
      </Card>
      <Confirm open={!!ask} title={`Quarantine ${ask?.name}?`} confirm="Quarantine" onClose={() => setAsk(null)}
        message={<div className="gr-stack" style={{ gap: 10 }}>
          <span>The test keeps running and reporting, but its failures stop failing jobs of {p.name}. Release it once it's fixed.</span>
          <Field label="Reason (optional)"><Input value={reason} onChange={(e) => setReason(e.target.value)} placeholder="Times out on slow agents, see ticket" /></Field>
        </div>}
        onConfirm={async () => {
          if (!ask) return
          await api.post(`/pipelines/${p.id}/quarantine`, { ...ask, reason })
          toast(`${ask.name} quarantined`); setAsk(null); load()
        }} />
    </div>
  )
}

function RunsTab({ p }: { p: Pipeline }) {
  const [runs, setRuns] = useState<Run[] | null>(null)
  const [stats, setStats] = useState<Stats | null>(null)
  const [branch, setBranch] = useState('')
  const [more, setMore] = useState(false)
  const load = useCallback(() => {
    api.get<Run[]>(`/pipelines/${p.id}/runs?limit=30${branch ? '&branch=' + encodeURIComponent(branch) : ''}`).then((r) => { setRuns(r); setMore(r.length === 30) })
    api.get<Stats>(`/pipelines/${p.id}/stats`).then(setStats)
  }, [p.id, branch])
  useEffect(() => { load() }, [load])
  useLive(load, (e) => e.type === 'run', [load])
  const branches = [...new Set((runs || []).map((r) => r.branch).filter(Boolean))]

  return (
    <div className="gr-stack" style={{ gap: 20 }}>
      {stats && stats.total > 0 && (
        <div className="g-statgrid">
          <Card className="g-statcard"><span className="gr-well"><Icon name="chart" /></span><div className="gr-stat"><span className="gr-caption">Success rate · 30d</span><span className="gr-stat__value">{Math.round(stats.success_rate * 100)}%</span></div></Card>
          <Card className="g-statcard"><span className="gr-well"><Icon name="zap" /></span><div className="gr-stat"><span className="gr-caption">Runs · 30d</span><span className="gr-stat__value">{stats.total}</span></div></Card>
          <Card className="g-statcard"><span className="gr-well"><Icon name="clock" /></span><div className="gr-stat"><span className="gr-caption">Avg duration</span><span className="gr-stat__value">{fmtSeconds(stats.avg_seconds)}</span></div></Card>
          <Card className="g-statcard">
            <div className="gr-stat" style={{ width: '100%' }}><span className="gr-caption">Recent results</span>
              <div className="g-strip">{(runs || []).slice(0, 24).reverse().map((r) => <a key={r.id} href={`/runs/${r.id}`} className={`s-${r.status}`} title={`#${r.number} ${r.status}`} />)}</div>
            </div>
          </Card>
        </div>
      )}
      <Card title="Run history" action={branches.length > 1 && <div style={{ width: 200 }}><Select value={branch} onChange={(e) => setBranch(e.target.value)} options={[{ value: '', label: 'All branches' }, ...branches.map((b) => ({ value: b, label: b }))]} /></div>}>
        {!runs ? <Loading /> : runs.length === 0 ? <Empty title="No runs yet" art={false}>Run it manually, push to the repository, or wait for a schedule.</Empty> : (
          <>
            {runs.map((r) => <RunRow key={r.id} run={r} />)}
            {more && <div style={{ textAlign: 'center', marginTop: 12 }}><Button variant="soft" pill onClick={async () => {
              const next = await api.get<Run[]>(`/pipelines/${p.id}/runs?limit=30&before=${runs[runs.length - 1].id}`)
              setRuns([...runs, ...next]); setMore(next.length === 30)
            }}>Load more</Button></div>}
          </>
        )}
      </Card>
    </div>
  )
}

function ConfigTab({ p, onSaved }: { p: Pipeline; onSaved: () => void }) {
  const canEdit = useCan('maintainer')
  const [config, setConfig] = useState(p.config)
  const [busy, setBusy] = useState(false)
  const [repoSpec, setRepoSpec] = useState<{ graph: never[]; error: string } | null>(null)
  const toast = useToast()
  const v = useValidation(config, p.config_source === 'inline')
  const dirty = config !== p.config

  useEffect(() => {
    if (p.config_source === 'repo') api.get<{ graph: never[]; error: string }>(`/pipelines/${p.id}/spec?refresh=1`).then(setRepoSpec)
  }, [p])

  if (p.config_source === 'repo') {
    return (
      <Card title={`${p.config_path} @ ${p.branch}`}>
        <div className="gr-stack" style={{ gap: 16 }}>
          <Alert title="Configuration lives in the repository">
            Edit <span className="gr-code">{p.config_path}</span> in <span className="mono">{p.repo_url}</span> and push. Each run reads the file from the commit being built.
          </Alert>
          {!repoSpec ? <Loading label="Fetching configuration…" /> : repoSpec.error ? <Alert tone="danger" title="Could not load configuration">{repoSpec.error}</Alert> : <Dag graph={repoSpec.graph} />}
        </div>
      </Card>
    )
  }

  const save = async () => {
    setBusy(true)
    try {
      await api.put(`/pipelines/${p.id}`, { ...p, config })
      toast('Configuration saved')
      onSaved()
    } catch (e) { toast((e as Error).message, 'err') } finally { setBusy(false) }
  }

  return (
    <ConfigEditor config={config} onChange={setConfig} v={v} readOnly={!canEdit} height="560px" actions={canEdit && <>
      {dirty && <Button variant="ghost" size="sm" pill onClick={() => setConfig(p.config)}>Discard</Button>}
      <Button variant="primary" size="sm" pill icon="check" loading={busy} disabled={!dirty || !v?.valid} onClick={save}>Save</Button>
    </>} />
  )
}

function TriggersTab({ d, onChange }: { d: Detail; onChange: () => void }) {
  const p = d.pipeline
  const canEdit = useCan('maintainer')
  const toast = useToast()
  const [secret, setSecret] = useState(p.webhook_secret || '')
  const hook = d.webhook_url
  const md = `[![build](${d.badge_url})](${location.origin}/pipelines/${p.id})`
  const curl = `curl -X POST "${hook}?token=${secret || '<webhook-secret>'}" \\\n  -H 'Content-Type: application/json' \\\n  -d '{"branch": "${p.branch}", "commit": ""}'`
  const desc: Record<string, string> = {
    push: 'Runs on pushes to matching branches (webhook)', pull_request: 'Runs for pull/merge requests (webhook)', tag: 'Runs when matching tags are pushed (webhook)',
    cron: 'Runs on a schedule', poll: 'Polls the repository for new commits', upstream: 'Runs after another pipeline finishes', manual: 'Can be started from the UI or API',
  }
  return (
    <div className="g-split">
      <div className="gr-stack" style={{ gap: 20 }}>
        <Card title="Active triggers" action={<span className="gr-caption">Declared under <span className="gr-code">on:</span> in goose.yml</span>}>
          {d.triggers.length === 0 ? <p className="gr-muted">No triggers declared.</p> : (
            <div className="gr-stack" style={{ gap: 10 }}>{d.triggers.map((t) => (
              <div key={t} className="gr-row" style={{ flexWrap: 'nowrap' }}><span className="gr-well gr-well--sm"><Icon name={{ push: 'upload', pull_request: 'share', tag: 'star', cron: 'calendar', poll: 'refresh', upstream: 'workflow', manual: 'user' }[t] || 'zap'} sm /></span>
                <div><div className="gr-label">{t.replace('_', ' ')}</div><div className="gr-caption">{desc[t]}</div></div></div>
            ))}</div>
          )}
        </Card>
        {!!d.schedules?.length && <SchedulesCard items={d.schedules} />}
        <Card title="Webhook" action={canEdit && <Button variant="soft" size="sm" pill icon="refresh" onClick={async () => {
          const r = await api.post<{ webhook_secret: string }>(`/pipelines/${p.id}/webhook-secret`)
          setSecret(r.webhook_secret); toast('Webhook secret rotated'); onChange()
        }}>Rotate secret</Button>}>
          <div className="gr-stack" style={{ gap: 14 }}>
            <p className="gr-muted">Point GitHub, GitLab, Gitea or Bitbucket at this URL (content type JSON). Signatures are verified with the secret; branch, tag and path filters from <span className="gr-code">on:</span> apply.</p>
            <Field label="Payload URL"><div className="gr-row" style={{ flexWrap: 'nowrap' }}><Input value={hook} readOnly className="mono" /><Copy text={hook} /></div></Field>
            {canEdit && <Field label="Secret" help="GitHub/Gitea: “Secret”. GitLab: “Secret token”. Generic: ?token= or X-Goose-Token."><div className="gr-row" style={{ flexWrap: 'nowrap' }}><Input value={secret} readOnly className="mono" type="password" onFocus={(e) => (e.target.type = 'text')} onBlur={(e) => (e.target.type = 'password')} /><Copy text={secret} /></div></Field>}
            <div><div className="gr-overline" style={{ marginBottom: 8 }}>Generic trigger</div><CodeBlock>{curl}</CodeBlock></div>
          </div>
        </Card>
      </div>
      <Card title="Status badge">
        <div className="gr-stack" style={{ gap: 14 }}>
          <img src={`/badge/${encodeURIComponent(p.name)}.svg?t=${Date.now()}`} alt="status badge" style={{ height: 20, alignSelf: 'flex-start' }} />
          <CodeBlock>{md}</CodeBlock>
          <p className="gr-caption">Add <span className="gr-code">?branch=main</span> to show a specific branch.</p>
        </div>
      </Card>
    </div>
  )
}

function SettingsTab({ p, onSaved }: { p: Pipeline; onSaved: () => void }) {
  const [f, setF] = useState(p)
  const [secrets, setSecrets] = useState<Secret[]>([])
  const [del, setDel] = useState(false)
  const [busy, setBusy] = useState(false)
  const toast = useToast()
  const nav = useNavigate()
  useEffect(() => { api.get<Secret[]>('/secrets').then((s) => setSecrets(s.filter((x) => x.pipeline_id === 0 || x.pipeline_id === p.id))) }, [p.id])
  const set = (k: keyof Pipeline, v: unknown) => setF({ ...f, [k]: v })
  const save = async () => {
    setBusy(true)
    try {
      const r = await api.put<{ spec_error: string }>(`/pipelines/${p.id}`, f)
      toast(r.spec_error ? `Saved, but the config could not be loaded: ${r.spec_error}` : 'Settings saved', r.spec_error ? 'err' : 'ok')
      onSaved()
    } catch (e) { toast((e as Error).message, 'err') } finally { setBusy(false) }
  }
  return (
    <div className="gr-stack" style={{ gap: 20 }}>
      <Card title="General">
        <div className="g-form">
          <Field label="Name"><Input value={f.name} onChange={(e) => set('name', e.target.value)} /></Field>
          <Field label="Folder"><Input icon="folder" value={f.folder} onChange={(e) => set('folder', e.target.value)} /></Field>
          <Field label="Description" style={{ gridColumn: '1/-1' }}><Input value={f.description} onChange={(e) => set('description', e.target.value)} /></Field>
        </div>
      </Card>
      <Card title="Source">
        <div className="g-form">
          <Field label="Repository URL" style={{ gridColumn: '1/-1' }}><Input icon="link" value={f.repo_url} onChange={(e) => set('repo_url', e.target.value)} placeholder="https://github.com/acme/app.git" /></Field>
          <Field label="Default branch"><Input value={f.branch} onChange={(e) => set('branch', e.target.value)} /></Field>
          <Field label="Credential"><Select value={f.credential} onChange={(e) => set('credential', e.target.value)} options={[{ value: '', label: 'None' }, ...secrets.map((s) => ({ value: s.name, label: s.name + (s.pipeline_id ? ' (pipeline)' : '') }))]} /></Field>
          <Field label="Configuration source"><Select value={f.config_source} onChange={(e) => set('config_source', e.target.value)} options={[{ value: 'inline', label: 'Inline (edited here)' }, { value: 'repo', label: 'File in repository' }]} /></Field>
          {f.config_source === 'repo' && <Field label="Config path"><Input value={f.config_path} onChange={(e) => set('config_path', e.target.value)} /></Field>}
        </div>
      </Card>
      <Card title="Availability">
        <Switch checked={f.paused} onChange={(v) => set('paused', v)} label={f.paused ? 'Paused: webhooks, schedules and manual runs are ignored' : 'Active'} />
      </Card>
      <div className="gr-row">
        <Button variant="primary" pill icon="check" loading={busy} onClick={save}>Save settings</Button>
        <span className="gr-spacer" />
        <Button variant="danger" pill icon="trash" onClick={() => setDel(true)}>Delete pipeline</Button>
      </div>
      <Confirm open={del} danger title={`Delete ${p.name}?`} confirm="Delete forever" onClose={() => setDel(false)}
        message="All runs, logs, artifacts and pipeline secrets and variables are removed. This cannot be undone."
        onConfirm={async () => { await api.del(`/pipelines/${p.id}`); toast('Pipeline deleted'); nav('/pipelines') }} />
    </div>
  )
}
