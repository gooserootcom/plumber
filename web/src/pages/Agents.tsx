import { useCallback, useEffect, useState } from 'react'
import { api, type Agent } from '../api'
import { PageHead, useCan, useLive } from '../App'
import { Badge, Button, Card, CodeBlock, Confirm, Field, Icon, Input, Loading, Modal, Progress, Seg, Switch, ago, cx, useToast } from '../ui'

interface Resp { agents: Agent[]; registration_token?: string; server_url: string }

export default function Agents() {
  const [d, setD] = useState<Resp | null>(null)
  const [add, setAdd] = useState(false)
  const [edit, setEdit] = useState<Agent | null>(null)
  const [del, setDel] = useState<Agent | null>(null)
  const isAdmin = useCan('admin')
  const toast = useToast()
  const load = useCallback(() => api.get<Resp>('/agents').then(setD), [])
  useEffect(() => { load(); const t = setInterval(load, 10000); return () => clearInterval(t) }, [load])
  useLive(load, (e) => e.type === 'job')

  if (!d) return <Loading />
  const online = d.agents.filter((a) => a.online && !a.disabled)
  const cap = online.reduce((n, a) => n + a.capacity, 0), busy = online.reduce((n, a) => n + a.running, 0)

  return (
    <>
      <PageHead overline="Infrastructure" title="Agents" subtitle={`${online.length} of ${d.agents.length} online · ${busy}/${cap} executor slots busy`}
        actions={isAdmin && <Button variant="primary" pill icon="plus" onClick={() => setAdd(true)}>Add agent</Button>} />
      <div className="g-cardgrid">
        {d.agents.map((a) => (
          <div key={a.id} className="gr-card g-plugincard">
            <div className="gr-row" style={{ flexWrap: 'nowrap' }}>
              <span className={cx('gr-well', a.online && !a.disabled && 'gr-well--brand')}><Icon name={a.builtin ? 'home' : 'monitor'} /></span>
              <div style={{ flex: 1, minWidth: 0 }}>
                <h4 className="g-ellipsis">{a.name}{a.builtin && <Badge tone="neutral">built-in</Badge>}</h4>
                <div className="gr-caption">{a.os}/{a.arch}{a.version && ` · v${a.version}`} · seen {ago(a.last_seen)}</div>
              </div>
              {a.disabled ? <Badge tone="outline">Paused</Badge> : a.online ? <Badge tone="success"><span className="gr-dot" /> Online</Badge> : <Badge tone="red">Offline</Badge>}
            </div>
            <div>
              <div className="gr-row" style={{ justifyContent: 'space-between', marginBottom: 6 }}><span className="gr-caption">Executors</span><span className="gr-caption">{a.running}/{a.capacity} busy</span></div>
              <Progress value={(a.running / Math.max(1, a.capacity)) * 100} tone={a.running ? 'live' : undefined} />
            </div>
            <div className="g-labels">{a.labels.map((l) => <Badge key={l} tone="neutral">{l}</Badge>)}{a.executors.map((x) => <Badge key={'x' + x} tone="outline"><Icon name={x === 'docker' ? 'box' : 'code'} sm />{x}</Badge>)}</div>
            {isAdmin && (
              <div className="gr-row" style={{ borderTop: '1px solid var(--line)', paddingTop: 12 }}>
                <Switch checked={!a.disabled} onChange={async (v) => { await api.put(`/agents/${a.id}`, { disabled: !v }); toast(v ? `${a.name} resumed` : `${a.name} paused`); load() }} label={a.disabled ? 'Paused' : 'Accepting jobs'} />
                <span className="gr-spacer" />
                <button className="gr-card__action" onClick={() => setEdit(a)}><Icon name="edit" sm /> Edit</button>
                {!a.builtin && <button className="gr-card__action" onClick={() => setDel(a)}><Icon name="trash" sm /> Remove</button>}
              </div>
            )}
          </div>
        ))}
      </div>
      <Card title="How jobs find agents" flat>
        <p className="gr-muted">Jobs run on any online agent whose labels include all of the job's <span className="gr-code">runs_on</span> labels. Every agent also has its own name as a label,
          plus its OS, architecture and <span className="gr-code">docker</span> when Docker is available. Jobs with an <span className="gr-code">image</span> need Docker.</p>
      </Card>
      {isAdmin && <AddAgent open={add} onClose={() => setAdd(false)} token={d.registration_token || ''} server={d.server_url} onRotate={load} />}
      {edit && <EditAgent agent={edit} onClose={() => setEdit(null)} onSaved={load} />}
      <Confirm open={!!del} danger title={`Remove ${del?.name}?`} confirm="Remove" onClose={() => setDel(null)}
        message="The agent's token is revoked. Running jobs on it will fail when their lease expires. The agent can re-register with the registration token."
        onConfirm={async () => { await api.del(`/agents/${del!.id}`); toast('Agent removed'); load() }} />
    </>
  )
}

