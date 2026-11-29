import { useEffect, useMemo, useState } from 'react'
import { Link, useLocation, useNavigate, useParams } from 'react-router-dom'
import { api, type Example } from '../api'
import { PageHead } from '../App'
import { ExamplePreview } from '../components/ExamplePreview'
import { Markdown, headings, stripInline } from '../components/Markdown'
import { Alert, Button, Card, CodeBlock, Icon, Loading, Search, cx } from '../ui'

const full = `name: web-app                       # display name

on:                                  # what starts a run
  push: { branches: [main, "release/*", "!wip/*"], paths: ["src/**"] }
  pull_request: { branches: [main] }
  tag: { branches: ["v*"] }
  timezone: Europe/Berlin            # for the schedules below (default: server time)
  cron:
    - "0 2 * * *"                    # one or more schedules
    - { schedule: "0 6 * * 1", branch: develop, params: { target: staging }, catch_up: true }
  poll: 5m                           # or a cron expression; polls for new commits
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
      - name: Checks                 # a parallel group: these start together
        parallel:
          - npm run typecheck
          - { name: Lint (non-blocking), run: npm run lint, continue_on_error: true }
        fail_fast: false             # true cancels the others on the first failure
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
    approval: { message: "Ship v\${{ needs.build.outputs.version }}?", approvers: [maintainer, alice], timeout: 24h }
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
  - webhook: https://hooks.example.com/ci

commit_status:                     # ✅/❌ on commits and PRs (on by default)
  context: plumber/web             # required-check name
  token: \${{ secrets.STATUS_TOKEN }} # default: the pipeline's git credential
  # provider: gitlab               # for self-hosted hosts; or commit_status: false`

