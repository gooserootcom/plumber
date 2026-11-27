import { useCallback, useEffect, useState } from 'react'
import { api, type Secret } from '../api'
import { PageHead } from '../App'
import { Alert, Button, Card, Confirm, Empty, Field, Icon, Input, Loading, Modal, Textarea, ago, useToast } from '../ui'

export default function Secrets() {
  return (
    <>
      <PageHead overline="Security" title="Secrets" subtitle="Encrypted at rest (AES-256-GCM) and masked in every log. Reference them as ${{ secrets.NAME }}." />
      <Card title="Global secrets" action={<span className="gr-caption">Visible to every pipeline</span>}><SecretsTable pipelineId={0} /></Card>
      <Card flat title="Using secrets">
        <div className="gr-stack" style={{ gap: 10 }}>
          <p className="gr-muted">Interpolate into steps, env or plugin inputs. Values are never shown again after saving. Pipeline-scoped secrets (on a pipeline's Secrets tab) override global ones with the same name.</p>
          <pre className="g-codeblock" style={{ padding: 14, margin: 0, fontFamily: 'var(--mono)', fontSize: 12.5 }}>{`env:
  NPM_TOKEN: \${{ secrets.NPM_TOKEN }}
steps:
  - uses: slack
    with: { webhook: \${{ secrets.SLACK_WEBHOOK }}, message: "Done" }`}</pre>
          <p className="gr-caption">Repository credentials: store a token (or <span className="gr-code">user:token</span>) or an SSH private key, then select it as the pipeline's credential.</p>
        </div>
      </Card>
    </>
  )
}

export function SecretsTable({ pipelineId }: { pipelineId: number }) {
  const [list, setList] = useState<Secret[] | null>(null)
  const [edit, setEdit] = useState<Partial<Secret> | null>(null)
  const [del, setDel] = useState<Secret | null>(null)
  const toast = useToast()
  const load = useCallback(() => api.get<Secret[]>(`/secrets?pipeline_id=${pipelineId}`).then(setList), [pipelineId])
  useEffect(() => { load() }, [load])
  if (!list) return <Loading />
  return (
    <>
      {list.length === 0 ? <Empty title="No secrets yet" art={false} action={<Button variant="primary" pill icon="plus" onClick={() => setEdit({})}>Add secret</Button>}>Tokens, passwords, webhook URLs and SSH keys live here.</Empty> : (
        <>
          <div className="gr-tablewrap"><table className="gr-table"><thead><tr><th>Name</th><th>Description</th><th>Updated</th><th /></tr></thead><tbody>
            {list.map((s) => (
              <tr key={s.id}>
                <td className="is-strong mono"><Icon name="lock" sm style={{ verticalAlign: '-3px', marginRight: 6, color: 'var(--primary)' }} />{s.name}</td>
                <td className="gr-muted">{s.description}</td>
                <td className="gr-muted">{ago(s.updated_at)}{s.updated_by && ` by ${s.updated_by}`}</td>
                <td style={{ textAlign: 'right', whiteSpace: 'nowrap' }}>
                  <button className="gr-card__action" onClick={() => setEdit(s)}><Icon name="edit" sm /> Update</button>{' '}
                  <button className="gr-card__action" onClick={() => setDel(s)}><Icon name="trash" sm /> Delete</button>
                </td>
              </tr>
            ))}
          </tbody></table></div>
          <div style={{ marginTop: 14 }}><Button variant="soft" pill icon="plus" onClick={() => setEdit({})}>Add secret</Button></div>
        </>
      )}
      {edit && <SecretModal initial={edit} pipelineId={pipelineId} onClose={() => setEdit(null)} onSaved={() => { load(); toast('Secret saved') }} />}
      <Confirm open={!!del} danger title={`Delete ${del?.name}?`} confirm="Delete" onClose={() => setDel(null)} message="Pipelines referencing it will fail to resolve the value."
        onConfirm={async () => { await api.del(`/secrets/${del!.id}`); toast('Secret deleted'); load() }} />
    </>
  )
}

function SecretModal({ initial, pipelineId, onClose, onSaved }: { initial: Partial<Secret>; pipelineId: number; onClose: () => void; onSaved: () => void }) {
  const [name, setName] = useState(initial.name || '')
  const [value, setValue] = useState('')
  const [desc, setDesc] = useState(initial.description || '')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const existing = !!initial.id
  const save = async () => {
    setBusy(true); setErr('')
    try { await api.post('/secrets', { name, value, description: desc, pipeline_id: pipelineId }); onSaved(); onClose() } catch (e) { setErr((e as Error).message) } finally { setBusy(false) }
  }
  return (
    <Modal open onClose={onClose} title={existing ? `Update ${name}` : 'New secret'} icon="lock"
      footer={<><Button variant="soft" pill onClick={onClose}>Cancel</Button><Button variant="primary" pill loading={busy} disabled={!name || (!existing && !value)} onClick={save}>Save secret</Button></>}>
      <div className="gr-stack" style={{ gap: 16 }}>
        <Field label="Name" help="Like an environment variable: GITHUB_TOKEN"><Input value={name} disabled={existing} onChange={(e) => setName(e.target.value.toUpperCase().replace(/[^A-Z0-9_]/g, '_'))} className="mono" autoFocus={!existing} /></Field>
        <Field label="Value" help={existing ? 'Leave empty to keep the current value.' : 'Multi-line values (SSH keys, certificates) are supported.'}>
          <Textarea value={value} onChange={(e) => setValue(e.target.value)} className="mono" style={{ minHeight: 110, fontSize: 12.5 }} autoFocus={existing} />
        </Field>
        <Field label="Description"><Input value={desc} onChange={(e) => setDesc(e.target.value)} /></Field>
        {err && <Alert tone="danger" title="Could not save">{err}</Alert>}
      </div>
    </Modal>
  )
}
