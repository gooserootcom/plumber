import { useEffect, useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { api, type Example, type Pipeline, type Secret } from '../api'
import { PageHead } from '../App'
import { useValidation } from '../components/Editor'
import { ExamplePreview } from '../components/ExamplePreview'
import { ConfigEditor } from '../components/ConfigEditor'
import { templates } from '../templates'
import { Alert, Button, Card, Field, Icon, Input, Select, Tabs, Textarea, cx, useToast } from '../ui'

type Start = 'designer' | 'template' | 'jenkins' | 'repo'

const blankPipeline = `on:\n  push: { branches: [main] }\n\njobs: {}\n`

export default function PipelineNew() {
  const nav = useNavigate()
  const toast = useToast()
  const [search] = useSearchParams()
  const wantExample = search.get('example')
  const [start, setStartRaw] = useState<Start>(wantExample ? 'template' : 'designer')
  const [tpl, setTpl] = useState(templates[0].id)
  const [name, setName] = useState('')
  const [folder, setFolder] = useState('')
  const [description, setDescription] = useState('')
  const [repo, setRepo] = useState('')
  const [branch, setBranch] = useState('main')
  const [credential, setCredential] = useState('')
  const [configPath, setConfigPath] = useState('.plumber/plumber.yml')
  const [config, setConfig] = useState(blankPipeline)
  const [jenkinsfile, setJenkinsfile] = useState(sampleJenkinsfile)
  const [warnings, setWarnings] = useState<string[]>([])
  const [secrets, setSecrets] = useState<Secret[]>([])
  const [examples, setExamples] = useState<Example[]>([])
  const [preview, setPreview] = useState<Example | null>(null)
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)
  const v = useValidation(config, start !== 'repo')

  useEffect(() => { api.get<Secret[]>('/secrets?pipeline_id=0').then(setSecrets).catch(() => {}) }, [])
  useEffect(() => { api.get<Example[]>('/examples').then(setExamples).catch(() => {}) }, [])

  // Selecting an example loads its YAML and, if no name was typed yet, its pipeline name.
  const pickExample = (ex: Example) => {
    setTpl(`ex:${ex.id}`)
    setConfig(ex.yaml)
    if (!name) setName(pipelineName(ex.yaml) || ex.id)
  }

  // /pipelines/new?example=<id> (from the Docs page) opens with that example loaded.
  useEffect(() => {
    const ex = wantExample && examples.find((e) => e.id === wantExample)
    if (ex) pickExample(ex)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [examples, wantExample])

  const setStart = (s: Start) => {
    setStartRaw(s)
    if (s === 'designer' && start !== 'designer') setConfig(blankPipeline)
    if (s === 'template' && start !== 'template') setConfig(templates.find((t) => t.id === tpl)!.yaml)
  }

  const convert = async () => {
    setErr('')
    try {
      const r = await api.post<{ yaml: string; warnings: string[] }>('/import/jenkinsfile', { jenkinsfile })
      setConfig(r.yaml)
      setWarnings(r.warnings)
      toast('Jenkinsfile converted. Review the result below.')
    } catch (e) { setErr((e as Error).message) }
  }

  const create = async () => {
    setErr('')
    setBusy(true)
    try {
      const p = await api.post<Pipeline>('/pipelines', {
        name, folder, description, repo_url: repo, branch, credential, config_source: start === 'repo' ? 'repo' : 'inline',
        config_path: configPath, config: start === 'repo' ? '' : config,
      })
      toast(`Pipeline ${p.name} created`)
      nav(`/pipelines/${p.id}`)
    } catch (e) { setErr((e as Error).message) } finally { setBusy(false) }
  }

  return (
    <>
      <PageHead overline="New pipeline" title="Create a pipeline" subtitle="Build it visually, start from a template, import a Jenkinsfile or read the Plumber config from your repository. You can change everything later." />
      <Tabs value={start} onChange={setStart} tabs={[
        { id: 'designer', label: 'Design visually', icon: 'workflow' },
        { id: 'template', label: 'From a template', icon: 'sparkle' },
        { id: 'jenkins', label: 'Import Jenkinsfile', icon: 'link' },
        { id: 'repo', label: 'Plumber in repository', icon: 'code' },
      ]} />

      <div className="gr-stack" style={{ gap: 20 }}>
        <div className="g-split">
          <Card title="Basics">
            <div className="g-form">
              <Field label="Name" help="Letters, digits and dashes. Used in URLs and badges."><Input value={name} onChange={(e) => setName(e.target.value.replace(/\s+/g, '-'))} placeholder="web-app" autoFocus /></Field>
              <Field label="Folder" help="Optional grouping, e.g. team/backend"><Input icon="folder" value={folder} onChange={(e) => setFolder(e.target.value)} placeholder="platform" /></Field>
              <Field label="Description" style={{ gridColumn: '1 / -1' }}><Input value={description} onChange={(e) => setDescription(e.target.value)} placeholder="What does this pipeline build or deploy?" /></Field>
            </div>
          </Card>

          <Card title="Source" action={<span className="gr-caption">{start === 'repo' ? 'Required' : 'Optional: leave empty for script-only pipelines'}</span>}>
            <div className="g-form">
              <Field label="Repository URL" help="HTTPS or SSH clone URL" style={{ gridColumn: '1 / -1' }}><Input icon="link" value={repo} onChange={(e) => setRepo(e.target.value)} placeholder="https://github.com/acme/web.git" /></Field>
              <Field label="Default branch"><Input icon="workflow" value={branch} onChange={(e) => setBranch(e.target.value)} /></Field>
              <Field label="Credential" help={<>A secret with a token or SSH key. <a className="g-link" href="/secrets" target="_blank">Manage secrets</a></>}>
                <Select value={credential} onChange={(e) => setCredential(e.target.value)} options={[{ value: '', label: 'None (public repository)' }, ...secrets.map((s) => ({ value: s.name, label: s.name }))]} />
              </Field>
              {start === 'repo' && <Field label="Config path" help="Read from the repository at each run. .yml or .yaml both work."><Input icon="file" value={configPath} onChange={(e) => setConfigPath(e.target.value)} /></Field>}
            </div>
          </Card>
        </div>

          {start === 'template' && (
            <Card title="Template">
              <div className="g-cardgrid" style={{ gridTemplateColumns: 'repeat(auto-fill, minmax(220px, 1fr))' }}>
                {templates.map((t) => (
                  <button key={t.id} className={cx('g-template', tpl === t.id && 'is-on')} onClick={() => { setTpl(t.id); setConfig(t.yaml) }}>
                    <span className="gr-well gr-well--sm"><Icon name={t.icon} sm /></span>
                    <span><b>{t.name}</b><span className="gr-caption">{t.description}</span></span>
                  </button>
                ))}
              </div>
              {examples.length > 0 && (
                <>
                  <div className="gr-overline" style={{ margin: '22px 0 10px' }}>Examples</div>
                  <div className="g-cardgrid" style={{ gridTemplateColumns: 'repeat(auto-fill, minmax(260px, 1fr))' }}>
                    {examples.map((ex) => (
                      <div key={ex.id} role="button" tabIndex={0} className={cx('g-template', 'g-example', tpl === `ex:${ex.id}` && 'is-on')}
                        onClick={() => pickExample(ex)} onKeyDown={(e) => (e.key === 'Enter' || e.key === ' ') && (e.preventDefault(), pickExample(ex))}>
                        <span className="gr-well gr-well--sm"><Icon name="file" sm /></span>
                        <span style={{ flex: 1, minWidth: 0 }}>
                          <b>{ex.name}</b>
                          <span className="gr-caption g-example__desc">{ex.description}</span>
                          <span className="gr-row" style={{ marginTop: 10, gap: 8 }}>
                            <Button size="sm" pill icon="eye" onClick={(e) => { e.stopPropagation(); setPreview(ex) }}>Preview</Button>
                            <span className="gr-caption gr-code">{ex.file}</span>
                          </span>
                        </span>
                      </div>
                    ))}
                  </div>
                </>
              )}
            </Card>
          )}

          <ExamplePreview example={preview} onClose={() => setPreview(null)} onUse={(ex) => { pickExample(ex); setPreview(null); toast(`Loaded ${ex.name}. Review it below, then create the pipeline.`) }} />

          {start === 'jenkins' && (
            <Card title="Jenkinsfile" action={<Button variant="primary" size="sm" pill icon="refresh" onClick={convert}>Convert</Button>}>
              <p className="gr-muted" style={{ marginBottom: 12 }}>
                Paste a declarative Jenkinsfile. <span className="gr-code">sh</span> steps become native steps; every other plugin step
                (junit, publishHTML, slackSend…) runs through the Jenkins bridge, so nothing is lost.
              </p>
              <Textarea value={jenkinsfile} onChange={(e) => setJenkinsfile(e.target.value)} style={{ minHeight: 260, fontFamily: 'var(--mono)', fontSize: 12.5 }} />
              {warnings.length > 0 && <div style={{ marginTop: 14 }}><Alert title="Review these conversions"><ul className="gr-ul" style={{ marginTop: 6 }}>{warnings.map((w, i) => <li key={i}>{w}</li>)}</ul></Alert></div>}
            </Card>
          )}

          {start !== 'repo' ? (
            <ConfigEditor config={config} onChange={setConfig} v={v} height="480px"
              actions={<a className="gr-card__action" href="/docs" target="_blank"><Icon name="file" sm /> Reference</a>} />
          ) : (
            <Alert title="Configuration from the repository">
              Plumber reads <span className="gr-code">{configPath}</span> from <b style={{ display: 'inline' }}>{branch}</b> at the start of each run, so changes ship with your code.
              Cron and SCM-poll triggers use the version on the default branch.
            </Alert>
          )}
          {err && <Alert tone="danger" title="Could not create the pipeline">{err}</Alert>}
          <div className="gr-row">
            <Button variant="primary" pill icon="check" loading={busy} disabled={!name || (start !== 'repo' && !v?.valid) || (start === 'repo' && !repo)} onClick={create}>Create pipeline</Button>
            <Button variant="ghost" pill onClick={() => nav(-1)}>Cancel</Button>
          </div>
      </div>
    </>
  )
}

// pipelineName reads the top-level `name:` from goose.yml text.
function pipelineName(yaml: string) {
  const m = yaml.match(/^name:\s*["']?([A-Za-z0-9._-]+)["']?\s*$/m)
  return m ? m[1] : ''
}

const sampleJenkinsfile = `pipeline {
  agent { docker { image 'node:20' } }
  parameters {
    choice(name: 'ENV', choices: ['staging', 'production'], description: 'Target environment')
  }
  environment {
    CI = 'true'
  }
  stages {
    stage('Install') {
      steps { sh 'npm ci' }
    }
    stage('Test') {
      parallel {
        stage('Unit') { steps { sh 'npm test' ; junit 'reports/*.xml' } }
        stage('Lint') { steps { sh 'npm run lint' } }
      }
    }
    stage('Deploy') {
      when { branch 'main' }
      input { message 'Deploy to production?' }
      steps { sh "./deploy.sh \${params.ENV}" }
    }
  }
  post {
    failure { slackSend channel: '#ci', message: "Build failed" }
  }
}
`
