// Data model for the visual pipeline designer. It mirrors the JSON form of
// internal/pipeline.Spec; the server converts it to and from goose.yml
// (POST /api/designer/parse and /api/designer/render).

export interface DRefFilter { branches?: string[]; paths?: string[] }
export interface DUpstream { name: string; status?: string[] }
export interface DTriggers {
  push?: DRefFilter; pull_request?: DRefFilter; tag?: DRefFilter
  cron?: DCron[]; timezone?: string; poll?: string; manual?: boolean; pipeline?: DUpstream[]
}
// A cron entry is a bare expression or a mapping with options (see docs: Schedules).
export type DCron = string | { schedule: string; timezone?: string; branch?: string; params?: Record<string, string>; catch_up?: boolean }
export const cronExpr = (c: DCron): string => (typeof c === 'string' ? c : c.schedule)
export interface DParam { name: string; type: string; default?: string; options?: string[]; description?: string; required?: boolean }
export interface DDefaults { image?: string; runs_on?: string[]; timeout?: string; retry?: number; shell?: string }
export interface DService { image: string; alias?: string; env?: Record<string, string> }
export interface DApproval { message?: string; approvers?: string[]; timeout?: string }
export interface DCache { key: string; paths: string[] }
export interface DStep {
  name?: string; run?: string; uses?: string; with?: Record<string, unknown>; env?: Record<string, string>
  if?: string; continue_on_error?: boolean; retry?: number; timeout?: string; workdir?: string
  parallel?: DStep[]; fail_fast?: boolean
}
export interface DJob {
  name?: string; stage?: string; needs?: string[]; if?: string; image?: string; runs_on?: string[]
  env?: Record<string, string>; matrix?: Record<string, string[]>; services?: DService[]; steps: DStep[]
  timeout?: string; retry?: number; approval?: DApproval; artifacts?: string[]; tests?: string[]; cache?: DCache
  checkout?: boolean; allow_failure?: boolean; shell?: string; workdir?: string
}
export interface DNotify { slack?: string; webhook?: string; email?: string[]; on?: string[] }
export interface DCommitStatus { disabled?: boolean; context?: string; token?: string; provider?: string; api_url?: string }
export interface DSpec {
  name?: string; on: DTriggers; params?: DParam[]; env?: Record<string, string>; defaults: DDefaults
  jobs: Record<string, DJob>; notify?: DNotify[]; commit_status?: DCommitStatus; concurrency?: number; cancel_previous?: boolean
}

export interface Design { spec: DSpec; order: string[] }

// normalize fills the arrays/objects the server may send as null, so the UI can edit freely.
export function normalize(raw: Partial<DSpec> | null | undefined, order: string[] | null | undefined): Design {
  const spec: DSpec = { ...(raw || {}), on: raw?.on || {}, defaults: raw?.defaults || {}, jobs: {} }
  for (const [id, j] of Object.entries(raw?.jobs || {})) spec.jobs[id] = { ...(j || {}), steps: (j?.steps || []).map((s) => ({ ...s })) }
  const ids = Object.keys(spec.jobs)
  const ord = (order || []).filter((id) => id in spec.jobs)
  ids.forEach((id) => { if (!ord.includes(id)) ord.push(id) })
  return { spec, order: ord }
}

// levels assigns each job its column: the longest chain of needs leading to it.
export function levels(jobs: Record<string, DJob>): Record<string, number> {
  const out: Record<string, number> = {}
  const visiting = new Set<string>()
  const visit = (id: string): number => {
    if (id in out) return out[id]
    if (visiting.has(id)) return 0 // cycle: validation reports it
    visiting.add(id)
    const needs = (jobs[id]?.needs || []).filter((n) => n in jobs)
    const lv = needs.length ? Math.max(...needs.map(visit)) + 1 : 0
    visiting.delete(id)
    out[id] = lv
    return lv
  }
  Object.keys(jobs).forEach(visit)
  return out
}

// dependsOn reports whether `a` (transitively) needs `b`.
export function dependsOn(jobs: Record<string, DJob>, a: string, b: string, seen = new Set<string>()): boolean {
  if (a === b) return true
  if (seen.has(a)) return false
  seen.add(a)
  return (jobs[a]?.needs || []).some((n) => dependsOn(jobs, n, b, seen))
}

// canNeed: adding `from` to `to.needs` keeps the graph acyclic.
export const canNeed = (jobs: Record<string, DJob>, to: string, from: string) => to !== from && !dependsOn(jobs, from, to)

