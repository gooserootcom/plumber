// Visual (no-code) pipeline designer. It edits goose.yml through a structured
// model: YAML → /designer/parse → canvas + inspector → /designer/render → YAML.
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { api, type CustomPlugin, type PluginInfo } from '../api'
import { Alert, Badge, Button, Icon, Modal, Search, cx, useToast } from '../ui'
import { uiScale } from '../appearance'
import { JobPanel, PipelinePanel, StepPanel } from './Inspector'
import {
  canNeed, jenkinsSteps, levels, normalize, recipes, removeJob, renameJob, stepIcon, stepLabel, uniqueId,
  type DJob, type DSpec, type DStep, type Design,
} from './model'

type Sel = { kind: 'pipeline' } | { kind: 'job'; id: string } | { kind: 'step'; id: string; index: number }

interface Props {
  config: string
  onChange: (yaml: string) => void
  readOnly?: boolean
  problems?: string[]
  onEditYaml?: () => void
}

let pluginCache: Promise<PluginInfo[]> | null = null
function usePlugins() {
  const [list, setList] = useState<PluginInfo[]>([])
  useEffect(() => {
    pluginCache ||= api.get<{ builtin: PluginInfo[]; custom: CustomPlugin[] }>('/plugins')
      .then((r) => [...r.builtin, ...r.custom.filter((c) => c.enabled && c.info).map((c) => c.info!)])
      .catch(() => { pluginCache = null; return [] })
    pluginCache.then(setList)
  }, [])
  return list
}

