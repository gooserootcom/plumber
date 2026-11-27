import { useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { api, type Example } from '../api'
import { PageHead } from '../App'
import { ExamplePreview } from '../components/ExamplePreview'
import { Button, Card, CodeBlock, Icon, Search } from '../ui'

const full = `name: web-app                       # display name

on:                                  # what starts a run
  push: { branches: [main, "release/*", "!wip/*"], paths: ["src/**"] }
  pull_request: { branches: [main] }
  tag: { branches: ["v*"] }
  cron: ["0 2 * * *"]                # one or more schedules
  poll: "*/5 * * * *"                # poll the repo for new commits
  pipeline: [{ name: build-lib, status: [success] }]   # upstream
  manual: true                       # default true

params:                              # "build with parameters"
  - { name: target, type: choice, options: [staging, prod] }
  - { name: dry_run, type: bool, default: "true" }
  - { name: api_key, type: secret }  # masked in logs

env: { NODE_ENV: test }              # every job
concurrency: 1                       # max parallel runs of this pipeline
cancel_previous: true                # newer run on a branch cancels older ones

defaults:
  image: node:22                     # docker executor (omit = shell)
  runs_on: [linux]                   # agent labels
  timeout: 30m
  retry: 1

jobs:
  test:
    stage: verify                    # optional grouping in the UI
    matrix: { node: ["20", "22"], os: [alpine, bookworm] }
    image: node:\${{ matrix.node }}-\${{ matrix.os }}
    services:
      - { image: postgres:16, alias: db, env: { POSTGRES_PASSWORD: pw } }
    cache:
      key: npm-\${{ hashFiles('package-lock.json') }}
      paths: [node_modules]
    steps:
      - npm ci                       # a bare string is a shell step
      - name: Unit tests
        run: npm test -- --reporter junit --output reports/junit.xml
        retry: 2
        timeout: 10m
      - name: Lint (non-blocking)
        run: npm run lint
        continue_on_error: true
    tests: [reports/*.xml]           # JUnit → Tests tab
    artifacts: [coverage/**]

  build:
    needs: test
    steps:
      - run: echo "version=1.4.\${{ run.number }}" >> $GOOSE_OUTPUT
      - run: echo "BUILD_ID=abc" >> $GOOSE_ENV      # env for later steps

  deploy:
    needs: build
    if: branch == 'main' && params.target == 'prod'
    approval: { message: "Ship v\${{ needs.build.outputs.version }}?", approvers: [maintainer, alice] }
    steps:
      - ./deploy.sh \${{ params.target }} \${{ needs.build.outputs.version }}
      - uses: jenkins/junit          # any Jenkins plugin step
        with: { testResults: "reports/*.xml" }

  cleanup:
    needs: deploy
    if: always()                     # also: success(), failure(), cancelled()
    steps: [echo cleaning up]

notify:
  - slack: \${{ secrets.SLACK_WEBHOOK }}
    on: [failure, fixed]             # success | failure | fixed | changed | always
  - email: [team@example.com]
  - webhook: https://hooks.example.com/ci`

const vars: [string, string][] = [
  ['branch, tag, ref, event, trigger, actor', 'What started the run'],
  ['commit.sha / commit.short / commit.message', 'The commit being built'],
  ['run.number, run.id, pipeline.name', 'Run and pipeline identity'],
  ['params.NAME', 'Run parameters'],
  ['matrix.KEY', 'Current matrix combination'],
  ['needs.JOB.status / needs.JOB.outputs.KEY', 'Results and outputs of dependencies'],
  ['secrets.NAME', 'Decrypted secret (masked in logs)'],
  ['env.NAME', 'Pipeline/job env'],
]

const fns: [string, string][] = [
  ["contains(a, b), startsWith(a, b), endsWith(a, b)", 'String helpers (contains also works on lists)'],
  ["matches(branch, 'release/*')", 'Glob match (** crosses /)'],
  ['success(), failure(), cancelled(), always()', 'Status checks for if:'],
  ["hashFiles('package-lock.json')", 'Content hash for cache keys'],
  ["format('{0}-{1}', a, b), default(a, b), lower(), upper()", 'Formatting'],
]

const envs: [string, string][] = [
  ['GOOSE_PIPELINE, GOOSE_RUN_NUMBER, GOOSE_RUN_ID, GOOSE_JOB', 'Run identity'],
  ['GOOSE_BRANCH, GOOSE_TAG, GOOSE_COMMIT', 'Source'],
  ['GOOSE_WORKSPACE, GOOSE_ATTEMPT, GOOSE_AGENT', 'Execution'],
  ['GOOSE_OUTPUT', 'Append key=value to export job outputs'],
  ['GOOSE_ENV', 'Append key=value to set env for later steps'],
  ['MATRIX_<KEY>, PARAM_<NAME>', 'Matrix values and parameters'],
  ['BUILD_NUMBER, JOB_NAME, WORKSPACE, BRANCH_NAME, GIT_COMMIT', 'Jenkins-compatible aliases'],
]

const useCases: string[][] = [
  ['Continuous Integration', 'on: push / pull_request webhooks (GitHub, GitLab, Gitea, Bitbucket), SCM polling; cancel_previous', 'automated-testing'],
  ['Continuous Delivery', 'approval: { approvers: [maintainer] } pauses a job until someone approves it', 'release-pipeline'],
  ['Continuous Deployment', 'uses: ssh (upload + script, many hosts), docker compose, http deploy hooks; staging runs with no approval', 'release-pipeline'],
  ['Automated testing', 'Matrix unit tests, services: for databases, uses: http for API checks, tests: for JUnit reports', 'automated-testing'],
  ['Docker automation', 'uses: docker-build (build, tag, push, registry login), uses: trivy with scan_type: image', 'release-pipeline, docker-publish'],
  ['Code quality', 'uses: sonarqube (quality gate), linters as steps, uses: trivy (CVEs, secrets, misconfig)', 'code-quality'],
  ['Scheduled tasks', 'on: cron (several schedules), checkout: false, artifacts for backups, notify:', 'scheduled-maintenance'],
  ['Infrastructure automation', 'uses: terraform (plan → has_changes → approval → apply), uses: ansible', 'infrastructure'],
]

function Table({ rows, head }: { rows: string[][]; head: string[] }) {
  return <div className="gr-tablewrap"><table className="gr-table"><thead><tr>{head.map((h) => <th key={h}>{h}</th>)}</tr></thead><tbody>{rows.map((r) => <tr key={r[0]}>{r.map((c, i) => <td key={i} className={i === 0 ? 'mono is-strong' : 'gr-muted'}>{c}</td>)}</tr>)}</tbody></table></div>
}

// ExampleLinks renders a comma-separated list of example ids as buttons that open the preview.
function ExampleLinks({ ids, examples, open }: { ids: string; examples: Example[]; open: (ex: Example) => void }) {
  const parts = ids.split(',').map((s) => s.trim())
  return <>{parts.map((id, i) => {
    const ex = examples.find((e) => e.id === id)
    return <span key={id}>{i > 0 && ', '}{ex ? <button type="button" className="g-link g-linkbtn" onClick={() => open(ex)}>{id}</button> : id}</span>
  })}</>
}

function Examples({ examples, open, use }: { examples: Example[]; open: (ex: Example) => void; use: (ex: Example) => void }) {
  const [q, setQ] = useState('')
  const needle = q.trim().toLowerCase()
  const shown = needle ? examples.filter((e) => [e.id, e.name, e.description, e.yaml].some((t) => t.toLowerCase().includes(needle))) : examples
  return (
    <Card title={`Examples (${examples.length})`} action={<div style={{ width: 240, maxWidth: '100%' }}><Search value={q} onChange={setQ} placeholder="Search examples" /></div>}>
      <p className="gr-muted" style={{ marginBottom: 14 }}>
        Ready-made pipelines that ship with Plumber. Preview one to see its job graph, parameters and YAML, or start a new pipeline from it.
        Search matches the YAML too, so try <span className="gr-code">terraform</span> or <span className="gr-code">approval</span>.
      </p>
      {examples.length === 0 ? <div className="gr-caption">Loading examples…</div> : shown.length === 0 ? <div className="gr-caption">No example matches “{q}”.</div> : (
        <div className="g-cardgrid" style={{ gridTemplateColumns: 'repeat(auto-fill, minmax(260px, 1fr))' }}>
          {shown.map((ex) => (
            <div key={ex.id} id={`example-${ex.id}`} className="g-template g-example" style={{ cursor: 'default' }}>
              <span className="gr-well gr-well--sm"><Icon name="file" sm /></span>
              <span style={{ flex: 1, minWidth: 0 }}>
                <b>{ex.name}</b>
                <span className="gr-caption g-example__desc">{ex.description}</span>
                <span className="gr-caption gr-code" style={{ display: 'block', marginTop: 8 }}>{ex.file}</span>
                <span className="gr-row" style={{ marginTop: 10, gap: 8 }}>
                  <Button size="sm" pill icon="eye" onClick={() => open(ex)}>Preview</Button>
                  <Button size="sm" pill variant="ghost" icon="plus" onClick={() => use(ex)}>Use</Button>
                </span>
              </span>
            </div>
          ))}
        </div>
      )}
    </Card>
  )
}

export default function Docs() {
  const nav = useNavigate()
  const [examples, setExamples] = useState<Example[]>([])
  const [preview, setPreview] = useState<Example | null>(null)
  useEffect(() => { api.get<Example[]>('/examples').then(setExamples).catch(() => {}) }, [])
  const use = (ex: Example) => nav(`/pipelines/new?example=${encodeURIComponent(ex.id)}`)
  return (
    <>
      <PageHead overline="Reference" title="goose.yml" subtitle="One file. Jobs run in parallel unless they declare needs. Every key below is optional except jobs and steps." />
      <div className="g-split g-docs">
        <Card title="Everything in one example"><CodeBlock>{full}</CodeBlock></Card>
        <div className="gr-stack" style={{ gap: 20 }}>
          <Card title="The 30-second version">
            <CodeBlock>{`jobs:
  test:
    steps:
      - npm ci
      - npm test
  deploy:
    needs: test
    if: branch == 'main'
    steps: [./deploy.sh]`}</CodeBlock>
            <p className="gr-muted" style={{ marginTop: 12 }}>That's a complete pipeline. Add <span className="gr-code">image:</span> to run in a container, <span className="gr-code">matrix:</span> to fan out, and <span className="gr-code">approval:</span> to gate a job.</p>
          </Card>
          <Card title="Expressions: ${{ … }}"><Table head={['Variable', 'Meaning']} rows={vars} /></Card>
          <Card title="Functions"><Table head={['Function', 'Use']} rows={fns} /></Card>
          <Card title="Environment in steps"><Table head={['Variable', 'Meaning']} rows={envs} /></Card>
          <Card title="What you can automate">
            <div className="gr-tablewrap"><table className="gr-table"><thead><tr><th>Use case</th><th>How</th><th>Example</th></tr></thead><tbody>
              {useCases.map(([u, how, ids]) => <tr key={u}><td className="mono is-strong">{u}</td><td className="gr-muted">{how}</td><td className="gr-muted"><ExampleLinks ids={ids} examples={examples} open={setPreview} /></td></tr>)}
            </tbody></table></div>
            <p className="gr-muted" style={{ marginTop: 12 }}>Every example is listed under <b style={{ display: 'inline' }}>Examples</b> below and in <b style={{ display: 'inline' }}>New pipeline → From a template</b>. <span className="gr-code">terraform</span>, <span className="gr-code">ansible</span>, <span className="gr-code">sonarqube</span> and <span className="gr-code">trivy</span> use the tool on the agent when installed, otherwise its official Docker image. <span className="gr-code">ssh</span> has a built-in client.</p>
          </Card>
          <Card title="Coming from Jenkins?">
            <ul className="gr-ul">
              <li><b style={{ display: 'inline' }}>stage</b> → a job; sequential stages become <span className="gr-code">needs</span>, parallel stages become sibling jobs.</li>
              <li><b style={{ display: 'inline' }}>when</b> → <span className="gr-code">if:</span>; <b style={{ display: 'inline' }}>input</b> → <span className="gr-code">approval:</span>; <b style={{ display: 'inline' }}>post</b> → jobs with <span className="gr-code">if: always()</span>.</li>
              <li>Any plugin step → <span className="gr-code">uses: jenkins/&lt;step&gt;</span> or a <span className="gr-code">uses: jenkins</span> snippet.</li>
              <li>Use <b style={{ display: 'inline' }}>New pipeline → Import Jenkinsfile</b> or <span className="gr-code">goose import Jenkinsfile</span>.</li>
            </ul>
          </Card>
        </div>
      </div>
      <div style={{ marginTop: 20 }}><Examples examples={examples} open={setPreview} use={use} /></div>
      <ExamplePreview example={preview} onClose={() => setPreview(null)} onUse={(ex) => { setPreview(null); use(ex) }} />
    </>
  )
}
