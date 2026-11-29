// Typed client for the Plumber REST API.

export type Role = 'viewer' | 'developer' | 'maintainer' | 'admin'
export type Status = 'pending' | 'queued' | 'running' | 'waiting' | 'success' | 'failed' | 'cancelled' | 'skipped'

export interface User {
  id: number; username: string; display_name: string; email: string; role: Role; disabled: boolean; created_at: string
}

export interface Pipeline {
  id: number; name: string; description: string; folder: string; repo_url: string; branch: string
  config_source: 'inline' | 'repo'; config_path: string; config: string; credential: string
  webhook_secret?: string; paused: boolean; created_at: string; updated_at: string
}

export interface PipelineView extends Pipeline {
  last_run: Run | null; favorite: boolean; triggers: string[]; health: number
}

export interface Run {
  id: number; pipeline_id: number; pipeline_name: string; number: number; status: Status; trigger: string; actor: string
  branch: string; tag: string; commit_sha: string; commit_message: string; event: string; params: Record<string, string>
  config?: string; error: string; created_at: string; started_at: string | null; finished_at: string | null
}

export interface StepState {
  name: string; status: Status; exit_code: number; started_at?: string; finished_at?: string; log_offset: number; group?: string
}

export interface Job {
  id: number; run_id: number; key: string; job_id: string; name: string; stage: string; matrix: Record<string, string>
  needs: string[]; status: Status; labels: string[]; agent_name: string; attempt: number; max_attempts: number
  steps: StepState[]; error: string; approval_message: string; approvers: string[]; approved_by: string
  allow_failure: boolean; outputs: Record<string, string> | null; created_at: string; started_at: string | null
  finished_at: string | null; pending_reason?: string; can_approve: boolean
}

export interface GraphNode {
  id: string; name: string; stage: string; needs: string[]; level: number; matrix: number; approval: boolean; if: string; image: string; steps: number
}

export interface Artifact { id: number; run_id: number; job_id: number; path: string; size: number; created_at: string }
export interface TestCase { id: number; job_id: number; suite: string; name: string; status: 'passed' | 'failed' | 'skipped'; duration_ms: number; message: string; quarantined?: boolean }

export interface Agent {
  id: number; name: string; labels: string[]; capacity: number; builtin: boolean; disabled: boolean; version: string
  os: string; arch: string; executors: string[]; last_seen: string | null; created_at: string; online: boolean; running: number
}

export interface Secret { id: number; name: string; pipeline_id: number; provider: '' | 'vault' | 'aws' | 'gcp'; ref: string; description: string; updated_by: string; updated_at: string }
export interface Variable { id: number; name: string; pipeline_id: number; value: string; description: string; updated_by: string; updated_at: string }
export interface SecretProvider { name: 'vault' | 'aws' | 'gcp'; label: string; configured: boolean; detail: string; ref_example: string }

export interface Param { name: string; type?: string; default?: string; options?: string[]; description?: string; required?: boolean }

// Example pipeline embedded from examples/*.yml (GET /api/examples).
export interface Example { id: string; name: string; file: string; description: string; yaml: string }

export interface PluginInfo {
  name: string; kind: 'builtin' | 'manifest' | 'jenkins'; description: string; category: string; example: string
  inputs: { name: string; description: string; required: boolean; default?: string }[]
}

export interface CustomPlugin { id: number; name: string; description: string; manifest: string; enabled: boolean; info?: PluginInfo; error?: string; updated_at: string }

export interface JenkinsPlugin { name: string; title: string; version: string; active: boolean; enabled: boolean; has_update: boolean; url: string }
export interface CatalogPlugin {
  name: string; title: string; version: string; excerpt: string; labels: string[]; url: string; popularity: number
  required_core: string; dependencies: string[]; release_date: string
}

export interface Stats { total: number; success: number; failed: number; success_rate: number; avg_seconds: number }
export interface DayCount { day: string; success: number; failed: number; other: number }

