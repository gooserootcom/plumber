import { Fragment, useCallback, useEffect, useMemo, useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { api, type Artifact, type GraphNode, type Job, type Run, type TestCase } from '../api'
import { useCan, useLive } from '../App'
import { Dag } from '../components/Dag'
import { YamlEditor } from '../components/Editor'
import { LogViewer, stepSummary } from '../components/LogViewer'
import { Alert, Badge, Button, Card, Confirm, Crumbs, Empty, Field, Icon, Loading, StatusBadge, StatusIcon, Tabs, Textarea, ago, bytes, cx, duration, shortSha, useTick, useToast } from '../ui'

interface Detail { run: Run; jobs: Job[]; artifacts: Artifact[]; tests: { passed: number; failed: number; skipped: number }; graph: GraphNode[] }
type Tab = 'logs' | 'tests' | 'artifacts' | 'config' | 'params'

export default function RunDetail() {
  const { id } = useParams()
  const [sp, setSp] = useSearchParams()
  const nav = useNavigate()
  const toast = useToast()
  const [d, setD] = useState<Detail | null>(null)
  const [err, setErr] = useState('')
  const [tab, setTab] = useState<Tab>(() => (['logs', 'tests', 'artifacts', 'config', 'params'].includes(sp.get('tab') || '') ? sp.get('tab') as Tab : 'logs'))
  const [cancel, setCancel] = useState(false)
  const [busy, setBusy] = useState(false)
  const canRun = useCan('developer')

  const load = useCallback(() => api.get<Detail>(`/runs/${id}`).then(setD).catch((e) => setErr(e.message)), [id])
  useEffect(() => { setD(null); load() }, [load])
  useLive(load, (e) => e.run_id === Number(id), [id])
  useTick(1000, !!d && !['success', 'failed', 'cancelled'].includes(d.run.status))

  const selected = useMemo(() => {
    if (!d) return null
    const want = Number(sp.get('job'))
    return d.jobs.find((j) => j.id === want) || d.jobs.find((j) => j.status === 'failed') || d.jobs.find((j) => j.status === 'running') ||
      d.jobs.find((j) => j.status === 'waiting') || d.jobs[0] || null
  }, [d, sp])

  if (err) return <Card><Empty title="Run not found">{err}</Empty></Card>
  if (!d) return <Loading />
  const { run, jobs } = d
  const active = !['success', 'failed', 'cancelled'].includes(run.status)
  const pick = (jid: number) => { setSp({ job: String(jid) }, { replace: true }); setTab('logs') }
  const waiting = jobs.filter((j) => j.status === 'waiting')
  const stages = [...new Set(jobs.map((j) => j.stage))]

  const rerun = async () => {
    setBusy(true)
    try { const r = await api.post<Run>(`/runs/${run.id}/rerun`); toast(`Started #${r.number}`); nav(`/runs/${r.id}`) } catch (e) { toast((e as Error).message, 'err') } finally { setBusy(false) }
  }

  return (
    <>
      <Crumbs items={[{ label: 'Pipelines', to: '/pipelines', onClick: () => nav('/pipelines') }, { label: run.pipeline_name, to: `/pipelines/${run.pipeline_id}`, onClick: () => nav(`/pipelines/${run.pipeline_id}`) }, { label: `#${run.number}` }]} />
      <div className="g-pagehead">
        <div className="g-pagehead__text">
          <div className="g-title-row">
            <StatusIcon status={run.status} size={34} />
            <h1 className="gr-h1" style={{ fontSize: 28, lineHeight: '34px' }}>{run.pipeline_name} <span className="gr-muted">#{run.number}</span></h1>
            <StatusBadge status={run.status} />
          </div>
          {run.commit_message && <div className="gr-muted g-ellipsis">{run.commit_message.split('\n')[0]}</div>}
        </div>
        <div className="g-pagehead__actions">
          {canRun && active && <Button variant="secondary" pill icon="x" onClick={() => setCancel(true)}>Cancel</Button>}
          {canRun && !active && <Button variant="primary" pill icon="refresh" loading={busy} onClick={rerun}>Re-run</Button>}
        </div>
      </div>

      <Card>
        <dl className="g-runhead" style={{ margin: 0 }}>
          <div className="g-kv"><dt>Trigger</dt><dd>{run.trigger}{run.actor ? ` · ${run.actor}` : ''}</dd></div>
          <div className="g-kv"><dt>{run.tag ? 'Tag' : 'Branch'}</dt><dd><span className="g-chip"><Icon name={run.tag ? 'star' : 'workflow'} />{run.tag || run.branch || '—'}</span></dd></div>
          <div className="g-kv"><dt>Commit</dt><dd className="mono">{shortSha(run.commit_sha) || '—'}</dd></div>
          <div className="g-kv"><dt>Started</dt><dd title={run.started_at || ''}>{ago(run.started_at || run.created_at)}</dd></div>
          <div className="g-kv"><dt>Duration</dt><dd>{duration(run.started_at, run.finished_at)}</dd></div>
          <div className="g-kv"><dt>Jobs</dt><dd>{jobs.filter((j) => j.status === 'success').length}/{jobs.length} passed</dd></div>
        </dl>
        {run.error && run.status !== 'success' && <div style={{ marginTop: 18 }}><Alert tone={run.status === 'failed' ? 'danger' : 'info'} title={run.status === 'failed' ? 'Run failed' : 'Note'}>{run.error}</Alert></div>}
      </Card>

      {waiting.map((j) => <ApprovalBanner key={j.id} job={j} onDone={load} />)}

      {d.graph.length > 0 && jobs.length > 1 && <Card title="Pipeline"><Dag graph={d.graph} jobs={jobs} active={selected?.id} onSelect={pick} /></Card>}

      <Tabs value={tab} onChange={setTab} tabs={[
        { id: 'logs', label: 'Logs', icon: 'list' },
        { id: 'tests', label: 'Tests', icon: 'check', count: d.tests.failed + d.tests.passed + d.tests.skipped },
        { id: 'artifacts', label: 'Artifacts', icon: 'box', count: d.artifacts.length },
        { id: 'params', label: 'Parameters', icon: 'filter', count: Object.keys(run.params || {}).length },
        { id: 'config', label: 'Configuration', icon: 'code' },
      ]} />

      {tab === 'logs' && (
        jobs.length === 0 ? <Card><Empty title="No jobs" art={false}>{run.error || 'This run has no jobs.'}</Empty></Card> : (
          <div className="g-runlayout">
            <Card style={{ padding: 10 }}>
              <div className="g-joblist">
                {stages.map((st) => (
                  <div key={st}>
                    {stages.length > 1 && <div className="g-stagehdr">{st || 'Jobs'}</div>}
                    {jobs.filter((j) => j.stage === st).map((j) => (
                      <button key={j.id} className={cx('g-jobitem', selected?.id === j.id && 'is-active')} onClick={() => pick(j.id)}>
                        <StatusIcon status={j.status} size={20} />
                        <span className="g-jobitem__name" title={j.name}>{j.name}</span>
                        <small>{j.started_at ? duration(j.started_at, j.finished_at) : j.status === 'waiting' ? 'approval' : ''}</small>
                      </button>
                    ))}
                  </div>
                ))}
              </div>
            </Card>
            {selected && (
              <div className="gr-stack" style={{ gap: 12, minWidth: 0 }}>
                <JobMeta job={selected} />
                <LogViewer key={selected.id + ':' + selected.attempt} job={selected} />
              </div>
            )}
          </div>
        )
      )}
      {tab === 'tests' && <TestsTab runId={run.id} summary={d.tests} jobs={jobs} />}
      {tab === 'artifacts' && <ArtifactsTab artifacts={d.artifacts} jobs={jobs} />}
      {tab === 'params' && (
        <Card title="Parameters">
          {Object.keys(run.params || {}).length === 0 ? <p className="gr-muted">This run had no parameters.</p> : (
            <div className="gr-tablewrap"><table className="gr-table"><thead><tr><th>Name</th><th>Value</th></tr></thead><tbody>
              {Object.entries(run.params).map(([k, v]) => <tr key={k}><td className="is-strong mono">{k}</td><td className="mono">{v}</td></tr>)}
            </tbody></table></div>
          )}
        </Card>
      )}
      {tab === 'config' && <Card title="goose.yml used by this run"><YamlEditor value={run.config || ''} readOnly height="520px" /></Card>}

      <Confirm open={cancel} title={`Cancel run #${run.number}?`} message="Running jobs are stopped and pending jobs will not start." confirm="Cancel run" danger
        onClose={() => setCancel(false)} onConfirm={async () => { await api.post(`/runs/${run.id}/cancel`); toast('Run cancelled'); load() }} />
    </>
  )
}

function JobMeta({ job }: { job: Job }) {
  const outputs = Object.entries(job.outputs || {})
  return (
    <div className="gr-row" style={{ gap: 8 }}>
      {job.agent_name && <Badge tone="neutral"><Icon name="monitor" sm /> {job.agent_name}</Badge>}
      {Object.entries(job.matrix || {}).map(([k, v]) => <Badge key={k} tone="outline">{k}: {v}</Badge>)}
      {job.labels?.length > 0 && <Badge tone="neutral"><Icon name="filter" sm /> {job.labels.join(', ')}</Badge>}
      {job.approved_by && <Badge tone="success"><Icon name="check" sm /> approved by {job.approved_by}</Badge>}
      {job.allow_failure && <Badge tone="outline">allowed to fail</Badge>}
      {outputs.map(([k, v]) => <Badge key={k} tone="red" title="job output">{k}={v.length > 30 ? v.slice(0, 30) + '…' : v}</Badge>)}
      <span className="gr-caption">{stepSummary(job)}</span>
      {job.error && job.status === 'failed' && <span className="gr-caption" style={{ color: 'var(--danger)' }}>{job.error}</span>}
    </div>
  )
}

function ApprovalBanner({ job, onDone }: { job: Job; onDone: () => void }) {
  const [comment, setComment] = useState('')
  const [busy, setBusy] = useState<'' | 'yes' | 'no'>('')
  const toast = useToast()
  const act = async (approve: boolean) => {
    setBusy(approve ? 'yes' : 'no')
    try {
      await api.post(`/jobs/${job.id}/approve`, { approve, comment })
      toast(approve ? 'Approved' : 'Rejected')
      onDone()
    } catch (e) { toast((e as Error).message, 'err') } finally { setBusy('') }
  }
  return (
    <div className="g-banner-warn">
      <span className="gr-well" style={{ background: 'var(--surface)', color: 'var(--warn)' }}><Icon name="lock" /></span>
      <div style={{ flex: '1 1 260px' }}>
        <b>{job.approval_message || `Approve ${job.name}?`}</b>
        <div style={{ fontSize: 13 }}>{job.name} is waiting{job.approvers?.length ? ` for ${job.approvers.join(', ')}` : ''}.</div>
      </div>
      {job.can_approve ? (
        <div className="gr-row" style={{ flex: '1 1 360px' }}>
          <div style={{ flex: 1, minWidth: 160 }}><Field><Textarea placeholder="Comment (optional)" value={comment} onChange={(e) => setComment(e.target.value)} style={{ minHeight: 44, height: 44 }} /></Field></div>
          <Button variant="soft" pill loading={busy === 'no'} onClick={() => act(false)}>Reject</Button>
          <Button variant="primary" pill icon="check" loading={busy === 'yes'} onClick={() => act(true)}>Approve</Button>
        </div>
      ) : <span style={{ fontSize: 13 }}>You are not an approver for this gate.</span>}
    </div>
  )
}

function TestsTab({ runId, summary, jobs }: { runId: number; summary: Detail['tests']; jobs: Job[] }) {
  const [cases, setCases] = useState<TestCase[] | null>(null)
  const [filter, setFilter] = useState<'all' | 'failed' | 'passed' | 'skipped'>('all')
  const [open, setOpen] = useState<number | null>(null)
  useEffect(() => { api.get<TestCase[]>(`/runs/${runId}/tests`).then(setCases) }, [runId, summary.failed, summary.passed])
  const total = summary.passed + summary.failed + summary.skipped
  if (!cases) return <Loading />
  if (!total) return <Card><Empty title="No test results" art={false}>Add <span className="gr-code">tests: [reports/*.xml]</span> to a job, or use the <span className="gr-code">junit</span> step, to publish JUnit reports.</Empty></Card>
  const jobName = (id: number) => jobs.find((j) => j.id === id)?.name || ''
  const shown = cases.filter((c) => filter === 'all' || c.status === filter)
  return (
    <Card title={`${total} tests`} action={<div className="g-pill-filter">
      {(['all', 'failed', 'passed', 'skipped'] as const).map((f) => <button key={f} className={filter === f ? 'is-on' : ''} onClick={() => setFilter(f)}>{f}{f !== 'all' ? ` · ${summary[f]}` : ''}</button>)}
    </div>}>
      <div className="g-statgrid" style={{ marginBottom: 18 }}>
        <div className="gr-row"><StatusIcon status="success" /> <b>{summary.passed}</b> <span className="gr-muted">passed</span></div>
        <div className="gr-row"><StatusIcon status="failed" /> <b>{summary.failed}</b> <span className="gr-muted">failed</span></div>
        <div className="gr-row"><StatusIcon status="skipped" /> <b>{summary.skipped}</b> <span className="gr-muted">skipped</span></div>
      </div>
      <div className="gr-tablewrap"><table className="gr-table"><thead><tr><th style={{ width: 40 }} /><th>Test</th><th>Suite</th><th>Job</th><th style={{ textAlign: 'right' }}>Time</th></tr></thead><tbody>
        {shown.slice(0, 500).map((c) => (
          <Fragment key={c.id}>
            <tr className={c.message ? 'is-click' : ''} onClick={() => c.message && setOpen(open === c.id ? null : c.id)}>
              <td><StatusIcon status={c.status === 'passed' ? 'success' : c.status} size={18} /></td>
              <td className="is-strong">{c.name}{c.quarantined && <> <Badge tone="outline" title="Quarantined for this pipeline: a failure doesn't fail the job">quarantined</Badge></>}</td><td className="gr-muted">{c.suite}</td><td className="gr-muted">{jobName(c.job_id)}</td>
              <td style={{ textAlign: 'right' }} className="mono">{c.duration_ms} ms</td>
            </tr>
            {open === c.id && <tr><td /><td colSpan={4}><pre className="mono" style={{ whiteSpace: 'pre-wrap', margin: 0, color: 'var(--danger)' }}>{c.message}</pre></td></tr>}
          </Fragment>
        ))}
      </tbody></table></div>
    </Card>
  )
}

function ArtifactsTab({ artifacts, jobs }: { artifacts: Artifact[]; jobs: Job[] }) {
  if (!artifacts.length) return <Card><Empty title="No artifacts" art={false}>Add <span className="gr-code">artifacts: [dist/**]</span> to a job to keep build outputs.</Empty></Card>
  const jobName = (id: number) => jobs.find((j) => j.id === id)?.name || ''
  const total = artifacts.reduce((n, a) => n + a.size, 0)
  return (
    <Card title={`${artifacts.length} artifact${artifacts.length === 1 ? '' : 's'}`} action={<span className="gr-caption">{bytes(total)} total</span>}>
      <div className="gr-tablewrap"><table className="gr-table"><thead><tr><th>File</th><th>Job</th><th>Size</th><th /></tr></thead><tbody>
        {artifacts.map((a) => (
          <tr key={a.id}>
            <td className="is-strong mono"><Icon name="file" sm style={{ verticalAlign: '-3px', marginRight: 6 }} />{a.path}</td>
            <td className="gr-muted">{jobName(a.job_id)}</td>
            <td className="gr-muted">{bytes(a.size)}</td>
            <td style={{ textAlign: 'right' }}><a className="gr-btn gr-btn--soft gr-btn--sm gr-btn--pill" href={`/api/artifacts/${a.id}`}><Icon name="download" sm /> Download</a></td>
          </tr>
        ))}
      </tbody></table></div>
      <p className="gr-caption" style={{ marginTop: 12 }}>Artifacts are kept until the run or the artifact is pruned by the storage policy. <Link className="g-link" to="/docs/storage">Storage &amp; cleanup</Link></p>
    </Card>
  )
}
