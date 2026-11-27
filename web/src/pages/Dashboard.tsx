import { useCallback, useEffect, useState } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import { api, type DayCount, type Job, type Run, type Stats } from '../api'
import { PageHead, useAuth, useCan, useLive } from '../App'
import { Badge, Button, Card, Empty, Icon, Loading, Progress, Ring, StatusIcon, ago, fmtSeconds, useTick } from '../ui'
import { RunRow } from './Runs'

interface Dash {
  day: Stats; week: Stats; per_day: DayCount[]; active: Run[]; recent: Run[]
  agents: { total: number; online: number; capacity: number; busy: number }
  queue: number; approvals: (Job & { run: Run })[]; failing: Run[]; pipelines: number
}

export default function Dashboard() {
  const [d, setD] = useState<Dash | null>(null)
  const { user } = useAuth()
  const canEdit = useCan('maintainer')
  const nav = useNavigate()
  const [sp] = useSearchParams()
  const load = useCallback(() => api.get<Dash>('/dashboard').then(setD).catch(() => {}), [])
  useEffect(() => { load() }, [load])
  useLive(load, (e) => e.type === 'run' || e.type === 'job')
  useTick(5000)
  useEffect(() => {
    if (sp.get('focus') === 'approvals') document.getElementById('approvals')?.scrollIntoView({ behavior: 'smooth' })
  }, [sp, d])

  if (!d) return <Loading />
  const hour = new Date().getHours()
  const greet = hour < 12 ? 'Good morning' : hour < 18 ? 'Good afternoon' : 'Good evening'
  const busyPct = d.agents.capacity ? (d.agents.busy / d.agents.capacity) * 100 : 0

  if (d.pipelines === 0) {
    return (
      <>
        <PageHead overline="Dashboard" title={<>{greet}, {user?.display_name || user?.username}!</>} />
        <Card>
          <Empty title="Create your first pipeline" action={canEdit && <Button variant="primary" pill icon="plus" onClick={() => nav('/pipelines/new')}>New pipeline</Button>}>
            A pipeline is a <span className="gr-code">goose.yml</span> file: a list of jobs and steps. Start from a template, write one inline, or import an existing Jenkinsfile.
          </Empty>
        </Card>
      </>
    )
  }

  return (
    <>
      <PageHead overline="Dashboard" title={<>{greet}, {user?.display_name || user?.username}!</>}
        subtitle={<>What's <span className="gr-grad-text" style={{ fontWeight: 700 }}>shipping</span> today: {d.active.length} active run{d.active.length === 1 ? '' : 's'}, {d.queue} job{d.queue === 1 ? '' : 's'} queued.</>} />

      <div className="g-statgrid">
        <Card className="g-statcard">
          <Ring value={d.day.total ? d.day.success_rate * 100 : 0} success={d.day.success_rate >= 0.8} />
          <div className="gr-stat"><span className="gr-caption">Success rate · 24h</span><span className="gr-stat__value">{d.day.total ? `${Math.round(d.day.success_rate * 100)}%` : '—'}</span></div>
        </Card>
        <Card className="g-statcard">
          <span className="gr-well gr-well--brand"><Icon name="zap" /></span>
          <div className="gr-stat"><span className="gr-caption">Runs · 7 days</span><span className="gr-stat__value">{d.week.total}</span>
            <span className="gr-caption">{d.week.failed} failed</span></div>
        </Card>
        <Card className="g-statcard">
          <span className="gr-well"><Icon name="clock" /></span>
          <div className="gr-stat"><span className="gr-caption">Avg duration · 7 days</span><span className="gr-stat__value">{fmtSeconds(d.week.avg_seconds)}</span></div>
        </Card>
        <Card className="g-statcard">
          <span className="gr-well"><Icon name="monitor" /></span>
          <div className="gr-stat" style={{ flex: 1 }}>
            <span className="gr-caption">Agents · {d.agents.online}/{d.agents.total} online</span>
            <span className="gr-stat__value">{d.agents.busy}/{d.agents.capacity} <small className="gr-caption">slots busy</small></span>
            <Progress value={busyPct} tone={busyPct > 0 ? 'live' : undefined} />
          </div>
        </Card>
      </div>

      <div className="g-dash">
        <div className="gr-stack" style={{ gap: 20 }}>
          <Card title="Activity · last 14 days" action={<div className="g-legend"><span><i style={{ background: 'var(--success)' }} />Success</span><span><i style={{ background: 'var(--danger)' }} />Failed</span><span><i style={{ background: 'var(--line-strong)' }} />Other</span></div>}>
            <RunsChart days={d.per_day} />
          </Card>
          <Card title="Running now" action={<Link className="gr-card__action" to="/runs?status=running,queued,waiting"><Icon name="list" sm /> All active</Link>}>
            {d.active.length === 0 ? <p className="gr-muted">Nothing is running. All quiet on the pipeline front.</p> :
              <div>{d.active.slice(0, 8).map((r) => <RunRow key={r.id} run={r} showPipeline />)}</div>}
          </Card>
          <Card title="Recent runs" action={<Link className="gr-card__action" to="/runs"><Icon name="arrow-right" sm /> History</Link>}>
            {d.recent.length === 0 ? <p className="gr-muted">No runs yet.</p> : <div>{d.recent.map((r) => <RunRow key={r.id} run={r} showPipeline />)}</div>}
          </Card>
        </div>
        <div className="gr-stack" style={{ gap: 20 }}>
          <div id="approvals">
            <Card title="Awaiting approval" action={d.approvals.length > 0 && <Badge tone="red">{d.approvals.length}</Badge>}>
              {d.approvals.length === 0 ? <p className="gr-muted">No gates are waiting.</p> : (
                <div className="gr-stack" style={{ gap: 10 }}>
                  {d.approvals.map((a) => (
                    <Link key={a.id} to={`/runs/${a.run_id}?job=${a.id}`} className="gr-notif" style={{ textDecoration: 'none' }}>
                      <div className="gr-notif__body">
                        <div className="gr-notif__title"><StatusIcon status="waiting" size={20} /> {a.run.pipeline_name} #{a.run.number}</div>
                        <div className="gr-caption">{a.name}: {a.approval_message}</div>
                        <div className="gr-notif__meta"><span><Icon name="clock" sm /> {ago(a.created_at)}</span>{a.approvers?.length > 0 && <span><Icon name="users" sm /> {a.approvers.join(', ')}</span>}</div>
                      </div>
                    </Link>
                  ))}
                </div>
              )}
            </Card>
          </div>
          <Card title="Failing pipelines">
            {d.failing.length === 0 ? (
              <div className="gr-row"><span className="gr-well" style={{ background: 'var(--success-tint)', color: 'var(--success)' }}><Icon name="check" /></span><span className="gr-muted">Every pipeline's latest run is green.</span></div>
            ) : (
              <div className="gr-stack" style={{ gap: 6 }}>
                {d.failing.map((r) => (
                  <Link key={r.id} to={`/runs/${r.id}`} className="g-runrow" style={{ padding: '10px 8px' }}>
                    <StatusIcon status="failed" />
                    <div className="g-runrow__main"><span className="g-runrow__title">{r.pipeline_name}</span><span className="gr-caption g-ellipsis">{r.error || 'failed'}</span></div>
                    <span className="gr-caption">{ago(r.finished_at)}</span>
                  </Link>
                ))}
              </div>
            )}
          </Card>
          <div className="gr-card gr-card--brand gr-promo" style={{ justifyContent: 'center' }}>
            <span className="gr-promo__art" dangerouslySetInnerHTML={{ __html: window.Gooseroot.logo('symbol-white') }} />
            <div className="gr-promo__title">Bring your Jenkins plugins</div>
            <p>Run any of 1,900+ Jenkins plugins as a step, or import an existing Jenkinsfile in one click.</p>
            <Button pill onClick={() => nav('/plugins/jenkins')}>Open Jenkins bridge</Button>
          </div>
        </div>
      </div>
    </>
  )
}

function RunsChart({ days }: { days: DayCount[] }) {
  const W = 700, H = 180, pad = 24
  const max = Math.max(1, ...days.map((d) => d.success + d.failed + d.other))
  const bw = (W - pad) / days.length
  const scale = (v: number) => (v / max) * (H - 34)
  return (
    <svg className="g-chart" viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" role="img" aria-label="Runs per day">
      {[0.25, 0.5, 0.75, 1].map((f) => <line key={f} className="grid" x1={pad} x2={W} y1={H - 20 - f * (H - 34)} y2={H - 20 - f * (H - 34)} />)}
      <text x={0} y={14 + 0}>{max}</text>
      {days.map((d, i) => {
        const x = pad + i * bw + bw * 0.18, w = bw * 0.64
        let y = H - 20
        const parts: [number, string][] = [[d.success, 'bar-s'], [d.failed, 'bar-f'], [d.other, 'bar-o']]
        return (
          <g key={d.day}>
            <title>{`${d.day}: ${d.success} success, ${d.failed} failed, ${d.other} other`}</title>
            {parts.map(([v, cls]) => {
              if (!v) return null
              const h = scale(v)
              y -= h
              return <rect key={cls} className={cls} x={x} y={y} width={w} height={Math.max(h, 1)} rx={3} />
            })}
            {(i % 2 === 0 || days.length < 10) && <text x={x + w / 2} y={H - 4} textAnchor="middle">{d.day.slice(5)}</text>}
          </g>
        )
      })}
    </svg>
  )
}
