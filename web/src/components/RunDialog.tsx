import { useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { api, type Param, type Pipeline, type Run } from '../api'
import { Alert, Button, Field, Input, Modal, Select, Spin, Switch, Textarea, useToast } from '../ui'

// initialValue is the value a field starts with. A select whose default isn't one of its options
// starts on the first option, which is what the dropdown displays.
function initialValue(p: Param): string {
  if (p.type === 'choice') return p.default && p.options?.includes(p.default) ? p.default : p.options?.[0] ?? ''
  return p.default ?? (p.type === 'bool' ? 'false' : '')
}

// RunDialog collects branch + parameters ("Build with parameters") and starts a run.
export function RunDialog({ pipeline, open, onClose }: { pipeline: Pipeline; open: boolean; onClose: () => void }) {
  const [params, setParams] = useState<Param[] | null>(null)
  const [values, setValues] = useState<Record<string, string>>({})
  const [branch, setBranch] = useState(pipeline.branch)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const nav = useNavigate()
  const toast = useToast()

  useEffect(() => {
    if (!open) return
    setErr('')
    setBranch(pipeline.branch)
    api.get<{ spec: { params?: Param[] } | null; error: string }>(`/pipelines/${pipeline.id}/spec`).then((r) => {
      const ps = r.spec?.params || []
      setParams(ps)
      setValues(Object.fromEntries(ps.map((p) => [p.name, initialValue(p)])))
      if (r.error) setErr(r.error)
    }).catch((e) => { setParams([]); setErr(e.message) })
  }, [open, pipeline])

  const start = async () => {
    setBusy(true)
    try {
      const run = await api.post<Run>(`/pipelines/${pipeline.id}/run`, { branch, params: values })
      toast(`Started ${pipeline.name} #${run.number}`)
      onClose()
      nav(`/runs/${run.id}`)
    } catch (e) {
      setErr((e as Error).message)
    } finally {
      setBusy(false)
    }
  }

  return (
    <Modal open={open} onClose={onClose} title={`Run ${pipeline.name}`} subtitle="Start a run now with the parameters below." icon="zap"
      footer={<><Button variant="soft" pill onClick={onClose}>Cancel</Button><Button variant="primary" pill icon="arrow-right" loading={busy} onClick={start} disabled={params === null}>Start run</Button></>}>
      {params === null ? <div className="gr-row"><Spin /> <span className="gr-caption">Loading parameters…</span></div> : (
        <div className="gr-stack" style={{ gap: 16 }}>
          {pipeline.repo_url && (
            <Field label="Branch" help="Branch to build. The commit is the branch head at start time.">
              <Input icon="workflow" value={branch} onChange={(e) => setBranch(e.target.value)} />
            </Field>
          )}
          {params.map((p) => (
            <Field key={p.name} label={p.name + (p.required ? ' *' : '')} help={p.description}>
              {p.type === 'choice' ? (
                <Select value={values[p.name]} onChange={(e) => setValues({ ...values, [p.name]: e.target.value })} options={p.options || []} />
              ) : p.type === 'bool' ? (
                <Switch checked={values[p.name] === 'true'} onChange={(v) => setValues({ ...values, [p.name]: String(v) })} label={values[p.name] === 'true' ? 'Enabled' : 'Disabled'} />
              ) : p.type === 'text' ? (
                <Textarea value={values[p.name]} onChange={(e) => setValues({ ...values, [p.name]: e.target.value })} />
              ) : (
                <Input type={p.type === 'secret' ? 'password' : 'text'} value={values[p.name]} onChange={(e) => setValues({ ...values, [p.name]: e.target.value })} />
              )}
            </Field>
          ))}
          {params.length === 0 && !err && <p className="gr-muted">This pipeline has no parameters.</p>}
          {err && <Alert tone="danger" title="Could not start">{err}</Alert>}
        </div>
      )}
    </Modal>
  )
}