const vars: [string, string][] = [
  ['branch, tag, ref, event, trigger, actor', 'What started the run'],
  ['commit.sha / commit.short / commit.message', 'The commit being built'],
  ['run.number, run.id, pipeline.name', 'Run and pipeline identity'],
  ['params.NAME', 'Run parameters'],
  ['matrix.KEY', 'Current matrix combination'],
  ['needs.JOB.status / needs.JOB.outputs.KEY', 'Results and outputs of dependencies'],
  ['secrets.NAME', 'Secret value, decrypted or fetched from Vault / AWS / GCP (masked in logs)'],
  ['vars.NAME', 'Plain configuration variable, pipeline scope over global (not masked)'],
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

// ---------------- guide ----------------

interface GuideSection { id: string; title: string; icon: string; intro: string }
interface GuidePage { slug: string; title: string; section: string; order: number; summary: string; body: string }
interface Guide { sections: GuideSection[]; pages: GuidePage[] }

// Pages the UI renders itself; they appear in the sidebar under Reference.
const builtin: GuidePage[] = [
  { slug: 'reference', title: 'goose.yml reference', section: 'reference', order: 1, summary: 'Every key in one annotated file, plus expressions, functions and variables.', body: '' },
  { slug: 'examples', title: 'Examples', section: 'reference', order: 2, summary: 'Ready-made pipelines you can preview and start from.', body: '' },
]

let guideCache: Guide | null = null

function useGuide(): { guide: Guide | null; error: string } {
  const [guide, setGuide] = useState<Guide | null>(guideCache)
  const [error, setError] = useState('')
  useEffect(() => {
    if (guideCache) return
    api.get<Guide>('/docs').then((g) => {
      g.pages = [...g.pages, ...builtin].sort((a, b) => {
        const sa = g.sections.findIndex((s) => s.id === a.section), sb = g.sections.findIndex((s) => s.id === b.section)
        return sa - sb || a.order - b.order
      })
      guideCache = g
      setGuide(g)
    }).catch((e) => setError(String(e?.message || e)))
  }, [])
  return { guide, error }
}

// search scores pages by where the query appears and returns a snippet around the first body hit.
function search(pages: GuidePage[], q: string): { page: GuidePage; snippet: string }[] {
  const words = q.toLowerCase().split(/\s+/).filter(Boolean)
  if (!words.length) return []
  const scored: { page: GuidePage; snippet: string; score: number }[] = []
  for (const p of pages) {
    const title = p.title.toLowerCase(), summary = p.summary.toLowerCase(), body = stripInline(p.body).toLowerCase()
    let score = 0
    for (const w of words) {
      const s = (title.includes(w) ? 10 : 0) + (summary.includes(w) ? 4 : 0) + (body.includes(w) ? 1 + Math.min(4, body.split(w).length - 2) : 0)
      if (!s) { score = 0; break }
      score += s
    }
    if (!score) continue
    const plain = stripInline(p.body).replace(/[#|`>*]/g, ' ').replace(/\s+/g, ' ')
    const at = plain.toLowerCase().indexOf(words[0])
    const snippet = at < 0 ? p.summary : (at > 60 ? '…' : '') + plain.slice(Math.max(0, at - 60), at + 140) + '…'
    scored.push({ page: p, snippet, score })
  }
  return scored.sort((a, b) => b.score - a.score).slice(0, 20)
}

function Highlight({ text, q }: { text: string; q: string }) {
  const words = q.toLowerCase().split(/\s+/).filter(Boolean)
  if (!words.length) return <>{text}</>
  const re = new RegExp(`(${words.map((w) => w.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')).join('|')})`, 'gi')
  return <>{text.split(re).map((part, i) => (i % 2 ? <mark key={i} className="g-docs__mark">{part}</mark> : part))}</>
}

function Sidebar({ guide, current, q, setQ }: { guide: Guide; current: string; q: string; setQ: (v: string) => void }) {
  return (
    <nav className="g-docs__nav" aria-label="Documentation">
      <Search value={q} onChange={setQ} placeholder="Search the docs" />
      <Link to="/docs" className={cx('g-docs__navlink', current === '' && 'is-active')}><Icon name="home" sm /> Overview</Link>
      {guide.sections.map((s) => (
        <div key={s.id} className="g-docs__navsec">
          <div className="g-docs__navtitle"><Icon name={s.icon} sm /> {s.title}</div>
          {guide.pages.filter((p) => p.section === s.id).map((p) => (
            <Link key={p.slug} to={`/docs/${p.slug}`} className={cx('g-docs__navlink', current === p.slug && 'is-active')}>{p.title}</Link>
          ))}
        </div>
      ))}
    </nav>
  )
}

function Overview({ guide }: { guide: Guide }) {
  return (
    <div className="gr-stack" style={{ gap: 20 }}>
      <Card>
        <div className="gr-stack" style={{ gap: 10 }}>
          <p className="gr-muted" style={{ margin: 0 }}>Plumber runs pipelines described in one file, <span className="gr-code">goose.yml</span>. New here? Start with <Link className="g-link" to="/docs/introduction">What is Plumber?</Link> and <Link className="g-link" to="/docs/first-pipeline">Your first pipeline</Link>. Looking for a key? The <Link className="g-link" to="/docs/reference">goose.yml reference</Link> shows everything in one file.</p>
        </div>
      </Card>
      <div className="g-docs__sections">
        {guide.sections.map((s) => (
          <Card key={s.id} title={<span className="gr-row" style={{ gap: 8 }}><Icon name={s.icon} sm />{s.title}</span>}>
            <p className="gr-caption" style={{ marginTop: 0 }}>{s.intro}</p>
            <ul className="g-docs__list">
              {guide.pages.filter((p) => p.section === s.id).map((p) => (
                <li key={p.slug}><Link className="g-link" to={`/docs/${p.slug}`}>{p.title}</Link><span className="gr-caption"> {p.summary}</span></li>
              ))}
            </ul>
          </Card>
        ))}
      </div>
    </div>
  )
}

function Results({ guide, q }: { guide: Guide; q: string }) {
  const hits = useMemo(() => search(guide.pages, q), [guide, q])
  return (
    <Card title={`${hits.length || 'No'} result${hits.length === 1 ? '' : 's'} for “${q}”`}>
      {!hits.length ? <p className="gr-muted">Try another word, such as <span className="gr-code">cron</span>, <span className="gr-code">secrets</span> or <span className="gr-code">approval</span>.</p> : (
        <div className="gr-stack" style={{ gap: 14 }}>
          {hits.map(({ page, snippet }) => (
            <Link key={page.slug} to={`/docs/${page.slug}`} className="g-docs__hit">
              <b><Highlight text={page.title} q={q} /></b>
              <span className="gr-caption">{guide.sections.find((s) => s.id === page.section)?.title}</span>
              <span className="g-docs__snippet"><Highlight text={snippet} q={q} /></span>
            </Link>
          ))}
        </div>
      )}
    </Card>
  )
}

function Article({ guide, page }: { guide: Guide; page: GuidePage }) {
  const toc = useMemo(() => headings(page.body), [page])
  const idx = guide.pages.findIndex((p) => p.slug === page.slug)
  const prev = guide.pages[idx - 1], next = guide.pages[idx + 1]
  const section = guide.sections.find((s) => s.id === page.section)
  return (
    <div className="g-docs__article">
      <article className="g-docs__body">
        <div className="gr-overline">{section?.title}</div>
        <h1 className="g-docs__title">{page.title}</h1>
        <p className="g-docs__lead">{page.summary}</p>
        <Markdown source={page.body} />
        <div className="g-docs__pager">
          {prev ? <Link to={`/docs/${prev.slug}`} className="g-docs__pagelink"><span className="gr-caption">Previous</span><b>{prev.title}</b></Link> : <span />}
          {next ? <Link to={`/docs/${next.slug}`} className="g-docs__pagelink is-next"><span className="gr-caption">Next</span><b>{next.title}</b></Link> : <span />}
        </div>
        <p className="gr-caption" style={{ marginTop: 16 }}>This page is <span className="gr-code">docs/guide/{page.slug}.md</span> in the Plumber repository.</p>
      </article>
      {toc.length > 1 && (
        <aside className="g-docs__toc" aria-label="On this page">
          <div className="gr-overline">On this page</div>
          {toc.map((h) => <a key={h.id} href={`#${h.id}`} className={cx('g-docs__toclink', h.level === 3 && 'is-sub')}>{h.text}</a>)}
        </aside>
      )}
    </div>
  )
}

function ReferencePage({ examples, open }: { examples: Example[]; open: (ex: Example) => void }) {
  return (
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
          <p className="gr-muted" style={{ marginTop: 12 }}>That's a complete pipeline. Add <span className="gr-code">image:</span> to run in a container, <span className="gr-code">matrix:</span> to fan out, <span className="gr-code">parallel:</span> to run steps side by side, and <span className="gr-code">approval:</span> to gate a job.</p>
        </Card>
        <Card title="Expressions: ${{ … }}"><Table head={['Variable', 'Meaning']} rows={vars} /></Card>
        <Card title="Functions"><Table head={['Function', 'Use']} rows={fns} /></Card>
        <Card title="Environment in steps"><Table head={['Variable', 'Meaning']} rows={envs} /></Card>
        <Card title="What you can automate">
          <div className="gr-tablewrap"><table className="gr-table"><thead><tr><th>Use case</th><th>How</th><th>Example</th></tr></thead><tbody>
            {useCases.map(([u, how, ids]) => <tr key={u}><td className="mono is-strong">{u}</td><td className="gr-muted">{how}</td><td className="gr-muted"><ExampleLinks ids={ids} examples={examples} open={open} /></td></tr>)}
          </tbody></table></div>
          <p className="gr-muted" style={{ marginTop: 12 }}>Every example is listed on the <Link className="g-link" to="/docs/examples">Examples</Link> page and in <b style={{ display: 'inline' }}>New pipeline → From a template</b>.</p>
        </Card>
        <Card title="Coming from Jenkins?">
          <p className="gr-muted" style={{ margin: 0 }}>Stages become jobs, <span className="gr-code">when</span> becomes <span className="gr-code">if:</span>, <span className="gr-code">input</span> becomes <span className="gr-code">approval:</span>, and any plugin step runs through the bridge. See <Link className="g-link" to="/docs/jenkins">Jenkins bridge &amp; migration</Link>.</p>
        </Card>
      </div>
    </div>
  )
}

export default function Docs() {
  const nav = useNavigate()
  const loc = useLocation()
  const slug = (useParams()['*'] || '').replace(/\/$/, '')
  const { guide, error } = useGuide()
  const [q, setQ] = useState('')
  const [examples, setExamples] = useState<Example[]>([])
  const [preview, setPreview] = useState<Example | null>(null)
  useEffect(() => { api.get<Example[]>('/examples').then(setExamples).catch(() => {}) }, [])
  useEffect(() => { setQ('') }, [slug])
  // Scroll to the anchor (or the top) when the page changes.
  useEffect(() => {
    const id = decodeURIComponent(loc.hash.slice(1))
    const el = id ? document.getElementById(id) : null
    if (el) el.scrollIntoView({ block: 'start' })
    else window.scrollTo({ top: 0 })
  }, [slug, loc.hash, guide])
  const use = (ex: Example) => nav(`/pipelines/new?example=${encodeURIComponent(ex.id)}`)

  if (error) return <Alert tone="danger" title="Could not load the documentation">{error}</Alert>
  if (!guide) return <Loading label="Loading documentation…" />
  const page = guide.pages.find((p) => p.slug === slug)

  let main: React.ReactNode
  if (q.trim()) main = <Results guide={guide} q={q.trim()} />
  else if (!slug) main = <Overview guide={guide} />
  else if (slug === 'reference') main = <ReferencePage examples={examples} open={setPreview} />
  else if (slug === 'examples') main = <Examples examples={examples} open={setPreview} use={use} />
  else if (page) main = <Article guide={guide} page={page} />
  else main = <Alert tone="info" title="Page not found">There is no page called “{slug}”. <Link className="g-link" to="/docs">Back to the overview</Link>.</Alert>

  const head = !slug || q.trim() ? { title: 'Documentation', subtitle: 'Guides and reference for Plumber and goose.yml.' }
    : slug === 'reference' ? { title: 'goose.yml', subtitle: 'One file. Jobs run in parallel unless they declare needs. Every key below is optional except jobs and steps.' }
    : slug === 'examples' ? { title: 'Examples', subtitle: 'Ready-made pipelines that ship with Plumber.' } : null

  return (
    <>
      {head && <PageHead overline="Docs" title={head.title} subtitle={head.subtitle} />}
      <div className={cx('g-docs__layout', !head && 'is-article')}>
        <Sidebar guide={guide} current={slug} q={q} setQ={setQ} />
        <div className="g-docs__main">{main}</div>
      </div>
      <ExamplePreview example={preview} onClose={() => setPreview(null)} onUse={(ex) => { setPreview(null); use(ex) }} />
    </>
  )
}