export class ApiError extends Error {
  constructor(public status: number, message: string) { super(message) }
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = { 'X-Goose': '1' }
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  const res = await fetch('/api' + path, {
    method, headers, credentials: 'same-origin',
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  if (res.status === 204) return undefined as T
  const ct = res.headers.get('content-type') || ''
  const data = ct.includes('application/json') ? await res.json() : await res.text()
  if (!res.ok) {
    const msg = typeof data === 'object' && data && 'error' in data ? (data as { error: string }).error : String(data || res.statusText)
    if (res.status === 401 && !path.startsWith('/auth/') && !path.startsWith('/setup')) window.dispatchEvent(new Event('goose:unauthorized'))
    throw new ApiError(res.status, msg)
  }
  return data as T
}

export const api = {
  get: <T>(p: string) => request<T>('GET', p),
  post: <T>(p: string, b: unknown = {}) => request<T>('POST', p, b),
  put: <T>(p: string, b: unknown = {}) => request<T>('PUT', p, b),
  del: <T = void>(p: string) => request<T>('DELETE', p),
  text: async (p: string) => {
    const r = await fetch('/api' + p, { credentials: 'same-origin' })
    if (!r.ok) throw new ApiError(r.status, await r.text())
    return r.text()
  },
}

// ---- live events (single shared EventSource) ----

export interface LiveEvent { type: string; run_id?: number; job_id?: number; data?: unknown }
type Listener = (e: LiveEvent) => void
const listeners = new Set<Listener>()
let source: EventSource | null = null

function connect() {
  if (source) return
  source = new EventSource('/api/events')
  source.onmessage = (m) => {
    try {
      const ev = JSON.parse(m.data) as LiveEvent
      listeners.forEach((l) => l(ev))
    } catch { /* ignore */ }
  }
  source.onerror = () => {
    source?.close()
    source = null
    setTimeout(() => { if (listeners.size) connect() }, 3000)
  }
}

export function subscribe(l: Listener): () => void {
  listeners.add(l)
  connect()
  return () => {
    listeners.delete(l)
    if (!listeners.size && source) { source.close(); source = null }
  }
}

export const can = (u: User | null, role: Role) => {
  const rank: Record<Role, number> = { viewer: 1, developer: 2, maintainer: 3, admin: 4 }
  return !!u && rank[u.role] >= rank[role]
}

// Server-wide notification rules (Settings → Notifications).
export type NotifyChannel = 'slack' | 'discord' | 'teams' | 'webhook' | 'email'
export type NotifyEvent = 'started' | 'approval' | 'success' | 'failure' | 'fixed' | 'changed' | 'cancelled' | 'always'
export interface NotifyRule {
  id: string; name: string; enabled: boolean; channel: NotifyChannel; target: string
  events: NotifyEvent[]; pipelines: string[]; branches: string[]
}
export interface NotifyConfig { rules: NotifyRule[]; events: NotifyEvent[]; default_events: NotifyEvent[]; smtp_ready: boolean }

// ---- storage & housekeeping (admin) ----

export interface CleanResult {
  id?: string; manual: boolean; started_at: string; finished_at: string; freed_bytes: number; removed: number; details: string[] | null; errors?: string[]
}
export interface CleanOptions { caches: boolean; tool_caches: boolean; workspaces: boolean; docker: boolean; docker_all: boolean }
export interface StorageReport {
  at: string; work_dir: string; cache_bytes: number; cache_files: number; tool_cache_bytes: number; workspace_bytes: number; workspaces: number
  disk_free_bytes: number; disk_total_bytes: number; docker_available: boolean
  docker?: { type: string; count: string; size: string; reclaimable: string }[]
}
export interface AgentStorage {
  id: number; name: string; builtin: boolean; online: boolean; report: StorageReport | null
  pending?: CleanOptions; pending_at?: string; running: boolean; last_clean?: CleanResult; last_auto?: CleanResult
}
export interface StorageOverview {
  server: { data_dir: string; artifacts_bytes: number; artifacts_count: number; logs_bytes: number; database_bytes: number; disk_free_bytes: number; disk_total_bytes: number }
  policy: { cache_max_age_days: number; cache_max_gb: number; docker_image_days: number }
  settings: Record<string, string>
  agents: AgentStorage[]
}
export interface CleanRequest { artifacts: boolean; artifacts_older_than_days: number; agent: CleanOptions; agent_ids: number[] }