export function Designer({ config, onChange, readOnly, problems = [], onEditYaml }: Props) {
  const [d, setD] = useState<Design | null>(null)
  const [err, setErr] = useState('')
  const [sel, setSel] = useState<Sel>({ kind: 'pipeline' })
  const [addJob, setAddJob] = useState<{ after?: string } | null>(null)
  const [addStep, setAddStep] = useState<string | null>(null)
  const [connect, setConnect] = useState<string | null>(null)
  const plugins = usePlugins()
  const toast = useToast()

  // The last YAML this designer produced (or loaded); anything else is an outside edit to re-read.
  const emitted = useRef<string | null>(null)
  const pending = useRef<{ design: Design; timer: number } | null>(null)
  const seq = useRef(0)
  const onChangeRef = useRef(onChange)
  onChangeRef.current = onChange

  useEffect(() => {
    if (config === emitted.current) return
    let live = true
    api.post<{ spec?: DSpec; order?: string[]; error?: string }>('/designer/parse', { config }).then((r) => {
      if (!live) return
      if (r.error) { setErr(r.error); setD(null); return }
      const next = normalize(r.spec, r.order)
      setErr('')
      setD(next)
      emitted.current = config
      setSel((s) => (s.kind !== 'pipeline' && !(s.id in next.spec.jobs) ? { kind: 'pipeline' } : s))
    }).catch((e) => live && setErr((e as Error).message))
    return () => { live = false }
  }, [config])

  const render = useCallback((design: Design) => {
    const n = ++seq.current
    api.post<{ yaml: string }>('/designer/render', design).then((r) => {
      if (n !== seq.current) return
      emitted.current = r.yaml
      onChangeRef.current(r.yaml)
    }).catch((e) => toast((e as Error).message, 'err'))
  }, [toast])

  // Flush a pending render when leaving the designer, so no edit is lost.
  useEffect(() => () => {
    if (pending.current) { clearTimeout(pending.current.timer); render(pending.current.design) }
  }, [render])

  const update = (next: Design) => {
    if (readOnly) return
    setD(next)
    if (pending.current) clearTimeout(pending.current.timer)
    pending.current = { design: next, timer: window.setTimeout(() => { pending.current = null; render(next) }, 220) }
  }

  const setSpec = (spec: DSpec) => d && update({ ...d, spec })
  const setJob = (id: string, j: DJob) => d && update({ ...d, spec: { ...d.spec, jobs: { ...d.spec.jobs, [id]: j } } })

  const jobProblems = useMemo(() => {
    const m: Record<string, string[]> = {}
    problems.forEach((p) => {
      const id = /job (?:id )?"([^"]+)"/.exec(p)?.[1]
      if (id) (m[id] ||= []).push(p)
    })
    return m
  }, [problems])

  if (err) {
    return (
      <Alert tone="danger" title="The visual designer can't read this YAML yet">
        <div className="mono" style={{ margin: '6px 0 10px' }}>{err}</div>
        {onEditYaml && <Button size="sm" pill icon="code" onClick={onEditYaml}>Fix it in the YAML editor</Button>}
      </Alert>
    )
  }
  if (!d) return <div className="gr-caption" style={{ padding: 20 }}>Loading designer…</div>

  const createJob = (recipeId: string, after?: string) => {
    const r = recipes.find((x) => x.id === recipeId)!
    const id = uniqueId(d.spec.jobs, r.id === 'empty' ? 'job' : r.id)
    const job = r.job()
    if (after) job.needs = [after]
    else if (r.id === 'deploy' || r.id === 'slack') {
      // Deploy / notify blocks go after everything that currently ends the pipeline.
      const leaves = d.order.filter((o) => !d.order.some((x) => d.spec.jobs[x].needs?.includes(o)))
      if (leaves.length) job.needs = leaves
    }
    update({ spec: { ...d.spec, jobs: { ...d.spec.jobs, [id]: job } }, order: [...d.order, id] })
    setSel({ kind: 'job', id })
    setAddJob(null)
  }

  const appendStep = (jobId: string, step: DStep) => {
    const j = d.spec.jobs[jobId]
    setJob(jobId, { ...j, steps: [...j.steps, step] })
    setSel({ kind: 'step', id: jobId, index: j.steps.length })
    setAddStep(null)
  }

  const link = (from: string, to: string) => {
    const j = d.spec.jobs[to]
    if (!canNeed(d.spec.jobs, to, from) || j.needs?.includes(from)) { toast(`That would create a loop`, 'err'); return }
    setJob(to, { ...j, needs: [...(j.needs || []), from] })
  }

  const unlink = (from: string, to: string) => {
    const j = d.spec.jobs[to]
    const n = (j.needs || []).filter((x) => x !== from)
    setJob(to, { ...j, needs: n.length ? n : undefined })
  }

  const inspector = () => {
    if (sel.kind === 'pipeline') return <PipelinePanel spec={d.spec} onChange={setSpec} />
    const j = d.spec.jobs[sel.id]
    if (!j) return null
    if (sel.kind === 'step' && j.steps[sel.index]) {
      return (
        <StepPanel key={`${sel.id}/${sel.index}`} step={j.steps[sel.index]} plugins={plugins} index={sel.index} count={j.steps.length}
          onChange={(s) => setJob(sel.id, { ...j, steps: j.steps.map((x, i) => (i === sel.index ? s : x)) })}
          onDelete={() => { setJob(sel.id, { ...j, steps: j.steps.filter((_, i) => i !== sel.index) }); setSel({ kind: 'job', id: sel.id }) }}
          onBack={() => setSel({ kind: 'job', id: sel.id })}
          onMove={(to) => {
            const s = [...j.steps]; const [x] = s.splice(sel.index, 1); s.splice(to, 0, x)
            setJob(sel.id, { ...j, steps: s }); setSel({ kind: 'step', id: sel.id, index: to })
          }} />
      )
    }
    return (
      <JobPanel key={sel.id} d={d} id={sel.id} problems={jobProblems[sel.id] || []}
        onChange={(nj) => setJob(sel.id, nj)}
        onRename={(to) => { update(renameJob(d, sel.id, to)); setSel({ kind: 'job', id: to }) }}
        onDelete={() => { update(removeJob(d, sel.id)); setSel({ kind: 'pipeline' }) }}
        onDuplicate={() => {
          const id = uniqueId(d.spec.jobs, sel.id)
          const at = d.order.indexOf(sel.id) + 1
          update({ spec: { ...d.spec, jobs: { ...d.spec.jobs, [id]: structuredClone(j) } }, order: [...d.order.slice(0, at), id, ...d.order.slice(at)] })
          setSel({ kind: 'job', id })
        }}
        onSelectStep={(index) => setSel({ kind: 'step', id: sel.id, index })}
        onAddStep={() => setAddStep(sel.id)} />
    )
  }

  const selJob = sel.kind === 'pipeline' ? null : sel.id
  const title = sel.kind === 'pipeline' ? 'Pipeline settings' : sel.kind === 'job' ? (d.spec.jobs[sel.id]?.name || sel.id) : 'Step'

  return (
    <div className="g-dz">
      <div className="g-dz__canvaswrap">
        <div className="g-dz__toolbar">
          <button type="button" className={cx('g-dz-pill', sel.kind === 'pipeline' && 'is-on')} onClick={() => setSel({ kind: 'pipeline' })}>
            <Icon name="settings" sm /> {d.spec.name || 'Pipeline'}
          </button>
          <TriggerSummary spec={d.spec} onClick={() => setSel({ kind: 'pipeline' })} />
          <span className="gr-spacer" />
          {connect && <span className="gr-caption"><Icon name="link" sm style={{ verticalAlign: -3 }} /> Pick the job that runs after <b>{connect}</b> · <a className="g-link" href="#" onClick={(e) => { e.preventDefault(); setConnect(null) }}>cancel</a></span>}
          {!readOnly && !connect && <Button variant="primary" size="sm" pill icon="plus" onClick={() => setAddJob({})}>Add job</Button>}
        </div>
        <Canvas d={d} sel={sel} readOnly={readOnly} connect={connect} problems={jobProblems}
          onSelectJob={(id) => {
            if (connect) { if (connect !== id) link(connect, id); setConnect(null); return }
            setSel({ kind: 'job', id })
          }}
          onSelectStep={(id, index) => !connect && setSel({ kind: 'step', id, index })}
          onAddStep={(id) => setAddStep(id)}
          onAddAfter={(id) => setAddJob({ after: id })}
          onConnect={(id) => setConnect(id)}
          onUnlink={unlink}
          onBackground={() => { setConnect(null); setSel({ kind: 'pipeline' }) }}
          onAddJob={() => setAddJob({})} />
        {problems.length > 0 && (
          <div className="g-dz-problems" style={{ margin: '0 14px 14px' }}>
            {problems.map((p, i) => <div key={i}><Icon name="alert" sm /> {p}</div>)}
          </div>
        )}
      </div>
      <aside className="g-dz__inspector">
        <div className="g-dz__inspectorhead">
          <span className="gr-well gr-well--sm"><Icon name={sel.kind === 'pipeline' ? 'settings' : sel.kind === 'job' ? 'workflow' : 'code'} sm /></span>
          <div className="g-grow"><div className="gr-overline">{sel.kind === 'pipeline' ? 'Pipeline' : sel.kind === 'job' ? 'Job' : selJob}</div><b className="g-ellipsis" style={{ display: 'block' }}>{title}</b></div>
          {readOnly && <Badge tone="outline">Read only</Badge>}
        </div>
        <fieldset className="g-dz__fieldset" disabled={readOnly}>{inspector()}</fieldset>
      </aside>

      <RecipePicker open={!!addJob} after={addJob?.after} onClose={() => setAddJob(null)} onPick={(r) => createJob(r, addJob?.after)} />
      <StepPicker open={!!addStep} plugins={plugins} onClose={() => setAddStep(null)} onPick={(s) => addStep && appendStep(addStep, s)} />
    </div>
  )
}

