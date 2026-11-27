import type { Example } from '../api'
import { YamlEditor, useValidation } from './Editor'
import { Dag } from './Dag'
import { Alert, Badge, Button, Copy, Modal } from '../ui'

// ExamplePreview shows an example's description, job graph, parameters and YAML before it is used.
export function ExamplePreview({ example, onClose, onUse }: { example: Example | null; onClose: () => void; onUse: (ex: Example) => void }) {
  const v = useValidation(example?.yaml ?? '', !!example)
  const current = v && example ? v : null
  return (
    <Modal open={!!example} onClose={onClose} wide={900} icon="file" title={example?.name ?? ''} subtitle={example?.file}
      footer={<>
        <Button variant="ghost" pill onClick={onClose}>Close</Button>
        <Button variant="primary" pill icon="check" onClick={() => example && onUse(example)}>Use this example</Button>
      </>}>
      {example && (
        <div className="gr-stack" style={{ gap: 16 }}>
          <p className="gr-muted">{example.description}</p>
          {!current ? <div className="gr-caption">Validating…</div> : !current.valid ? (
            <Alert tone="danger" title="This example has problems">
              <ul className="gr-ul" style={{ marginTop: 6 }}>{current.problems.map((p, i) => <li key={i}>{p}</li>)}</ul>
            </Alert>
          ) : (
            <>
              <div>
                <div className="gr-overline" style={{ marginBottom: 10 }}>
                  {current.graph.length} job{current.graph.length === 1 ? '' : 's'}
                  {current.triggers && current.triggers.length > 0 && <> · triggers: {current.triggers.join(', ')}</>}
                </div>
                <Dag graph={current.graph} />
              </div>
              {current.params && current.params.length > 0 && (
                <div>
                  <div className="gr-overline" style={{ marginBottom: 8 }}>Parameters</div>
                  <div className="g-labels">{current.params.map((p) => <Badge key={p.name} tone="outline">{p.name}: {p.type || 'string'}</Badge>)}</div>
                </div>
              )}
            </>
          )}
          <div className="gr-row" style={{ justifyContent: 'space-between' }}>
            <span className="gr-overline">{example.file}</span>
            <Copy text={example.yaml} label="Copy YAML" />
          </div>
          <YamlEditor value={example.yaml} readOnly height="380px" />
        </div>
      )}
    </Modal>
  )
}
