import React, { useEffect, useMemo, useRef, useState } from 'react'
import type { Job, StepState } from '../api'
import { Icon, IconButton, StatusIcon, cx, duration, fmtSeconds } from '../ui'
import { getAppearance } from '../appearance'

// ---- ANSI SGR → styled spans ----

const PALETTE = ['#2e2a2b', '#ff6b6b', '#4fd18b', '#f5c451', '#6aa7ff', '#d68cff', '#4fd1d9', '#e9e1e2',
  '#6f6466', '#ff8f8f', '#7ee2a8', '#ffd97a', '#94c0ff', '#e4b0ff', '#7fe4ea', '#ffffff']

function color256(n: number): string {
  if (n < 16) return PALETTE[n]
  if (n >= 232) { const v = 8 + (n - 232) * 10; return `rgb(${v},${v},${v})` }
  n -= 16
  const c = [0, 95, 135, 175, 215, 255]
  return `rgb(${c[Math.floor(n / 36)]},${c[Math.floor(n / 6) % 6]},${c[n % 6]})`
}

interface Style { fg?: string; bg?: string; bold?: boolean; dim?: boolean; italic?: boolean; underline?: boolean }

// eslint-disable-next-line no-control-regex
const ESC = /\x1b\[([0-9;]*)m/g
// eslint-disable-next-line no-control-regex
const OTHER_ESC = /\x1b\[[0-9;?]*[A-Za-z]|\x1b\][^\x07]*\x07|\r(?!\n)/g

export function ansiToNodes(line: string, key = 0): React.ReactNode[] {
  line = line.replace(OTHER_ESC, (m) => (m.endsWith('m') ? m : ''))
  const out: React.ReactNode[] = []
  let st: Style = {}
  let last = 0
  let m: RegExpExecArray | null
  ESC.lastIndex = 0
  const push = (text: string) => {
    if (!text) return
    const cls = cx(st.bold && 'ansi-bold', st.dim && 'ansi-dim', st.italic && 'ansi-italic', st.underline && 'ansi-underline')
    out.push(st.fg || st.bg || cls ? <span key={key + '-' + out.length} className={cls || undefined} style={{ color: st.fg, background: st.bg }}>{text}</span> : text)
  }
  while ((m = ESC.exec(line))) {
    push(line.slice(last, m.index))
    last = ESC.lastIndex
    const codes = m[1] === '' ? [0] : m[1].split(';').map(Number)
    for (let i = 0; i < codes.length; i++) {
      const c = codes[i]
      if (c === 0) st = {}
      else if (c === 1) st = { ...st, bold: true }
      else if (c === 2) st = { ...st, dim: true }
      else if (c === 3) st = { ...st, italic: true }
      else if (c === 4) st = { ...st, underline: true }
      else if (c === 22) st = { ...st, bold: false, dim: false }
      else if (c === 39) st = { ...st, fg: undefined }
      else if (c === 49) st = { ...st, bg: undefined }
      else if (c >= 30 && c <= 37) st = { ...st, fg: PALETTE[c - 30] }
      else if (c >= 90 && c <= 97) st = { ...st, fg: PALETTE[c - 90 + 8] }
      else if (c >= 40 && c <= 47) st = { ...st, bg: PALETTE[c - 40] }
      else if ((c === 38 || c === 48) && codes[i + 1] === 5) { const col = color256(codes[i + 2]); st = c === 38 ? { ...st, fg: col } : { ...st, bg: col }; i += 2 }
      else if ((c === 38 || c === 48) && codes[i + 1] === 2) { const col = `rgb(${codes[i + 2]},${codes[i + 3]},${codes[i + 4]})`; st = c === 38 ? { ...st, fg: col } : { ...st, bg: col }; i += 4 }
    }
  }
  push(line.slice(last))
  return out
}

const stripAnsi = (s: string) => s.replace(/\x1b\[[0-9;?]*[A-Za-z]/g, '') // eslint-disable-line no-control-regex

// ---- streaming hook ----

export function useJobLog(job: Job | null) {
  const [text, setText] = useState('')
  const [live, setLive] = useState(false)
  const jobId = job?.id
  const attempt = job?.attempt
  useEffect(() => {
    if (!jobId) return
    setText('')
    let buf = ''
    let raf = 0
    const flush = () => { raf = 0; setText(buf) }
    const es = new EventSource(`/api/jobs/${jobId}/stream`)
    setLive(true)
    es.addEventListener('log', (e) => {
      buf += JSON.parse((e as MessageEvent).data) as string
      if (!raf) raf = requestAnimationFrame(flush)
    })
    es.addEventListener('end', () => { es.close(); setLive(false); setText(buf) })
    es.onerror = () => { es.close(); setLive(false) }
    return () => { es.close(); if (raf) cancelAnimationFrame(raf) }
  }, [jobId, attempt])
  return { text, live }
}

// ---- viewer ----

interface Section { title: string; step?: StepState; index: number; lines: string[]; start: number }

function sections(text: string, steps: StepState[]): Section[] {
  // Steps record byte offsets; JS strings are UTF-16, so map via an encoder.
  const enc = new TextEncoder()
  const bytes = enc.encode(text)
  const dec = new TextDecoder()
  const bounds = steps.map((s, i) => ({ s, i })).filter((x) => x.s.status !== 'pending' && x.s.status !== 'skipped' && x.s.log_offset >= 0 && (x.s.started_at || x.s.log_offset > 0))
  const out: Section[] = []
  let prev = 0
  let lineNo = 1
  const add = (title: string, from: number, to: number, step?: StepState, index = -1) => {
    const chunk = dec.decode(bytes.slice(from, to))
    if (!chunk && !step) return
    const lines = chunk.replace(/\n$/, '').split('\n')
    if (chunk === '') lines.length = 0
    out.push({ title, step, index, lines, start: lineNo })
    lineNo += lines.length
  }
  bounds.forEach(({ s, i }, k) => {
    const from = Math.min(s.log_offset, bytes.length)
    if (k === 0) add('Set up job', 0, from)
    else if (from < prev) return
    const next = bounds[k + 1] ? Math.min(bounds[k + 1].s.log_offset, bytes.length) : bytes.length
    add(s.name, from, next, s, i)
    prev = next
  })
  if (!bounds.length) add('Output', 0, bytes.length)
  return out
}

export function LogViewer({ job }: { job: Job }) {
  const { text, live } = useJobLog(job)
  const [query, setQuery] = useState('')
  const prefs = getAppearance()
  const [follow, setFollow] = useState(prefs.logFollow)
  const [wrap, setWrap] = useState(prefs.logWrap)
  const [open, setOpen] = useState<Record<string, boolean>>({})
  const body = useRef<HTMLDivElement>(null)
  const secs = useMemo(() => sections(text, job.steps || []), [text, job.steps])
  const q = query.toLowerCase()
  const totalLines = useMemo(() => secs.reduce((n, s) => n + s.lines.length, 0), [secs])
  const hits = useMemo(() => (q ? secs.reduce((n, s) => n + s.lines.filter((l) => stripAnsi(l).toLowerCase().includes(q)).length, 0) : 0), [secs, q])

  useEffect(() => {
    if (follow && body.current) body.current.scrollTop = body.current.scrollHeight
  }, [text, follow])

  const isOpen = (s: Section, i: number) => {
    const k = s.title + i
    if (k in open) return open[k]
    if (q) return true
    if (!s.step) return i === secs.length - 1 && secs.length > 1 ? true : s.title === 'Output'
    // Short finished logs: show everything (except setup) without clicks.
    if (!live && totalLines < 400) return true
    return s.step.status === 'running' || s.step.status === 'failed' || (job.status === 'running' && i === secs.length - 1)
  }

  return (
    <div className="g-log">
      <div className="g-log__bar">
        <StatusIcon status={job.status} size={20} />
        <b style={{ color: '#fff', fontFamily: 'var(--font-sans)' }} className="g-ellipsis">{job.name}</b>
        {job.attempt > 1 && <span style={{ fontSize: 12 }}>attempt {job.attempt}/{job.max_attempts}</span>}
        {live && <span style={{ fontSize: 12, color: '#7ee2a8' }}>● live</span>}
        <span style={{ flex: 1 }} />
        <input placeholder="Search log" value={query} onChange={(e) => setQuery(e.target.value)} aria-label="Search log" />
        {q && <span style={{ fontSize: 12 }}>{hits} match{hits === 1 ? '' : 'es'}</span>}
        <IconButton icon="list" label={wrap ? 'Disable wrapping' : 'Wrap lines'} size="sm" onClick={() => setWrap(!wrap)} />
        <IconButton icon={follow ? 'lock' : 'arrow-up'} label={follow ? 'Following output (click to stop)' : 'Follow output'} size="sm" onClick={() => setFollow(!follow)} />
        <IconButton icon="layers" label="Expand all" size="sm" onClick={() => setOpen(Object.fromEntries(secs.map((s, i) => [s.title + i, true])))} />
        <a className="gr-iconbtn gr-iconbtn--sm" href={`/api/jobs/${job.id}/log?download=1`} title="Download log" aria-label="Download log"><Icon name="download" /></a>
      </div>
      <div className="g-log__body" ref={body} onScroll={(e) => {
        const el = e.currentTarget
        const atBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 40
        if (follow !== atBottom && live) setFollow(atBottom)
      }}>
        {!text && <div className="g-log__empty">{job.status === 'queued' || job.status === 'pending' ? (job.pending_reason || 'Waiting for an agent…') : job.status === 'waiting' ? 'Waiting for approval…' : job.status === 'skipped' ? `Skipped: ${job.error || 'condition not met'}` : live ? 'Starting…' : 'No output.'}</div>}
        {secs.map((s, i) => {
          const o = isOpen(s, i)
          const lines = q ? s.lines.map((l, n) => ({ l, n })).filter((x) => stripAnsi(x.l).toLowerCase().includes(q)) : s.lines.map((l, n) => ({ l, n }))
          if (q && !lines.length) return null
          const dur = s.step?.started_at ? duration(s.step.started_at, s.step.finished_at) : ''
          return (
            <div key={i} className="g-log__step">
              <button className={cx('g-log__stephead', o && 'is-open')} onClick={() => setOpen({ ...open, [s.title + i]: !o })}>
                <Icon name="chevron-right" sm className="g-chev" />
                {s.step ? <StatusIcon status={s.step.status} size={18} /> : <span style={{ width: 18 }} />}
                <span className="g-ellipsis">{s.title}</span>
                {s.step?.group && <span className="g-log__group" title={`Ran in parallel in group “${s.step.group}”`}>∥ {s.step.group}</span>}
                {s.step && s.step.status === 'failed' && s.step.exit_code > 0 && <span style={{ color: '#ff8f8f', fontSize: 12 }}>exit {s.step.exit_code}</span>}
                <small>{dur}</small>
              </button>
              {o && (
                <div className="g-log__lines">
                  {lines.map(({ l, n }) => (
                    <div key={n} className={cx('g-line', q && 'is-hit')} style={wrap ? undefined : { whiteSpace: 'pre' }}>
                      <span className="g-line__no">{s.start + n}</span>
                      <span className="g-line__text">{ansiToNodes(l, n)}</span>
                    </div>
                  ))}
                </div>
              )}
            </div>
          )
        })}
      </div>
    </div>
  )
}

export function stepSummary(job: Job): string {
  const s = job.steps || []
  const done = s.filter((x) => x.status === 'success').length
  if (!s.length) return ''
  return `${done}/${s.length} steps${job.started_at ? ' · ' + (job.finished_at ? fmtSeconds((new Date(job.finished_at).getTime() - new Date(job.started_at).getTime()) / 1000) : duration(job.started_at)) : ''}`
}