function TriggerSummary({ spec, onClick }: { spec: DSpec; onClick: () => void }) {
  const on = spec.on
  const t: [string, string][] = []
  if (on.push) t.push(['upload', on.push.branches?.length ? `push ${on.push.branches.join(', ')}` : 'push'])
  if (on.pull_request) t.push(['share', 'pull requests'])
  if (on.tag) t.push(['star', on.tag.branches?.length ? `tags ${on.tag.branches.join(', ')}` : 'tags'])
  if (on.cron?.length) t.push(['calendar', `${on.cron.length} schedule${on.cron.length > 1 ? 's' : ''}`])
  if (on.poll) t.push(['refresh', `poll ${on.poll}`])
  if (on.pipeline?.length) t.push(['workflow', 'after ' + on.pipeline.map((p) => p.name).join(', ')])
  if (on.manual !== false) t.push(['user', 'manual'])
  return (
    <button type="button" className="g-dz-triggers" onClick={onClick} title="Edit triggers in pipeline settings">
      {t.map(([icon, label]) => <span key={label}><Icon name={icon} sm /> {label}</span>)}
      {(spec.params?.length || 0) > 0 && <span><Icon name="filter" sm /> {spec.params!.length} param{spec.params!.length > 1 ? 's' : ''}</span>}
    </button>
  )
}

