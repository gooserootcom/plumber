import { useCallback, useEffect, useState, type ReactNode } from 'react'
import { api, type Secret, type SecretProvider } from '../api'
import { PageHead } from '../App'
import { Alert, Badge, Button, Card, Confirm, Empty, Field, Icon, Input, Loading, Modal, Select, Switch, Textarea, ago, useToast } from '../ui'

export default function Secrets() {
  return (
    <>
      <PageHead overline="Security" title="Secrets" subtitle="Encrypted at rest (AES-256-GCM) or fetched from Vault, AWS Secrets Manager or GCP Secret Manager — masked in every log. Reference them as ${{ secrets.NAME }}." />
      <Card title="Global secrets" action={<span className="gr-caption">Visible to every pipeline</span>}><SecretsTable pipelineId={0} /></Card>
      <ProvidersCard />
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
      {list.length === 0 ? <Empty title="No secrets yet" art={false} action={<Button variant="primary" pill icon="plus" onClick={() => setEdit({})}>Add secret</Button>}>Tokens, passwords, webhook URLs and SSH keys live here, encrypted or referenced from an external secret manager.</Empty> : (
        <>
          <div className="gr-tablewrap"><table className="gr-table"><thead><tr><th>Name</th><th>Source</th><th>Description</th><th>Updated</th><th /></tr></thead><tbody>
            {list.map((s) => (
              <tr key={s.id}>
                <td className="is-strong mono"><Icon name="lock" sm style={{ verticalAlign: '-3px', marginRight: 6, color: 'var(--primary)' }} />{s.name}</td>
                <td>{s.provider ? <span title={s.ref}><Badge tone="outline">{PROVIDER_SHORT[s.provider]}</Badge> <span className="gr-caption mono">{s.ref}</span></span> : <Badge>Encrypted</Badge>}</td>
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

const PROVIDER_SHORT: Record<string, string> = { vault: 'Vault', aws: 'AWS SM', gcp: 'GCP SM' }

const REF_HELP: Record<string, ReactNode> = {
  vault: <>API path without <span className="gr-code">/v1/</span>, plus <span className="gr-code">#key</span>. KV v2 paths may omit <span className="gr-code">/data/</span>: <span className="gr-code">secret/myapp#password</span>.</>,
  aws: <>Secret name or ARN, plus <span className="gr-code">#key</span> for JSON secrets. Optional <span className="gr-code">?version_stage=AWSPREVIOUS</span> before the <span className="gr-code">#</span>.</>,
  gcp: <>Full resource name, or <span className="gr-code">name[@version]</span> in the default project. Add <span className="gr-code">#key</span> for JSON payloads.</>,
}

function useProviders() {
  const [list, setList] = useState<SecretProvider[] | null>(null)
  useEffect(() => { api.get<SecretProvider[]>('/secrets/providers').then(setList).catch(() => setList([])) }, [])
  return list
}

function ProvidersCard() {
  const list = useProviders()
  if (!list || list.length === 0) return null
  return (
    <Card flat title="External secret managers" action={<span className="gr-caption">Configured on the server via environment</span>}>
      <div className="gr-tablewrap"><table className="gr-table"><thead><tr><th>Provider</th><th>Status</th><th>Details</th></tr></thead><tbody>
        {list.map((p) => (
          <tr key={p.name}>
            <td className="is-strong">{p.label}</td>
            <td>{p.configured ? <Badge tone="success">Ready</Badge> : <Badge>Not configured</Badge>}</td>
            <td className="gr-muted">{p.detail}</td>
          </tr>
        ))}
      </tbody></table></div>
      <p className="gr-caption" style={{ marginTop: 10 }}>Values are fetched when a job starts, cached for 5 minutes (<span className="gr-code">GOOSE_SECRETS_CACHE_TTL</span>) and never stored by Plumber.</p>
    </Card>
  )
}

function SecretModal({ initial, pipelineId, onClose, onSaved }: { initial: Partial<Secret>; pipelineId: number; onClose: () => void; onSaved: () => void }) {
  const providers = useProviders()
  const [name, setName] = useState(initial.name || '')
  const [source, setSource] = useState<string>(initial.provider || '')
  const [value, setValue] = useState('')
  const [ref, setRef] = useState(initial.ref || '')
  const [desc, setDesc] = useState(initial.description || '')
  const [skipVerify, setSkipVerify] = useState(false)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const existing = !!initial.id
  const external = source !== ''
  const prov = providers?.find((p) => p.name === source)
  // switching an external secret to a local one needs a value
  const needsValue = !external && (!existing || !!initial.provider)
  const save = async () => {
    setBusy(true); setErr('')
    try {
      const body = external
        ? { name, provider: source, ref, description: desc, pipeline_id: pipelineId, skip_verify: skipVerify }
        : { name, value, description: desc, pipeline_id: pipelineId }
      await api.post('/secrets', body); onSaved(); onClose()
    } catch (e) { setErr((e as Error).message) } finally { setBusy(false) }
  }
  const sourceOptions = [{ value: '', label: 'Plumber (encrypted locally)' }, ...(providers || []).map((p) => ({ value: p.name, label: p.label + (p.configured ? '' : ' — not configured') }))]
  return (
    <Modal open onClose={onClose} title={existing ? `Update ${name}` : 'New secret'} icon="lock"
      footer={<><Button variant="soft" pill onClick={onClose}>Cancel</Button><Button variant="primary" pill loading={busy} disabled={!name || (external ? !ref.trim() : needsValue && !value)} onClick={save}>{external && !skipVerify ? 'Verify & save' : 'Save secret'}</Button></>}>
      <div className="gr-stack" style={{ gap: 16 }}>
        <Field label="Name" help="Like an environment variable: GITHUB_TOKEN"><Input value={name} disabled={existing} onChange={(e) => setName(e.target.value.toUpperCase().replace(/[^A-Z0-9_]/g, '_'))} className="mono" autoFocus={!existing} /></Field>
        <Field label="Source"><Select value={source} onChange={(e) => setSource(e.target.value)} options={sourceOptions} /></Field>
        {external ? (
          <>
            <Field label="Reference" help={REF_HELP[source]}>
              <Input value={ref} onChange={(e) => setRef(e.target.value)} className="mono" placeholder={prov?.ref_example} autoFocus={existing} />
            </Field>
            {prov && !prov.configured && <Alert tone="info" title={`${prov.label} is not configured`}>{prov.detail}</Alert>}
            <Switch checked={skipVerify} onChange={setSkipVerify} label="Save without checking that Plumber can read it now" />
          </>
        ) : (
          <Field label="Value" help={existing && !needsValue ? 'Leave empty to keep the current value.' : 'Multi-line values (SSH keys, certificates) are supported.'}>
            <Textarea value={value} onChange={(e) => setValue(e.target.value)} className="mono" style={{ minHeight: 110, fontSize: 12.5 }} autoFocus={existing} />
          </Field>
        )}
        <Field label="Description"><Input value={desc} onChange={(e) => setDesc(e.target.value)} /></Field>
        {err && <Alert tone="danger" title="Could not save">{err}</Alert>}
      </div>
    </Modal>
  )
}
