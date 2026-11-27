import { useCallback, useEffect, useMemo, useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { api, type PipelineView } from '../api'
import { PageHead, useCan, useLive } from '../App'
import { RunDialog } from '../components/RunDialog'
import { Badge, Button, Card, Empty, Icon, IconButton, Loading, Search, Seg, StatusBadge, ago, cx, duration } from '../ui'

export default function Pipelines() {
  const [list, setList] = useState<PipelineView[] | null>(null)
  const [q, setQ] = useState('')
  const [filter, setFilter] = useState<'all' | 'starred' | 'failing'>('all')
  const [runFor, setRunFor] = useState<PipelineView | null>(null)
  const canRun = useCan('developer')
  const canEdit = useCan('maintainer')
  const nav = useNavigate()
  const load = useCallback(() => api.get<PipelineView[]>('/pipelines').then(setList).catch(() => setList([])), [])
  useEffect(() => { load() }, [load])
  useLive(load, (e) => e.type === 'run')

  const star = async (p: PipelineView) => {
    setList((l) => l && l.map((x) => (x.id === p.id ? { ...x, favorite: !x.favorite } : x)))
    await api.post(`/pipelines/${p.id}/favorite`, { on: !p.favorite })
  }

  const groups = useMemo(() => {
    const qq = q.toLowerCase()
    const items = (list || []).filter((p) =>
      (!qq || p.name.toLowerCase().includes(qq) || p.folder.toLowerCase().includes(qq) || p.description.toLowerCase().includes(qq) || p.repo_url.toLowerCase().includes(qq)) &&
      (filter === 'all' || (filter === 'starred' && p.favorite) || (filter === 'failing' && p.last_run?.status === 'failed')))
    const m = new Map<string, PipelineView[]>()
    const starred = items.filter((p) => p.favorite)
    if (filter === 'all' && starred.length && !qq) m.set('★ Starred', starred)
    items.forEach((p) => { const k = p.folder || ''; if (!m.has(k)) m.set(k, []); m.get(k)!.push(p) })
    return [...m.entries()]
  }, [list, q, filter])

  return (
    <>
      <PageHead overline="Pipelines" title="Pipelines" subtitle="Each pipeline is one goose.yml: inline or stored in its repository."
        actions={canEdit && <Button variant="primary" pill icon="plus" onClick={() => nav('/pipelines/new')}>New pipeline</Button>} />
      <div className="gr-row" style={{ justifyContent: 'space-between' }}>
        <Search value={q} onChange={setQ} placeholder="Filter by name, folder or repository" />
        <Seg value={filter} onChange={setFilter} options={[{ value: 'all', label: 'All' }, { value: 'starred', label: 'Starred', icon: 'star' }, { value: 'failing', label: 'Failing', icon: 'alert' }]} />
      </div>
      {!list ? <Loading /> : list.length === 0 ? (
        <Card><Empty title="No pipelines yet" action={canEdit && <Button variant="primary" pill icon="plus" onClick={() => nav('/pipelines/new')}>Create pipeline</Button>}>
          Start from a template, paste goose.yml, or convert a Jenkinsfile.
        </Empty></Card>
      ) : groups.length === 0 ? <Card><Empty title="Nothing matches" art={false}>Try a different filter.</Empty></Card> : groups.map(([folder, items]) => (
        <div key={folder} className="gr-stack" style={{ gap: 14 }}>
          {folder && <div className="g-folder"><Icon name="folder" sm /> {folder}</div>}
          <div className="g-plgrid">
            {items.map((p) => (
              <Link key={folder + p.id} to={`/pipelines/${p.id}`} className="gr-card g-plcard">
                <div className="g-plcard__head">
                  <span className={cx('gr-well', p.last_run?.status === 'success' && 'gr-well--brand')}><Icon name={p.config_source === 'repo' ? 'code' : 'workflow'} /></span>
                  <div style={{ flex: 1, minWidth: 0 }}>
                    <div className="g-plcard__name">{p.name}</div>
                    <div className="gr-caption g-ellipsis">{p.description || p.repo_url || 'Inline configuration'}</div>
                  </div>
                  <span onClick={(e) => { e.preventDefault(); star(p) }}>
                    <IconButton icon="star" label={p.favorite ? 'Unstar' : 'Star'} size="sm" className={cx('g-star', p.favorite && 'is-on')} />
                  </span>
                </div>
                <div className="gr-row" style={{ gap: 8 }}>
                  {p.paused && <Badge tone="outline">Paused</Badge>}
                  {p.triggers.filter((t) => t !== 'manual').map((t) => <Badge key={t} tone="neutral">{t.replace('_', ' ')}</Badge>)}
                  {p.health >= 0 && <Badge tone={p.health >= 0.8 ? 'success' : 'red'} title="30-day success rate">{Math.round(p.health * 100)}% healthy</Badge>}
                </div>
                <div className="g-plcard__foot">
                  {p.last_run ? (
                    <div className="gr-row" style={{ gap: 10, minWidth: 0 }}>
                      <StatusBadge status={p.last_run.status} />
                      <span className="gr-caption g-ellipsis">#{p.last_run.number} · {ago(p.last_run.created_at)}{p.last_run.started_at ? ` · ${duration(p.last_run.started_at, p.last_run.finished_at)}` : ''}</span>
                    </div>
                  ) : <span className="gr-caption">Never run</span>}
                  {canRun && !p.paused && (
                    <span onClick={(e) => { e.preventDefault(); setRunFor(p) }}>
                      <Button variant="soft" size="sm" pill icon="zap">Run</Button>
                    </span>
                  )}
                </div>
              </Link>
            ))}
          </div>
        </div>
      ))}
      {runFor && <RunDialog pipeline={runFor} open={!!runFor} onClose={() => setRunFor(null)} />}
    </>
  )
}