// ---------------- canvas ----------------

interface CanvasProps {
  d: Design; sel: Sel; readOnly?: boolean; connect: string | null; problems: Record<string, string[]>
  onSelectJob: (id: string) => void; onSelectStep: (id: string, i: number) => void; onAddStep: (id: string) => void
  onAddAfter: (id: string) => void; onConnect: (id: string) => void; onUnlink: (from: string, to: string) => void
  onBackground: () => void; onAddJob: () => void
}

interface Edge { d: string; from: string; to: string; mx: number; my: number }

function Canvas({ d, sel, readOnly, connect, problems, onSelectJob, onSelectStep, onAddStep, onAddAfter, onConnect, onUnlink, onBackground, onAddJob }: CanvasProps) {
  const wrap = useRef<HTMLDivElement>(null)
  const [edges, setEdges] = useState<Edge[]>([])
  const [hover, setHover] = useState<number | null>(null)
  const [size, setSize] = useState({ w: 0, h: 0 })
  const lv = levels(d.spec.jobs)
  const cols: string[][] = []
  d.order.forEach((id) => { (cols[lv[id] || 0] ||= []).push(id) })
  const shape = JSON.stringify([d.order, d.order.map((id) => [d.spec.jobs[id].needs, d.spec.jobs[id].steps.length, d.spec.jobs[id].name])])

  useLayoutEffect(() => {
    const el = wrap.current
    if (!el) return
    const measure = () => {
      const base = el.getBoundingClientRect()
      const z = uiScale() // rects are in zoomed px; SVG coordinates and scroll offsets are not
      const box = (id: string) => {
        const n = el.querySelector<HTMLElement>(`[data-job="${CSS.escape(id)}"]`)
        if (!n) return null
        const r = n.getBoundingClientRect()
        return { l: (r.left - base.left) / z + el.scrollLeft, r: (r.right - base.left) / z + el.scrollLeft, y: (r.top - base.top) / z + el.scrollTop + 28 }
      }
      const out: Edge[] = []
      d.order.forEach((to) => (d.spec.jobs[to].needs || []).forEach((from) => {
        const a = box(from), b = box(to)
        if (!a || !b) return
        const x1 = a.r, x2 = b.l, mid = (x1 + x2) / 2
        out.push({ d: `M${x1},${a.y} C${mid},${a.y} ${mid},${b.y} ${x2},${b.y}`, from, to, mx: mid, my: (a.y + b.y) / 2 })
      }))
      setEdges(out)
      setSize({ w: el.scrollWidth, h: el.scrollHeight })
    }
    measure()
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    el.querySelectorAll('[data-job]').forEach((n) => ro.observe(n))
    return () => ro.disconnect()
  }, [shape]) // eslint-disable-line react-hooks/exhaustive-deps

  if (!d.order.length) {
    return (
      <div className="g-dz__canvas g-dz__canvas--empty">
        <div className="gr-empty">
          <span className="gr-well"><Icon name="workflow" /></span>
          <h3 className="gr-h3">Start your pipeline</h3>
          <p className="gr-muted" style={{ maxWidth: 380 }}>Add a job from a ready-made block, then chain jobs together. Everything you build here is saved as goose.yml.</p>
          {!readOnly && <Button variant="primary" pill icon="plus" onClick={onAddJob}>Add first job</Button>}
        </div>
      </div>
    )
  }

  return (
    <div className={cx('g-dz__canvas', connect && 'is-connecting')} ref={wrap} onClick={(e) => e.target === e.currentTarget && onBackground()}>
      <svg className="g-dz__lines" width={size.w || "100%"} height={size.h || "100%"}>
        {edges.map((e, i) => (
          <g key={i} onMouseEnter={() => setHover(i)} onMouseLeave={() => setHover(null)} className={cx(hover === i && 'is-hover')}>
            <path d={e.d} className="g-dz__edge" />
            {!readOnly && <path d={e.d} className="g-dz__edgehit" onClick={() => onUnlink(e.from, e.to)}><title>Click to remove: {e.to} runs after {e.from}</title></path>}
            {!readOnly && hover === i && <g transform={`translate(${e.mx},${e.my})`} className="g-dz__edgex" onClick={() => onUnlink(e.from, e.to)}><circle r="9" /><path d="M-3,-3 L3,3 M3,-3 L-3,3" /></g>}
          </g>
        ))}
      </svg>
      <div className="g-dz__cols" onClick={(e) => e.target === e.currentTarget && onBackground()}>
        {cols.map((col, ci) => (
          <div className="g-dz__col" key={ci} onClick={(e) => e.target === e.currentTarget && onBackground()}>
            <div className="g-dz__colhead">{ci === 0 ? 'Start' : `Stage ${ci + 1}`}</div>
            {(col || []).map((id) => {
              const j = d.spec.jobs[id]
              const active = sel.kind !== 'pipeline' && sel.id === id
              const target = connect && connect !== id
              const valid = target && canNeed(d.spec.jobs, id, connect!) && !j.needs?.includes(connect!)
              return (
                <div key={id} data-job={id} className={cx('g-dz-job', active && 'is-active', problems[id] && 'has-problem', target && (valid ? 'is-target' : 'is-blocked'), connect === id && 'is-source')}
                  onClick={(e) => { e.stopPropagation(); if (!target || valid) onSelectJob(id) }}>
                  <div className="g-dz-job__head">
                    <span className="gr-well gr-well--sm"><Icon name={j.approval ? 'lock' : problems[id] ? 'alert' : 'workflow'} sm /></span>
                    <div className="g-grow" style={{ minWidth: 0 }}>
                      <b className="g-ellipsis">{j.name || id}</b>
                      <small className="g-ellipsis">{j.name ? id + ' · ' : ''}{j.image || 'shell'}</small>
                    </div>
                  </div>
                  <JobBadges j={j} />
                  <ol className="g-dz-job__steps">
                    {j.steps.map((s, i) => (
                      <li key={i}>
                        <button type="button" className={cx(sel.kind === 'step' && sel.id === id && sel.index === i && 'is-active')}
                          onClick={(e) => { e.stopPropagation(); if (!connect) onSelectStep(id, i); else onSelectJob(id) }}>
                          <Icon name={stepIcon(s)} sm /><span className="g-ellipsis">{stepLabel(s)}</span>
                        </button>
                      </li>
                    ))}
                  </ol>
                  {!readOnly && !connect && (
                    <div className="g-dz-job__foot">
                      <button type="button" onClick={(e) => { e.stopPropagation(); onAddStep(id) }}><Icon name="plus" sm /> Step</button>
                      <span className="gr-spacer" />
                      <button type="button" title="Draw a dependency to an existing job" onClick={(e) => { e.stopPropagation(); onConnect(id) }}><Icon name="link" sm /></button>
                      <button type="button" title="Add a job that runs after this one" onClick={(e) => { e.stopPropagation(); onAddAfter(id) }}><Icon name="arrow-right" sm /></button>
                    </div>
                  )}
                </div>
              )
            })}
          </div>
        ))}
        {!readOnly && !connect && (
          <div className="g-dz__col">
            <div className="g-dz__colhead">&nbsp;</div>
            <button type="button" className="g-dz-ghost" onClick={(e) => { e.stopPropagation(); onAddJob() }}><Icon name="plus" /> Add job</button>
          </div>
        )}
      </div>
    </div>
  )
}

