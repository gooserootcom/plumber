// Inspector panels: forms for the pipeline, the selected job and the selected step.
import { useState } from 'react'
import type { PluginInfo } from '../api'
import { Badge, Button, Field, Icon, IconButton, Input, Select, Switch, Tabs, cx } from '../ui'
import { ChoiceOrCustom, Code, KVEditor, ListInput, NumberInput, Section, TextInput } from './fields'
import {
  canNeed, conditionPresets, cronExpr, cronPresets, imageSuggestions, stepIcon, stepLabel, validId,
  type DCommitStatus, type DJob, type DNotify, type DParam, type DRefFilter, type DSpec, type DStep, type Design,
} from './model'

// ---------------- pipeline ----------------

type PTab = 'general' | 'triggers' | 'params' | 'env' | 'notify'

export function PipelinePanel({ spec, onChange }: { spec: DSpec; onChange: (s: DSpec) => void }) {
  const [tab, setTab] = useState<PTab>('general')
  const set = <K extends keyof DSpec>(k: K, v: DSpec[K]) => onChange({ ...spec, [k]: v })
  const setDef = (k: keyof DSpec['defaults'], v: unknown) => set('defaults', { ...spec.defaults, [k]: v })
  return (
    <div className="gr-stack" style={{ gap: 16 }}>
      <Tabs variant="pill" value={tab} onChange={setTab} tabs={[
        { id: 'general', label: 'General' },
        { id: 'triggers', label: 'Triggers' },
        { id: 'params', label: 'Params', count: spec.params?.length },
        { id: 'env', label: 'Env' },
        { id: 'notify', label: 'Notify', count: spec.notify?.length },
      ]} />
      {tab === 'general' && (
        <div className="gr-stack" style={{ gap: 14 }}>
          <Field label="Pipeline name" help="Shown in run lists; the pipeline's own name is used when empty"><TextInput value={spec.name} onChange={(v) => set('name', v)} placeholder="web-app" /></Field>
          <div className="gr-overline">Defaults for every job</div>
          <Field label="Container image" help="Leave empty to run steps directly in the agent's shell"><ImageInput value={spec.defaults.image} onChange={(v) => setDef('image', v)} /></Field>
          <Field label="Run on agents labelled"><ListInput value={spec.defaults.runs_on} onChange={(v) => setDef('runs_on', v)} placeholder="linux, docker" /></Field>
          <div className="g-dz-row2">
            <Field label="Timeout"><TextInput value={spec.defaults.timeout} onChange={(v) => setDef('timeout', v)} placeholder="1h" /></Field>
            <Field label="Retries"><NumberInput value={spec.defaults.retry} onChange={(v) => setDef('retry', v)} placeholder="0" /></Field>
          </div>
          <div className="gr-overline">Concurrency</div>
          <Field label="Max parallel runs" help="0 or empty = unlimited"><NumberInput value={spec.concurrency} onChange={(v) => set('concurrency', v)} placeholder="unlimited" /></Field>
          <Switch checked={!!spec.cancel_previous} onChange={(v) => set('cancel_previous', v || undefined)} label="Cancel older runs on the same branch" />
        </div>
      )}
      {tab === 'triggers' && <TriggersForm spec={spec} onChange={onChange} />}
      {tab === 'params' && <ParamsForm params={spec.params || []} onChange={(p) => set('params', p.length ? p : undefined)} />}
      {tab === 'env' && (
        <Field label="Environment variables" help={<>Available to every step. Use <span className="gr-code">{'${{ secrets.NAME }}'}</span> for secrets.</>}>
          <KVEditor value={spec.env} onChange={(v) => set('env', v)} />
        </Field>
      )}
      {tab === 'notify' && (
        <div className="gr-stack" style={{ gap: 14 }}>
          <CommitStatusForm value={spec.commit_status} onChange={(c) => set('commit_status', c)} />
          <NotifyForm list={spec.notify || []} onChange={(n) => set('notify', n.length ? n : undefined)} />
        </div>
      )}
    </div>
  )
}

function RefFilterForm({ label, help, f, onChange, branchLabel = 'Branches', branchPlaceholder = 'main, release/*' }: {
  label: string; help: string; f?: DRefFilter; onChange: (f?: DRefFilter) => void; branchLabel?: string; branchPlaceholder?: string
}) {
  return (
    <div className={cx('g-dz-trigger', f && 'is-on')}>
      <Switch checked={!!f} onChange={(v) => onChange(v ? {} : undefined)} label={<span><b>{label}</b><span className="gr-caption" style={{ display: 'block' }}>{help}</span></span>} />
      {f && (
        <div className="gr-stack" style={{ gap: 10, marginTop: 12 }}>
          <Field label={branchLabel} help="Glob patterns; prefix with ! to exclude. Empty = all."><ListInput mono value={f.branches} onChange={(v) => onChange({ ...f, branches: v })} placeholder={branchPlaceholder} /></Field>
          {branchLabel === 'Branches' && <Field label="Only when these paths change"><ListInput mono value={f.paths} onChange={(v) => onChange({ ...f, paths: v })} placeholder="src/**, !docs/**" /></Field>}
        </div>
      )}
    </div>
  )
}

