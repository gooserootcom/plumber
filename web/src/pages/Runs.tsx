import { useCallback, useEffect, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { api, type Run } from '../api'
import { PageHead, useLive } from '../App'
import { Button, Card, Empty, Icon, Loading, StatusIcon, ago, duration, shortSha, useTick } from '../ui'

const triggerIcon: Record<string, string> = {
  manual: 'user', api: 'code', push: 'upload', tag: 'star', pull_request: 'share', cron: 'calendar', poll: 'refresh',
  upstream: 'workflow', webhook: 'link', rerun: 'refresh',
}

export function RunRow({ run, showPipeline }: { run: Run; showPipeline?: boolean }) {
  useTick(1000, run.status === 'running')
  return (
    <Link to={`/runs/${run.id}`} className="g-runrow">
      <StatusIcon status={run.status} size={26} />
      <div className="g-runrow__main">
        <span className="g-runrow__title">
          <span className="g-ellipsis">{showPipeline ? <>{run.pipeline_name} <span className="gr-muted">#{run.number}</span></> : <>#{run.number} <span className="gr-muted" style={{ fontWeight: 400 }}>{(run.commit_message || '').split('\n')[0] || run.trigger}</span></>}</span>
        </span>
        <span className="g-runrow__meta">
          {(run.branch || run.tag) && <span><Icon name={run.tag ? 'star' : 'workflow'} />{run.tag || run.branch}</span>}
          {run.commit_sha && <span className="mono">{shortSha(run.commit_sha)}</span>}
          <span><Icon name={triggerIcon[run.trigger] || 'zap'} />{run.trigger}{run.actor && ` · ${run.actor}`}</span>
          {run.error && run.status === 'failed' && <span style={{ color: 'var(--danger)' }} className="g-ellipsis">{run.error}</span>}
        </span>
      </div>
      <div className="g-runrow__side">
        <span>{run.started_at ? duration(run.started_at, run.finished_at) : '—'}</span>
        <span>{ago(run.created_at)}</span>
      </div>
    </Link>
  )
}

const filters = [
  { id: '', label: 'All' },
  { id: 'running,queued,waiting', label: 'Active' },
  { id: 'success', label: 'Succeeded' },
  { id: 'failed', label: 'Failed' },
  { id: 'cancelled', label: 'Cancelled' },
]

export default function Runs() {
  const [sp, setSp] = useSearchParams()
  const status = sp.get('status') || ''
  const [runs, setRuns] = useState<Run[] | null>(null)
  const [more, setMore] = useState(true)
  const load = useCallback(() => {
    api.get<Run[]>(`/runs?limit=40${status ? `&status=${status}` : ''}`).then((r) => { setRuns(r); setMore(r.length === 40) }).catch(() => setRuns([]))
  }, [status])
  useEffect(() => { setRuns(null); load() }, [load])
  useLive(load, (e) => e.type === 'run', [load])

  const loadMore = async () => {
    if (!runs?.length) return
    const next = await api.get<Run[]>(`/runs?limit=40&before=${runs[runs.length - 1].id}${status ? `&status=${status}` : ''}`)
    setRuns([...runs, ...next])
    setMore(next.length === 40)
  }

  return (
    <>
      <PageHead overline="History" title="Runs" subtitle="Every pipeline run across the server, newest first. Updates live." />
      <div className="g-pill-filter">
        {filters.map((f) => <button key={f.id} className={status === f.id ? 'is-on' : ''} onClick={() => setSp(f.id ? { status: f.id } : {})}>{f.label}</button>)}
      </div>
      <Card>
        {!runs ? <Loading /> : runs.length === 0 ? <Empty title="No runs here" art={false}>Runs appear when pipelines are triggered manually, by webhooks, schedules or upstream pipelines.</Empty> : (
          <>
            <div>{runs.map((r) => <RunRow key={r.id} run={r} showPipeline />)}</div>
            {more && <div style={{ textAlign: 'center', marginTop: 12 }}><Button variant="soft" pill onClick={loadMore}>Load more</Button></div>}
          </>
        )}
      </Card>
    </>
  )
}