function JobBadges({ j }: { j: DJob }) {
  const b: string[] = []
  if (j.if) b.push(j.if === 'always()' ? 'always' : j.if === 'failure()' ? 'on failure' : j.if === "branch == 'main'" ? 'main only' : 'conditional')
  const m = Object.values(j.matrix || {}).reduce((n, v) => n * Math.max(1, v.length), 1)
  if (m > 1) b.push(`×${m} matrix`)
  if (j.approval) b.push('approval')
  if (j.services?.length) b.push(`${j.services.length} service${j.services.length > 1 ? 's' : ''}`)
  if (j.artifacts?.length) b.push('artifacts')
  if (j.cache) b.push('cache')
  if (!b.length) return null
  return <div className="g-dz-job__badges">{b.map((x) => <span key={x}>{x}</span>)}</div>
}

// ---------------- palettes ----------------

function RecipePicker({ open, after, onClose, onPick }: { open: boolean; after?: string; onClose: () => void; onPick: (id: string) => void }) {
  return (
    <Modal open={open} onClose={onClose} wide={720} icon="plus" title={after ? `Add a job after ${after}` : 'Add a job'} subtitle="Pick a building block. You can change every detail afterwards.">
      <div className="g-cardgrid" style={{ gridTemplateColumns: 'repeat(auto-fill, minmax(200px, 1fr))' }}>
        {recipes.map((r) => (
          <button key={r.id} type="button" className="g-template" onClick={() => onPick(r.id)}>
            <span className="gr-well gr-well--sm"><Icon name={r.icon} sm /></span>
            <span><b>{r.name}</b><span className="gr-caption">{r.description}</span></span>
          </button>
        ))}
      </div>
    </Modal>
  )
}