function TriggersForm({ spec, onChange }: { spec: DSpec; onChange: (s: DSpec) => void }) {
  const on = spec.on
  const set = (k: keyof DSpec['on'], v: unknown) => onChange({ ...spec, on: { ...on, [k]: v } })
  const [cron, setCron] = useState('')
  return (
    <div className="gr-stack" style={{ gap: 12 }}>
      <RefFilterForm label="Push" help="Commits pushed to the repository (webhook)" f={on.push} onChange={(f) => set('push', f)} />
      <RefFilterForm label="Pull requests" help="Opened or updated pull/merge requests" f={on.pull_request} onChange={(f) => set('pull_request', f)} />
      <RefFilterForm label="Tags" help="Tags pushed to the repository" f={on.tag} onChange={(f) => set('tag', f)} branchLabel="Tag patterns" branchPlaceholder="v*" />
      <div className={cx('g-dz-trigger', !!on.cron?.length && 'is-on')}>
        <b>Schedule</b><span className="gr-caption" style={{ display: 'block' }}>Cron expressions (minute hour day month weekday)</span>
        <div className="g-labels" style={{ margin: '10px 0' }}>
          {(on.cron || []).map((c, ci) => <span key={ci} className="g-dz-chip mono">{cronPresets.find((p) => p.value === cronExpr(c))?.label || cronExpr(c)}{typeof c !== 'string' && c.timezone ? ` (${c.timezone})` : ''}
            <button type="button" aria-label="Remove" onClick={() => set('cron', (on.cron || []).filter((_, k) => k !== ci))}><Icon name="x" sm /></button></span>)}
        </div>
        <div className="g-dz-kv" style={{ gridTemplateColumns: '1fr auto' }}>
          <select className="gr-select" value={cron} onChange={(e) => setCron(e.target.value)}>
            <option value="">Choose a schedule…</option>
            {cronPresets.map((p) => <option key={p.value} value={p.value}>{p.label} ({p.value})</option>)}
            <option value="custom">Custom cron…</option>
          </select>
          <Button size="sm" pill icon="plus" disabled={!cron || cron === 'custom'} onClick={() => { set('cron', [...(on.cron || []).filter((x) => cronExpr(x) !== cron), cron]); setCron('') }}>Add</Button>
        </div>
        {cron === 'custom' && <div style={{ marginTop: 8 }}><ListInput mono value={[]} onChange={(v) => { if (v) set('cron', [...(on.cron || []).filter((x) => !v.includes(cronExpr(x))), ...v]); setCron('') }} placeholder="*/15 * * * * then Enter" /></div>}
        {!!on.cron?.length && <div style={{ marginTop: 10 }}><Field label="Timezone" help="IANA name such as Europe/Berlin. Empty = the server's timezone."><TextInput className="mono" value={on.timezone} onChange={(v) => set('timezone', v)} placeholder={Intl.DateTimeFormat().resolvedOptions().timeZone} /></Field></div>}
      </div>
      <div className={cx('g-dz-trigger', !!on.poll && 'is-on')}>
        <Switch checked={!!on.poll} onChange={(v) => set('poll', v ? '5m' : undefined)} label={<span><b>Poll the repository</b><span className="gr-caption" style={{ display: 'block' }}>For repositories that can't send webhooks</span></span>} />
        {on.poll && <div style={{ marginTop: 10 }}><Field label="Every"><TextInput value={on.poll} onChange={(v) => set('poll', v)} placeholder="5m" /></Field></div>}
      </div>
      <div className={cx('g-dz-trigger', !!on.pipeline?.length && 'is-on')}>
        <b>After another pipeline</b><span className="gr-caption" style={{ display: 'block', marginBottom: 10 }}>Start when an upstream pipeline finishes</span>
        <div className="gr-stack" style={{ gap: 8 }}>
          {(on.pipeline || []).map((u, i) => (
            <div key={i} className="g-dz-kv">
              <Input value={u.name} placeholder="pipeline name" onChange={(e) => set('pipeline', on.pipeline!.map((x, j) => (j === i ? { ...x, name: e.target.value } : x)))} />
              <Select value={(u.status || ['success'])[0]} onChange={(e) => set('pipeline', on.pipeline!.map((x, j) => (j === i ? { ...x, status: e.target.value === 'success' ? undefined : [e.target.value] } : x)))}
                options={[{ value: 'success', label: 'succeeds' }, { value: 'failure', label: 'fails' }, { value: 'any', label: 'finishes' }]} />
              <IconButton icon="trash" label="Remove" size="sm" onClick={() => { const n = on.pipeline!.filter((_, j) => j !== i); set('pipeline', n.length ? n : undefined) }} />
            </div>
          ))}
          <button type="button" className="g-dz-add" onClick={() => set('pipeline', [...(on.pipeline || []), { name: '' }])}><Icon name="plus" sm /> Add upstream pipeline</button>
        </div>
      </div>
      <div className="g-dz-trigger is-on">
        <Switch checked={on.manual !== false} onChange={(v) => set('manual', v ? undefined : false)} label={<span><b>Manual runs</b><span className="gr-caption" style={{ display: 'block' }}>Start from the UI, API or CLI</span></span>} />
      </div>
    </div>
  )
}

const paramTypes = [
  { value: 'string', label: 'Text' }, { value: 'choice', label: 'Select (dropdown)' }, { value: 'bool', label: 'Switch (true / false)' },
  { value: 'text', label: 'Multi-line text' }, { value: 'secret', label: 'Secret' },
]

// paramType switches a parameter's type, dropping fields the new type can't use.
function paramType(p: DParam, type: string): Partial<DParam> {
  const keep = type === 'bool' ? ['true', 'false'].includes(p.default || '') : type !== 'secret' && p.type !== 'secret' && type !== 'choice'
  return { type, default: keep ? p.default : undefined, options: type === 'choice' ? p.options : undefined }
}

function ParamsForm({ params, onChange }: { params: DParam[]; onChange: (p: DParam[]) => void }) {
  const upd = (i: number, p: Partial<DParam>) => onChange(params.map((x, j) => (j === i ? { ...x, ...p } : x)))
  return (
    <div className="gr-stack" style={{ gap: 12 }}>
      <p className="gr-caption">Asked for when a run starts manually. Use them as <span className="gr-code">{'${{ params.NAME }}'}</span>.</p>
      {params.map((p, i) => (
        <div key={i} className="g-dz-box">
          <div className="g-dz-row2">
            <Field label="Name"><Input className="mono" value={p.name} onChange={(e) => upd(i, { name: e.target.value.replace(/\s+/g, '_') })} placeholder="environment" /></Field>
            <Field label="Type"><Select value={p.type || 'string'} onChange={(e) => upd(i, paramType(p, e.target.value))} options={paramTypes} /></Field>
          </div>
          {p.type === 'choice' && (
            <Field label="Options" help="Press Enter or comma to add each option. The person starting the run picks one." error={p.options?.length ? undefined : 'Add at least one option.'}>
              <ListInput value={p.options} onChange={(v) => upd(i, { options: v, default: p.default && v?.includes(p.default) ? p.default : undefined })} placeholder="staging, production" />
            </Field>
          )}
          <div className="g-dz-row2">
            <Field label="Default">{p.type === 'bool'
              ? <Select value={p.default || 'false'} onChange={(e) => upd(i, { default: e.target.value })} options={['false', 'true']} />
              : p.type === 'choice' ? <Select value={p.default || ''} onChange={(e) => upd(i, { default: e.target.value || undefined })} options={[{ value: '', label: '(first option)' }, ...(p.options || [])]} />
              : <TextInput value={p.default} onChange={(v) => upd(i, { default: v })} />}</Field>
            <Field label="Description"><TextInput value={p.description} onChange={(v) => upd(i, { description: v })} /></Field>
          </div>
          <div className="gr-row">
            <Switch checked={!!p.required} onChange={(v) => upd(i, { required: v || undefined })} label="Required" />
            <span className="gr-spacer" />
            <Button variant="ghost" size="sm" pill icon="trash" onClick={() => onChange(params.filter((_, j) => j !== i))}>Remove</Button>
          </div>
        </div>
      ))}
      <button type="button" className="g-dz-add" onClick={() => onChange([...params, { name: `param${params.length + 1}`, type: 'string' }])}><Icon name="plus" sm /> Add parameter</button>
    </div>
  )
}

const statusProviders = [
  { value: '', label: 'Detect from repository URL' }, { value: 'github', label: 'GitHub' }, { value: 'gitlab', label: 'GitLab' },
  { value: 'gitea', label: 'Gitea / Forgejo' }, { value: 'bitbucket', label: 'Bitbucket Cloud' },
]

function CommitStatusForm({ value, onChange }: { value?: DCommitStatus; onChange: (c: DCommitStatus | undefined) => void }) {
  const c = value || {}
  const upd = (k: keyof DCommitStatus, v?: string) => {
    const n: DCommitStatus = { ...c, [k]: v || undefined }
    onChange(Object.values(n).some((x) => x !== undefined && x !== false) ? n : undefined)
  }
  return (
    <div className="gr-stack" style={{ gap: 10 }}>
      <div className="gr-overline">Git commit status</div>
      <Switch checked={!c.disabled} onChange={(on) => onChange(on ? undefined : { disabled: true })}
        label="Report run status on commits and pull requests" />
      {!c.disabled && (
        <>
          <Field label="Check name" help="Shown on the pull request; use it as a required check. Default: plumber/<pipeline>">
            <TextInput value={c.context} onChange={(v) => upd('context', v)} placeholder="plumber/<pipeline>" />
          </Field>
          <Field label="API token" help={<>Defaults to the pipeline's git credential. Needs commit status write access.</>}>
            <TextInput value={c.token} onChange={(v) => upd('token', v)} placeholder="${{ secrets.GITHUB_TOKEN }}" />
          </Field>
          <div className="g-dz-row2">
            <Field label="Git host"><Select value={c.provider || ''} onChange={(e) => upd('provider', e.target.value)} options={statusProviders} /></Field>
            <Field label="API URL" help="Self-hosted only"><TextInput value={c.api_url} onChange={(v) => upd('api_url', v)} placeholder="https://git.example.com/api/v4" /></Field>
          </div>
        </>
      )}
    </div>
  )
}

const notifyKinds = [{ value: 'slack', label: 'Slack' }, { value: 'email', label: 'Email' }, { value: 'webhook', label: 'Webhook' }]
const notifyWhen = ['failure', 'fixed', 'success', 'changed', 'always']

function NotifyForm({ list, onChange }: { list: DNotify[]; onChange: (n: DNotify[]) => void }) {
  const kind = (n: DNotify) => (n.email ? 'email' : n.webhook !== undefined ? 'webhook' : 'slack')
  const upd = (i: number, n: DNotify) => onChange(list.map((x, j) => (j === i ? n : x)))
  return (
    <div className="gr-stack" style={{ gap: 12 }}>
      <p className="gr-caption">Sent when a run finishes. By default on failure and when a broken pipeline is fixed.</p>
      {list.map((n, i) => {
        const k = kind(n)
        const on = n.on || ['failure', 'fixed']
        return (
          <div key={i} className="g-dz-box">
            <div className="g-dz-kv" style={{ gridTemplateColumns: '120px 1fr auto' }}>
              <Select value={k} onChange={(e) => upd(i, { on: n.on, ...(e.target.value === 'email' ? { email: [] } : { [e.target.value]: '' }) })} options={notifyKinds} />
              {k === 'email' ? <ListInput value={n.email} onChange={(v) => upd(i, { ...n, email: v || [] })} placeholder="team@example.com" />
                : <Input className="mono" value={(k === 'slack' ? n.slack : n.webhook) || ''} placeholder={k === 'slack' ? '${{ secrets.SLACK_WEBHOOK }}' : 'https://hooks.example.com/ci'}
                  onChange={(e) => upd(i, { ...n, [k]: e.target.value })} />}
              <IconButton icon="trash" label="Remove" size="sm" onClick={() => onChange(list.filter((_, j) => j !== i))} />
            </div>
            <div className="g-labels" style={{ marginTop: 10 }}>
              {notifyWhen.map((w) => (
                <button key={w} type="button" className={cx('g-dz-toggle', on.includes(w) && 'is-on')}
                  onClick={() => { const next = on.includes(w) ? on.filter((x) => x !== w) : [...on, w]; upd(i, { ...n, on: next.length ? next : undefined }) }}>{w}</button>
              ))}
            </div>
          </div>
        )
      })}
      <button type="button" className="g-dz-add" onClick={() => onChange([...list, { slack: '${{ secrets.SLACK_WEBHOOK }}' }])}><Icon name="plus" sm /> Add notification</button>
    </div>
  )
}

function ImageInput({ value, onChange }: { value?: string; onChange: (v?: string) => void }) {
  return (
    <>
      <TextInput icon="box" className="mono" list="g-dz-images" value={value} onChange={onChange} placeholder="node:20" />
      <datalist id="g-dz-images">{imageSuggestions.map((i) => <option key={i} value={i} />)}</datalist>
    </>
  )
}

// ---------------- job ----------------

export function JobPanel({ d, id, onChange, onRename, onDelete, onDuplicate, onSelectStep, onAddStep, problems }: {
  d: Design; id: string; onChange: (j: DJob) => void; onRename: (to: string) => void; onDelete: () => void; onDuplicate: () => void
  onSelectStep: (i: number) => void; onAddStep: () => void; problems: string[]
}) {
  const j = d.spec.jobs[id]
  const [newId, setNewId] = useState(id)
  const set = <K extends keyof DJob>(k: K, v: DJob[K]) => onChange({ ...j, [k]: v })
  const others = d.order.filter((o) => o !== id)
  const idTaken = newId !== id && newId in d.spec.jobs
  const moveStep = (from: number, to: number) => {
    if (to < 0 || to >= j.steps.length) return
    const s = [...j.steps]
    const [x] = s.splice(from, 1)
    s.splice(to, 0, x)
    set('steps', s)
  }
  const [drag, setDrag] = useState<number | null>(null)
  const matrix = Object.entries(j.matrix || {})

  return (
    <div className="gr-stack" style={{ gap: 12 }}>
      {problems.length > 0 && <div className="g-dz-problems">{problems.map((p, i) => <div key={i}><Icon name="alert" sm /> {p}</div>)}</div>}
      <Section title="Basics" icon="edit" open>
        <Field label="Job id" error={!validId(newId) ? 'Letters, digits, - and _ only' : idTaken ? 'Another job has this id' : undefined} help="Used by needs: and in expressions">
          <Input className="mono" value={newId} onChange={(e) => setNewId(e.target.value)} onBlur={() => { if (validId(newId) && !idTaken) onRename(newId); else setNewId(id) }}
            onKeyDown={(e) => e.key === 'Enter' && (e.target as HTMLInputElement).blur()} />
        </Field>
        <Field label="Display name"><TextInput value={j.name} onChange={(v) => set('name', v)} placeholder={id} /></Field>
        <Field label="Runs after" help={others.length ? 'Jobs that must finish first. Jobs with nothing in common run in parallel.' : 'Add more jobs to chain them.'}>
          <div className="g-labels">
            {others.map((o) => {
              const on = !!j.needs?.includes(o)
              const ok = on || canNeed(d.spec.jobs, id, o)
              return (
                <button key={o} type="button" disabled={!ok} title={ok ? '' : `${o} already runs after ${id}`} className={cx('g-dz-toggle', on && 'is-on')}
                  onClick={() => { const n = on ? (j.needs || []).filter((x) => x !== o) : [...(j.needs || []), o]; set('needs', n.length ? n : undefined) }}>
                  {on && <Icon name="check" sm />}{d.spec.jobs[o].name || o}
                </button>
              )
            })}
          </div>
        </Field>
        <Field label="Run when"><ChoiceOrCustom value={j.if} onChange={(v) => set('if', v)} presets={conditionPresets} customPlaceholder="branch == 'main' && params.deploy == 'true'" /></Field>
      </Section>

      <Section title="Steps" icon="list" open badge={<Badge tone="outline">{j.steps.length}</Badge>}>
        <div className="gr-stack" style={{ gap: 6 }}>
          {j.steps.map((s, i) => (
            <div key={i} className={cx('g-dz-steprow', drag === i && 'is-drag')} draggable onDragStart={() => setDrag(i)} onDragEnd={() => setDrag(null)}
              onDragOver={(e) => e.preventDefault()} onDrop={() => { if (drag !== null) moveStep(drag, i); setDrag(null) }}>
              <span className="g-dz-grip" title="Drag to reorder"><Icon name="menu" sm /></span>
              <button type="button" className="g-dz-steprow__main" onClick={() => onSelectStep(i)}>
                <Icon name={stepIcon(s)} sm /><span className="g-ellipsis">{stepLabel(s)}</span>
                {s.if && <Badge tone="outline">if</Badge>}
              </button>
              <IconButton icon="arrow-up" label="Move up" size="sm" disabled={i === 0} onClick={() => moveStep(i, i - 1)} />
              <IconButton icon="trash" label="Delete step" size="sm" onClick={() => set('steps', j.steps.filter((_, k) => k !== i))} />
            </div>
          ))}
          <button type="button" className="g-dz-add" onClick={onAddStep}><Icon name="plus" sm /> Add step</button>
        </div>
      </Section>

      <Section title="Where it runs" icon="monitor" badge={j.image && <Badge tone="outline">{j.image}</Badge>}>
        <Field label="Container image" help={d.spec.defaults.image ? `Default: ${d.spec.defaults.image}` : 'Empty = the agent shell'}><ImageInput value={j.image} onChange={(v) => set('image', v)} /></Field>
        <Field label="Agent labels"><ListInput value={j.runs_on} onChange={(v) => set('runs_on', v)} placeholder="linux, gpu" /></Field>
        <Field label="Working directory"><TextInput className="mono" value={j.workdir} onChange={(v) => set('workdir', v)} placeholder="." /></Field>
        <Switch checked={j.checkout !== false} onChange={(v) => set('checkout', v ? undefined : false)} label="Check out the repository first" />
        <Field label="Services" help="Sidecar containers (databases, caches) reachable by alias">
          <div className="gr-stack" style={{ gap: 8 }}>
            {(j.services || []).map((s, i) => (
              <div key={i} className="g-dz-kv">
                <Input className="mono" value={s.image} placeholder="postgres:16" onChange={(e) => set('services', j.services!.map((x, k) => (k === i ? { ...x, image: e.target.value } : x)))} />
                <Input className="mono" value={s.alias || ''} placeholder="alias (db)" onChange={(e) => set('services', j.services!.map((x, k) => (k === i ? { ...x, alias: e.target.value || undefined } : x)))} />
                <IconButton icon="trash" label="Remove" size="sm" onClick={() => { const n = j.services!.filter((_, k) => k !== i); set('services', n.length ? n : undefined) }} />
              </div>
            ))}
            <button type="button" className="g-dz-add" onClick={() => set('services', [...(j.services || []), { image: '' }])}><Icon name="plus" sm /> Add service</button>
          </div>
        </Field>
      </Section>

      <Section title="Approval gate" icon="lock" badge={j.approval && <Badge tone="red">on</Badge>}>
        <Switch checked={!!j.approval} onChange={(v) => set('approval', v ? { message: `Run ${j.name || id}?` } : undefined)} label="Pause until someone approves" />
        {j.approval && <>
          <Field label="Message"><TextInput value={j.approval.message} onChange={(v) => set('approval', { ...j.approval, message: v })} /></Field>
          <Field label="Who can approve" help="Usernames or roles (maintainer, admin). Empty = any developer."><ListInput value={j.approval.approvers} onChange={(v) => set('approval', { ...j.approval, approvers: v })} placeholder="maintainer" /></Field>
          <Field label="Expire after"><TextInput value={j.approval.timeout} onChange={(v) => set('approval', { ...j.approval, timeout: v })} placeholder="24h" /></Field>
        </>}
      </Section>

      <Section title="Matrix" icon="grid" badge={matrix.length > 0 && <Badge tone="outline">×{matrix.reduce((n, [, v]) => n * Math.max(1, v.length), 1)}</Badge>}>
        <p className="gr-caption">Run this job once per combination. Read values with <span className="gr-code">{'${{ matrix.KEY }}'}</span>.</p>
        {matrix.map(([k, vals], i) => (
          <div key={i} className="g-dz-kv" style={{ gridTemplateColumns: '110px 1fr auto' }}>
            <Input className="mono" value={k} onChange={(e) => {
              const m: Record<string, string[]> = {}
              matrix.forEach(([kk, vv], ii) => { m[ii === i ? e.target.value : kk] = vv })
              set('matrix', m)
            }} />
            <ListInput mono value={vals} onChange={(v) => set('matrix', { ...j.matrix, [k]: v || [] })} placeholder="18, 20, 22" />
            <IconButton icon="trash" label="Remove" size="sm" onClick={() => { const m = { ...j.matrix }; delete m[k]; set('matrix', Object.keys(m).length ? m : undefined) }} />
          </div>
        ))}
        <button type="button" className="g-dz-add" onClick={() => {
          let k = 'axis'; for (let n = 2; j.matrix && k in j.matrix; n++) k = `axis${n}`
          set('matrix', { ...j.matrix, [k]: [] })
        }}><Icon name="plus" sm /> Add axis</button>
      </Section>

      <Section title="Results & caching" icon="upload" badge={(j.artifacts?.length || j.tests?.length || j.cache) ? <Badge tone="outline">set</Badge> : undefined}>
        <Field label="Keep artifacts" help="Files to upload after the job"><ListInput mono value={j.artifacts} onChange={(v) => set('artifacts', v)} placeholder="dist/**" /></Field>
        <Field label="JUnit test reports"><ListInput mono value={j.tests} onChange={(v) => set('tests', v)} placeholder="reports/*.xml" /></Field>
        <Switch checked={!!j.cache} onChange={(v) => set('cache', v ? { key: "deps-${{ hashFiles('package-lock.json') }}", paths: ['node_modules'] } : undefined)} label="Cache dependencies between runs" />
        {j.cache && <>
          <Field label="Cache key"><Input className="mono" value={j.cache.key} onChange={(e) => set('cache', { ...j.cache!, key: e.target.value })} /></Field>
          <Field label="Cached paths"><ListInput mono value={j.cache.paths} onChange={(v) => set('cache', { ...j.cache!, paths: v || [] })} /></Field>
        </>}
      </Section>

      <Section title="Reliability" icon="refresh">
        <div className="g-dz-row2">
          <Field label="Timeout"><TextInput value={j.timeout} onChange={(v) => set('timeout', v)} placeholder={d.spec.defaults.timeout || '1h'} /></Field>
          <Field label="Retries"><NumberInput value={j.retry} onChange={(v) => set('retry', v)} placeholder="0" /></Field>
        </div>
        <Switch checked={!!j.allow_failure} onChange={(v) => set('allow_failure', v || undefined)} label="Don't fail the run if this job fails" />
      </Section>

      <Section title="Environment" icon="settings" badge={j.env && <Badge tone="outline">{Object.keys(j.env).length}</Badge>}>
        <KVEditor value={j.env} onChange={(v) => set('env', v)} />
      </Section>

      <div className="gr-row">
        <Button variant="soft" size="sm" pill icon="layers" onClick={onDuplicate}>Duplicate</Button>
        <span className="gr-spacer" />
        <Button variant="danger" size="sm" pill icon="trash" onClick={onDelete}>Delete job</Button>
      </div>
    </div>
  )
}

// ---------------- step ----------------

export function StepPanel({ step, plugins, onChange, onDelete, onBack, index, count, onMove }: {
  step: DStep; plugins: PluginInfo[]; onChange: (s: DStep) => void; onDelete: () => void; onBack: () => void
  index: number; count: number; onMove: (to: number) => void
}) {
  const set = <K extends keyof DStep>(k: K, v: DStep[K]) => onChange({ ...step, [k]: v })
  const info = step.uses ? plugins.find((p) => p.name === step.uses) : undefined
  const isShell = !step.uses
  const w = step.with || {}
  const show = (v: unknown) => (v === undefined || v === null ? '' : typeof v === 'string' ? v : JSON.stringify(v))
  const parse = (old: unknown, text: string): unknown => {
    if (text === '') return undefined
    if (typeof old === 'string' || old === undefined) return text
    try { return JSON.parse(text) } catch { return text }
  }
  const setWith = (k: string, text: string) => {
    const next = { ...w, [k]: parse(w[k], text) }
    if (next[k] === undefined) delete next[k]
    set('with', Object.keys(next).length ? next : undefined)
  }
  const declared = new Set(info?.inputs.map((i) => i.name) || [])
  const extra = Object.fromEntries(Object.entries(w).filter(([k]) => !declared.has(k)).map(([k, v]) => [k, show(v)]))
  const head = (
    <div className="gr-row">
      <Button variant="ghost" size="sm" pill icon="chevron-left" onClick={onBack}>Back to job</Button>
      <span className="gr-spacer" />
      <span className="gr-caption">Step {index + 1} of {count}</span>
      <IconButton icon="arrow-up" label="Move up" size="sm" disabled={index === 0} onClick={() => onMove(index - 1)} />
      <IconButton icon="chevron-down" label="Move down" size="sm" disabled={index === count - 1} onClick={() => onMove(index + 1)} />
    </div>
  )

  if (step.parallel) {
    const kids = step.parallel
    const setKid = (k: number, c: DStep) => set('parallel', kids.map((x, i) => (i === k ? c : x)))
    return (
      <div className="gr-stack" style={{ gap: 12 }}>
        {head}
        <div className="g-dz-stephead">
          <span className="gr-well gr-well--sm"><Icon name="layers" sm /></span>
          <div className="g-grow"><b>Parallel group</b><div className="gr-caption">These steps start together in the same workspace; the next step waits for all of them.</div></div>
        </div>
        <Field label="Group name" help="Shown in the run log next to each step"><TextInput value={step.name} onChange={(v) => set('name', v)} placeholder="Checks" /></Field>
        <Field label="Steps in this group" help="Plugin steps and per-step retries can be set in the YAML editor.">
          <div className="gr-stack" style={{ gap: 10 }}>
            {kids.map((c, k) => (
              <div key={k} className="gr-stack" style={{ gap: 6 }}>
                <div className="gr-row" style={{ gap: 6 }}>
                  <TextInput value={c.name} onChange={(v) => setKid(k, { ...c, name: v })} placeholder={stepLabel({ ...c, name: undefined })} />
                  <IconButton icon="trash" label="Remove from group" size="sm" disabled={kids.length <= 1} onClick={() => set('parallel', kids.filter((_, i) => i !== k))} />
                </div>
                {c.uses ? <div className="gr-caption">Plugin <span className="gr-code">{c.uses}</span>, edit its inputs in the YAML editor.</div>
                  : <Code value={c.run || ''} onChange={(v) => setKid(k, { ...c, run: v })} placeholder="npm test" />}
              </div>
            ))}
            <button type="button" className="g-dz-add" onClick={() => set('parallel', [...kids, { run: '' }])}><Icon name="plus" sm /> Add a parallel step</button>
          </div>
        </Field>
        <Switch checked={!!step.fail_fast} onChange={(v) => set('fail_fast', v || undefined)} label="Stop the other steps as soon as one fails" />
        <Section title="Conditions & errors" icon="filter" badge={(step.if || step.continue_on_error) ? <Badge tone="outline">set</Badge> : undefined}>
          <Field label="Run when"><ChoiceOrCustom value={step.if} onChange={(v) => set('if', v)} presets={conditionPresets} customPlaceholder="matrix.node == '20'" /></Field>
          <Switch checked={!!step.continue_on_error} onChange={(v) => set('continue_on_error', v || undefined)} label="Continue the job if the group fails" />
          <Field label="Working directory" help="Applies to every step in the group"><TextInput className="mono" value={step.workdir} onChange={(v) => set('workdir', v)} placeholder="." /></Field>
        </Section>
        <Section title="Environment" icon="settings" badge={step.env && <Badge tone="outline">{Object.keys(step.env).length}</Badge>}>
          <KVEditor value={step.env} onChange={(v) => set('env', v)} />
        </Section>
        <div className="gr-row"><span className="gr-spacer" /><Button variant="danger" size="sm" pill icon="trash" onClick={onDelete}>Delete group</Button></div>
      </div>
    )
  }

  return (
    <div className="gr-stack" style={{ gap: 12 }}>
      <div className="gr-row">
        <Button variant="ghost" size="sm" pill icon="chevron-left" onClick={onBack}>Back to job</Button>
        <span className="gr-spacer" />
        <span className="gr-caption">Step {index + 1} of {count}</span>
        <IconButton icon="arrow-up" label="Move up" size="sm" disabled={index === 0} onClick={() => onMove(index - 1)} />
        <IconButton icon="chevron-down" label="Move down" size="sm" disabled={index === count - 1} onClick={() => onMove(index + 1)} />
      </div>
      <div className="g-dz-stephead">
        <span className="gr-well gr-well--sm"><Icon name={stepIcon(step)} sm /></span>
        <div className="g-grow"><b>{isShell ? 'Shell command' : step.uses}</b><div className="gr-caption">{isShell ? 'Runs in the job container or agent shell' : info?.description || (step.uses?.startsWith('jenkins') ? 'Runs through the Jenkins bridge' : 'Custom plugin')}</div></div>
      </div>
      <Field label="Step name" help="Shown in the run log"><TextInput value={step.name} onChange={(v) => set('name', v)} placeholder={stepLabel({ ...step, name: undefined })} /></Field>
      {isShell ? (
        <Field label="Script" help={<>One or more lines. <span className="gr-code">{'${{ }}'}</span> expressions are expanded; write outputs to <span className="gr-code">$GOOSE_OUTPUT</span>.</>}>
          <Code value={step.run || ''} onChange={(v) => set('run', v)} placeholder="npm ci && npm test" />
        </Field>
      ) : (
        <>
          <Field label="Plugin"><Input className="mono" value={step.uses} onChange={(e) => set('uses', e.target.value)} /></Field>
          {info?.inputs.map((inp) => (
            <Field key={inp.name} label={inp.name + (inp.required ? ' *' : '')} help={inp.description} error={inp.required && !show(w[inp.name]) ? 'Required' : undefined}>
              {inp.name === 'script' ? <Code value={show(w[inp.name])} onChange={(v) => setWith(inp.name, v)} />
                : <Input className="mono" value={show(w[inp.name])} placeholder={inp.default} onChange={(e) => setWith(inp.name, e.target.value)} />}
            </Field>
          ))}
          {step.uses === 'jenkins' && !info && <>
            <Field label="Pipeline script" help="Any Jenkins Pipeline snippet; runs on this job's workspace"><Code value={show(w.script)} onChange={(v) => setWith('script', v)} placeholder="recordIssues tools: [eslint(pattern: 'eslint.xml')]" /></Field>
            <Field label="Required Jenkins plugins" help="Checked as installed before running"><ListInput value={Array.isArray(w.plugins) ? (w.plugins as string[]) : undefined}
              onChange={(v) => { const n = { ...w, plugins: v }; if (!v) delete n.plugins; set('with', Object.keys(n).length ? n : undefined) }} placeholder="warnings-ng" /></Field>
          </>}
          {!(step.uses === 'jenkins' && !info) && (
            <Field label={info ? 'Other inputs' : 'Inputs (with:)'} help={step.uses?.startsWith('jenkins/') ? 'Named arguments of the Jenkins step' : undefined}>
              <KVEditor key={step.uses} value={extra} keyPlaceholder="input" addLabel="Add input" onChange={(v) => {
                const n: Record<string, unknown> = {}
                Object.entries(w).forEach(([k, val]) => { if (declared.has(k)) n[k] = val })
                Object.entries(v || {}).forEach(([k, val]) => { n[k] = parse(w[k], val) })
                set('with', Object.keys(n).length ? n : undefined)
              }} />
            </Field>
          )}
        </>
      )}
      <Section title="Conditions & errors" icon="filter" badge={(step.if || step.continue_on_error || step.retry) ? <Badge tone="outline">set</Badge> : undefined}>
        <Field label="Run when"><ChoiceOrCustom value={step.if} onChange={(v) => set('if', v)} presets={conditionPresets} customPlaceholder="matrix.node == '20'" /></Field>
        <Switch checked={!!step.continue_on_error} onChange={(v) => set('continue_on_error', v || undefined)} label="Continue the job if this step fails" />
        <div className="g-dz-row2">
          <Field label="Timeout"><TextInput value={step.timeout} onChange={(v) => set('timeout', v)} placeholder="10m" /></Field>
          <Field label="Retries"><NumberInput value={step.retry} onChange={(v) => set('retry', v)} placeholder="0" /></Field>
        </div>
        <Field label="Working directory"><TextInput className="mono" value={step.workdir} onChange={(v) => set('workdir', v)} placeholder="." /></Field>
      </Section>
      <Section title="Environment" icon="settings" badge={step.env && <Badge tone="outline">{Object.keys(step.env).length}</Badge>}>
        <KVEditor value={step.env} onChange={(v) => set('env', v)} />
      </Section>
      <div className="gr-row"><span className="gr-spacer" /><Button variant="danger" size="sm" pill icon="trash" onClick={onDelete}>Delete step</Button></div>
    </div>
  )
}
