import { useCallback, useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { api, type Variable } from '../api'
import { PageHead } from '../App'
import { Alert, Button, Card, Confirm, Empty, Field, Icon, Input, Loading, Modal, Textarea, ago, useToast } from '../ui'

export default function Variables() {
  return (
    <>
      <PageHead overline="Configuration" title="Variables" subtitle="Plain, non-sensitive configuration shared across pipelines: regions, hostnames, feature flags. Reference them as ${{ vars.NAME }}." />
      <Card title="Global variables" action={<span className="gr-caption">Visible to every pipeline</span>}><VariablesTable pipelineId={0} /></Card>
      <Card flat title="Using variables">
        <div className="gr-stack" style={{ gap: 10 }}>
          <p className="gr-muted">Interpolate into steps, env, plugin inputs and <span className="gr-code">if:</span> conditions. Pipeline-scoped variables (on a pipeline's Variables tab) override global ones with the same name. An undefined variable expands to an empty string.</p>
          <pre className="g-codeblock" style={{ padding: 14, margin: 0, fontFamily: 'var(--mono)', fontSize: 12.5 }}>{`env:
  AWS_REGION: \${{ vars.AWS_REGION }}
jobs:
  deploy:
    if: vars.DEPLOY_ENABLED == 'true'
    steps:
      - ./deploy.sh --host \${{ vars.DEPLOY_HOST }}`}</pre>
          <p className="gr-caption">Variables are stored in plain text, returned by the API and <strong>not</strong> masked in logs. Use <Link to="/secrets">secrets</Link> for tokens, passwords and keys.</p>
        </div>
      </Card>
    </>
  )
}

export function VariablesTable({ pipelineId }: { pipelineId: number }) {
  const [list, setList] = useState<Variable[] | null>(null)
  const [edit, setEdit] = useState<Partial<Variable> | null>(null)
  const [del, setDel] = useState<Variable | null>(null)
  const toast = useToast()
  const load = useCallback(() => api.get<Variable[]>(`/variables?pipeline_id=${pipelineId}`).then(setList), [pipelineId])
  useEffect(() => { load() }, [load])
  if (!list) return <Loading />
  return (
    <>
      {list.length === 0 ? <Empty title="No variables yet" art={false} action={<Button variant="primary" pill icon="plus" onClick={() => setEdit({})}>Add variable</Button>}>Non-sensitive settings such as regions, URLs, version numbers or feature flags.</Empty> : (
        <>
          <div className="gr-tablewrap"><table className="gr-table"><thead><tr><th>Name</th><th>Value</th><th>Description</th><th>Updated</th><th /></tr></thead><tbody>
            {list.map((v) => (
              <tr key={v.id}>
                <td className="is-strong mono"><Icon name="box" sm style={{ verticalAlign: '-3px', marginRight: 6, color: 'var(--primary)' }} />{v.name}</td>
                <td className="mono" title={v.value} style={{ maxWidth: 320, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                  {v.value === '' ? <span className="gr-caption">(empty)</span> : v.value.split('\n')[0] + (v.value.includes('\n') ? ' …' : '')}
                </td>
                <td className="gr-muted">{v.description}</td>
                <td className="gr-muted">{ago(v.updated_at)}{v.updated_by && ` by ${v.updated_by}`}</td>
                <td style={{ textAlign: 'right', whiteSpace: 'nowrap' }}>
                  <button className="gr-card__action" onClick={() => setEdit(v)}><Icon name="edit" sm /> Edit</button>{' '}
                  <button className="gr-card__action" onClick={() => setDel(v)}><Icon name="trash" sm /> Delete</button>
                </td>
              </tr>
            ))}
          </tbody></table></div>
          <div style={{ marginTop: 14 }}><Button variant="soft" pill icon="plus" onClick={() => setEdit({})}>Add variable</Button></div>
        </>
      )}
      {edit && <VariableModal initial={edit} pipelineId={pipelineId} onClose={() => setEdit(null)} onSaved={() => { load(); toast('Variable saved') }} />}
      <Confirm open={!!del} danger title={`Delete ${del?.name}?`} confirm="Delete" onClose={() => setDel(null)}
        message={pipelineId ? 'Pipelines fall back to the global variable with this name, if any.' : 'Pipelines referencing it will get an empty value unless they define their own.'}
        onConfirm={async () => { await api.del(`/variables/${del!.id}`); toast('Variable deleted'); load() }} />
    </>
  )
}

function VariableModal({ initial, pipelineId, onClose, onSaved }: { initial: Partial<Variable>; pipelineId: number; onClose: () => void; onSaved: () => void }) {
  const [name, setName] = useState(initial.name || '')
  const [value, setValue] = useState(initial.value || '')
  const [desc, setDesc] = useState(initial.description || '')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const existing = !!initial.id
  const save = async () => {
    setBusy(true); setErr('')
    try {
      await api.post('/variables', { name, value, description: desc, pipeline_id: pipelineId }); onSaved(); onClose()
    } catch (e) { setErr((e as Error).message) } finally { setBusy(false) }
  }
  return (
    <Modal open onClose={onClose} title={existing ? `Edit ${name}` : 'New variable'} icon="box"
      footer={<><Button variant="soft" pill onClick={onClose}>Cancel</Button><Button variant="primary" pill loading={busy} disabled={!name} onClick={save}>Save variable</Button></>}>
      <div className="gr-stack" style={{ gap: 16 }}>
        <Field label="Name" help="Like an environment variable: DEPLOY_HOST"><Input value={name} disabled={existing} onChange={(e) => setName(e.target.value.toUpperCase().replace(/[^A-Z0-9_]/g, '_'))} className="mono" autoFocus={!existing} /></Field>
        <Field label="Value" help="Stored and shown in plain text. Use a secret for anything sensitive.">
          <Textarea value={value} onChange={(e) => setValue(e.target.value)} className="mono" style={{ minHeight: 80, fontSize: 12.5 }} autoFocus={existing} />
        </Field>
        <Field label="Description"><Input value={desc} onChange={(e) => setDesc(e.target.value)} /></Field>
        {err && <Alert tone="danger" title="Could not save">{err}</Alert>}
      </div>
    </Modal>
  )
}