function StepPicker({ open, plugins, onClose, onPick }: { open: boolean; plugins: PluginInfo[]; onClose: () => void; onPick: (s: DStep) => void }) {
  const [q, setQ] = useState('')
  useEffect(() => { if (open) setQ('') }, [open])
  const defaults = (p: PluginInfo) => {
    const w: Record<string, unknown> = {}
    p.inputs.filter((i) => i.required).forEach((i) => { w[i.name] = i.default || '' })
    return Object.keys(w).length ? w : undefined
  }
  const items: { key: string; group: string; icon: string; label: string; desc: string; step: DStep }[] = [
    { key: 'shell', group: 'Basics', icon: 'code', label: 'Shell command', desc: 'Run any command or script', step: { run: '' } },
    { key: 'parallel', group: 'Basics', icon: 'layers', label: 'Parallel group', desc: 'Run several commands at the same time in this job', step: { name: 'Checks', parallel: [{ run: 'npm run lint' }, { run: 'npm test' }] } },
    ...plugins.map((p) => ({ key: p.name, group: p.category || (p.kind === 'manifest' ? 'Custom' : 'Plugins'), icon: stepIcon({ uses: p.name }), label: p.name, desc: p.description, step: { uses: p.name, with: defaults(p) } })),
    ...jenkinsSteps.map((j) => ({ key: j.uses, group: 'Jenkins bridge', icon: 'link', label: j.label, desc: j.uses === 'jenkins' ? 'Any Pipeline snippet, e.g. recordIssues' : 'One plugin step; with: becomes named arguments', step: { uses: j.uses, with: { ...j.with } } })),
  ]
  const ql = q.toLowerCase()
  const shown = items.filter((i) => !ql || (i.label + ' ' + i.desc + ' ' + i.group).toLowerCase().includes(ql))
  const groups = [...new Set(shown.map((i) => i.group))]
  return (
    <Modal open={open} onClose={onClose} wide={720} icon="layers" title="Add a step" subtitle="Shell commands, built-in plugins, your custom plugins and Jenkins plugins.">
      <div className="gr-stack" style={{ gap: 16 }}>
        <Search value={q} onChange={setQ} placeholder="Search steps" autoFocus />
        {groups.map((g) => (
          <div key={g}>
            <div className="gr-overline" style={{ marginBottom: 8 }}>{g}</div>
            <div className="g-cardgrid" style={{ gridTemplateColumns: 'repeat(auto-fill, minmax(200px, 1fr))' }}>
              {shown.filter((i) => i.group === g).map((i) => (
                <button key={i.key} type="button" className="g-template" onClick={() => onPick(structuredClone(i.step))}>
                  <span className="gr-well gr-well--sm"><Icon name={i.icon} sm /></span>
                  <span><b className="g-ellipsis">{i.label}</b><span className="gr-caption">{i.desc}</span></span>
                </button>
              ))}
            </div>
          </div>
        ))}
        {!shown.length && <p className="gr-muted">No steps match “{q}”.</p>}
      </div>
    </Modal>
  )
}