export const validId = (id: string) => /^[A-Za-z0-9_-]+$/.test(id)

export function slugify(s: string) {
  return s.toLowerCase().trim().replace(/[^a-z0-9_-]+/g, '-').replace(/^-+|-+$/g, '') || 'job'
}

export function uniqueId(jobs: Record<string, DJob>, base: string) {
  const b = slugify(base)
  if (!(b in jobs)) return b
  for (let i = 2; ; i++) if (!(`${b}-${i}` in jobs)) return `${b}-${i}`
}

// renameJob changes a job id everywhere it is referenced.
export function renameJob(d: Design, from: string, to: string): Design {
  if (from === to || !to || to in d.spec.jobs) return d
  const jobs: Record<string, DJob> = {}
  for (const [id, j] of Object.entries(d.spec.jobs)) {
    jobs[id === from ? to : id] = j.needs?.includes(from) ? { ...j, needs: j.needs.map((n) => (n === from ? to : n)) } : j
  }
  return { spec: { ...d.spec, jobs }, order: d.order.map((id) => (id === from ? to : id)) }
}

export function removeJob(d: Design, id: string): Design {
  const jobs: Record<string, DJob> = {}
  for (const [k, j] of Object.entries(d.spec.jobs)) {
    if (k === id) continue
    jobs[k] = j.needs?.includes(id) ? { ...j, needs: j.needs.filter((n) => n !== id) } : j
  }
  return { spec: { ...d.spec, jobs }, order: d.order.filter((k) => k !== id) }
}

// stepKind describes what a step is, for icons and labels.
export function stepLabel(s: DStep): string {
  if (s.name) return s.name
  if (s.uses) return s.uses
  if (s.parallel?.length) return `Parallel: ${s.parallel.map(stepLabel).join(', ')}`.slice(0, 60)
  const line = (s.run || '').trim().split('\n')[0]
  return line.length > 48 ? line.slice(0, 45) + '…' : line || 'Empty step'
}

export function stepIcon(s: DStep): string {
  if (s.parallel?.length) return 'layers'
  if (!s.uses) return 'code'
  if (s.uses.startsWith('jenkins')) return 'link'
  return ({ checkout: 'download', 'docker-build': 'box', junit: 'list', 'upload-artifact': 'upload', slack: 'chat', http: 'globe', ssh: 'monitor', terraform: 'layers', ansible: 'workflow', sonarqube: 'chart', trivy: 'lock' } as Record<string, string>)[s.uses] || 'layers'
}

// ---- presets for conditions, schedules and images ----

export const conditionPresets: { value: string; label: string }[] = [
  { value: '', label: 'When everything before it succeeded' },
  { value: "branch == 'main'", label: 'Only on the main branch' },
  { value: "event == 'pull_request'", label: 'Only for pull requests' },
  { value: "startsWith(ref, 'refs/tags/')", label: 'Only for tags' },
  { value: 'always()', label: 'Always, even if something failed' },
  { value: 'failure()', label: 'Only when something failed' },
]

export const cronPresets: { value: string; label: string }[] = [
  { value: '0 * * * *', label: 'Every hour' },
  { value: '0 2 * * *', label: 'Every night at 02:00' },
  { value: '0 6 * * 1-5', label: 'Weekdays at 06:00' },
  { value: '0 3 * * 0', label: 'Sundays at 03:00' },
]

export const imageSuggestions = ['alpine:3.20', 'ubuntu:24.04', 'node:20', 'node:22', 'python:3.12', 'golang:1.23', 'eclipse-temurin:21', 'rust:1', 'docker:27']

// ---- job recipes: ready-made building blocks for the "Add job" palette ----

export interface Recipe { id: string; name: string; icon: string; description: string; job: (prev?: string) => DJob }