function AddAgent({ open, onClose, token, server, onRotate }: { open: boolean; onClose: () => void; token: string; server: string; onRotate: () => void }) {
  const [how, setHow] = useState<'binary' | 'docker'>('binary')
  const [name, setName] = useState('agent-1')
  const [labels, setLabels] = useState('linux')
  const toast = useToast()
  const bin = `goose agent \\\n  --server ${server} \\\n  --token ${token} \\\n  --name ${name} \\\n  --labels ${labels} \\\n  --capacity 2`
  const docker = `docker run -d --name goose-${name} --restart unless-stopped \\\n  -v /var/run/docker.sock:/var/run/docker.sock \\\n  -v goose-${name}:/work \\\n  -e GOOSE_SERVER=${server} \\\n  -e GOOSE_AGENT_TOKEN=${token} \\\n  -e GOOSE_AGENT_NAME=${name} \\\n  -e GOOSE_AGENT_LABELS=${labels} \\\n  goosecicd/goose agent --work /work`
  return (
    <Modal open={open} onClose={onClose} title="Add an agent" subtitle="Agents connect outbound to this server, so no inbound ports are needed." icon="monitor" wide
      footer={<><Button variant="ghost" pill icon="refresh" onClick={async () => { await api.post('/agents/token'); toast('Registration token rotated'); onRotate() }}>Rotate token</Button><Button variant="primary" pill onClick={onClose}>Done</Button></>}>
      <div className="gr-stack" style={{ gap: 16 }}>
        <div className="g-form">
          <Field label="Agent name"><Input value={name} onChange={(e) => setName(e.target.value.replace(/\s/g, '-'))} /></Field>
          <Field label="Labels" help="Comma separated, matched against runs_on"><Input value={labels} onChange={(e) => setLabels(e.target.value.replace(/\s/g, ''))} /></Field>
        </div>
        <Seg value={how} onChange={setHow} options={[{ value: 'binary', label: 'Binary', icon: 'code' }, { value: 'docker', label: 'Docker', icon: 'box' }]} />
        <CodeBlock>{how === 'binary' ? bin : docker}</CodeBlock>
        <p className="gr-caption">The registration token is exchanged for a per-agent token on first connect (saved in the agent's work directory). Rotating it does not disconnect existing agents.</p>
      </div>
    </Modal>
  )
}

function EditAgent({ agent, onClose, onSaved }: { agent: Agent; onClose: () => void; onSaved: () => void }) {
  const [labels, setLabels] = useState(agent.labels.join(', '))
  const [capacity, setCapacity] = useState(String(agent.capacity))
  const toast = useToast()
  return (
    <Modal open onClose={onClose} title={`Edit ${agent.name}`} icon="edit"
      footer={<><Button variant="soft" pill onClick={onClose}>Cancel</Button><Button variant="primary" pill onClick={async () => {
        await api.put(`/agents/${agent.id}`, { labels: labels.split(',').map((s) => s.trim()).filter(Boolean), capacity: Number(capacity) || 1 })
        toast('Agent updated'); onSaved(); onClose()
      }}>Save</Button></>}>
      <div className="gr-stack" style={{ gap: 16 }}>
        <Field label="Labels" help="Remote agents report labels on reconnect; edits here last until then."><Input value={labels} onChange={(e) => setLabels(e.target.value)} /></Field>
        <Field label="Parallel jobs"><Input type="number" min={1} max={64} value={capacity} onChange={(e) => setCapacity(e.target.value)} /></Field>
      </div>
    </Modal>
  )
}