export const recipes: Recipe[] = [
  { id: 'empty', name: 'Empty job', icon: 'plus', description: 'Start from a blank job with one shell step.', job: () => ({ steps: [{ run: 'echo "Hello from Plumber"' }] }) },
  {
    id: 'node', name: 'Node.js build & test', icon: 'code', description: 'npm ci, test and JUnit report, with a dependency cache.',
    job: () => ({
      image: 'node:20', cache: { key: "npm-${{ hashFiles('package-lock.json') }}", paths: ['node_modules'] },
      steps: [{ run: 'npm ci' }, { run: 'npm test' }], tests: ['reports/*.xml'],
    }),
  },
  { id: 'go', name: 'Go test', icon: 'code', description: 'go vet and go test on the golang image.', job: () => ({ image: 'golang:1.23', steps: [{ run: 'go vet ./...' }, { run: 'go test ./...' }] }) },
  { id: 'python', name: 'Python test', icon: 'code', description: 'Install requirements and run pytest.', job: () => ({ image: 'python:3.12', steps: [{ run: 'pip install -r requirements.txt' }, { run: 'pytest --junitxml=reports/junit.xml' }], tests: ['reports/*.xml'] }) },
  {
    id: 'docker', name: 'Build Docker image', icon: 'box', description: 'Build (and optionally push) an image with docker-build.',
    job: () => ({ steps: [{ uses: 'docker-build', with: { image: 'registry.example.com/app', tags: '${{ commit.short }},latest', push: 'false' } }] }),
  },
  {
    id: 'deploy', name: 'Deploy with approval', icon: 'lock', description: 'Runs on main after someone approves it.',
    job: () => ({ if: "branch == 'main'", approval: { message: 'Deploy to production?' }, steps: [{ run: './deploy.sh' }] }),
  },
  {
    id: 'ssh-deploy', name: 'Deploy over SSH', icon: 'monitor', description: 'Upload files and run a script on your servers, with an approval gate.',
    job: () => ({
      if: "branch == 'main'", approval: { message: 'Deploy to the servers?' },
      steps: [{ uses: 'ssh', with: { host: '${{ secrets.DEPLOY_HOST }}', user: 'deploy', key: '${{ secrets.DEPLOY_SSH_KEY }}', upload: 'dist:/srv/app/current', script: 'sudo systemctl restart app' } }],
    }),
  },
  {
    id: 'quality', name: 'Code quality & security', icon: 'chart', description: 'SonarQube analysis with quality gate, then a Trivy scan.',
    job: () => ({
      steps: [
        { uses: 'sonarqube', with: { host_url: 'https://sonar.example.com', token: '${{ secrets.SONAR_TOKEN }}', project_key: 'my-project' } },
        { uses: 'trivy', with: { scan_type: 'fs', severity: 'HIGH,CRITICAL' } },
      ],
    }),
  },
  {
    id: 'terraform', name: 'Terraform plan', icon: 'layers', description: 'terraform init + plan; sets has_changes and uploads tfplan.txt.',
    job: () => ({ steps: [{ uses: 'terraform', with: { command: 'plan', dir: 'infra' } }] }),
  },
  {
    id: 'ansible', name: 'Ansible playbook', icon: 'workflow', description: 'Run a playbook against an inline inventory.',
    job: () => ({ steps: [{ uses: 'ansible', with: { playbook: 'site.yml', inventory: '10.0.0.10,10.0.0.11', user: 'deploy', private_key: '${{ secrets.DEPLOY_SSH_KEY }}', become: 'true' } }] }),
  },
  {
    id: 'backup', name: 'Scheduled backup', icon: 'clock', description: 'A Postgres dump kept as an artifact. Add a cron trigger to schedule it.',
    job: () => ({
      image: 'postgres:16', checkout: false, env: { PGPASSWORD: '${{ secrets.DB_PASSWORD }}' },
      steps: [{ run: 'mkdir -p backups\npg_dump -h "${{ secrets.DB_HOST }}" -U postgres app | gzip > backups/app-$(date +%F).sql.gz' }],
      artifacts: ['backups/*.sql.gz'],
    }),
  },
  {
    id: 'slack', name: 'Notify Slack on failure', icon: 'chat', description: 'Posts to Slack when an earlier job failed.',
    job: () => ({ if: 'failure()', checkout: false, steps: [{ uses: 'slack', with: { webhook: '${{ secrets.SLACK_WEBHOOK }}', message: '${{ pipeline.name }} #${{ run.number }} failed on ${{ branch }}' } }] }),
  },
  {
    id: 'jenkins', name: 'Jenkins plugin step', icon: 'link', description: 'Run any Jenkins Pipeline snippet through the bridge.',
    job: () => ({ steps: [{ uses: 'jenkins', with: { script: "echo 'hello from Jenkins'" } }] }),
  },
]

// Steps the "Add step" palette offers besides plugins from /api/plugins.
export const jenkinsSteps: { uses: string; label: string; with: Record<string, unknown> }[] = [
  { uses: 'jenkins', label: 'Jenkins Pipeline snippet', with: { script: "echo 'hello'" } },
  { uses: 'jenkins/junit', label: 'Jenkins plugin step (jenkins/<step>)', with: { testResults: 'reports/*.xml' } },
]
